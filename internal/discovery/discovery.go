package discovery

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Runner runs a command and returns its standard output.
type Runner interface {
	Output(name string, args ...string) ([]byte, error)
}

// Discoverer reads cron sources under Root and systemd timers via Exec.
type Discoverer struct {
	// Root is the filesystem root, "/" in production; tests point it at
	// a fixture tree.
	Root string
	// Exec runs systemctl; nil skips systemd timers.
	Exec Runner
	// Location is the host time zone, used to parse systemctl timestamps.
	Location *time.Location
	// Files, when set, is read instead of the local filesystem under Root
	// (the files an SSH poll copied from a remote host).
	Files Files
	// Crontabs are user crontabs read by other means than their spool
	// file (crontab -l over SSH), parsed like spool files.
	Crontabs []Crontab
	// Options is the crontab dialect (FreeBSD's on FreeBSD).
	Options ParseOptions
}

// Files is a read-only view of a filesystem, with absolute paths.
type Files interface {
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Stat(name string) (fs.FileInfo, error)
}

// Crontab is the content of one user's crontab.
type Crontab struct {
	Source  string
	Owner   string
	Content string
}

func (d *Discoverer) readFile(p string) ([]byte, error) {
	if d.Files != nil {
		return d.Files.ReadFile(p)
	}
	return os.ReadFile(d.path(p))
}

func (d *Discoverer) readDir(p string) ([]fs.DirEntry, error) {
	if d.Files != nil {
		return d.Files.ReadDir(p)
	}
	return os.ReadDir(d.path(p))
}

func (d *Discoverer) stat(p string) (fs.FileInfo, error) {
	if d.Files != nil {
		return d.Files.Stat(p)
	}
	return os.Stat(d.path(p))
}

// Crontab locations.
const (
	SystemCrontab = "/etc/crontab"
	CronD         = "/etc/cron.d"
	DebianSpool   = "/var/spool/cron/crontabs"
	RedHatSpool   = "/var/spool/cron"
	BusyboxSpool  = "/etc/crontabs"
	// FreeBSD: the user crontabs, and the cron.d folder for packages.
	FreeBSDSpool = "/var/cron/tabs"
	LocalCronD   = "/usr/local/etc/cron.d"
	// macOS: the user crontabs (/usr/lib/cron/tabs links there).
	MacSpool      = "/var/at/tabs"
	Anacrontab    = "/etc/anacrontab"
	AnacronBinary = "/usr/sbin/anacron"
)

// CronDDirs are the folders of system crontabs with a user field.
var CronDDirs = []string{CronD, LocalCronD}

// SpoolDirs are the folders of user crontabs, one file per user.
var SpoolDirs = []string{DebianSpool, RedHatSpool, BusyboxSpool, FreeBSDSpool, MacSpool}

// RunPartsDirs maps each run-parts folder to its default schedule.
var RunPartsDirs = []struct {
	Dir      string
	Schedule string
}{
	{"/etc/cron.hourly", "@hourly"},
	{"/etc/cron.daily", "@daily"},
	{"/etc/cron.weekly", "@weekly"},
	{"/etc/cron.monthly", "@monthly"},
}

func (d *Discoverer) path(p string) string {
	if d.Root == "" || d.Root == "/" {
		return p
	}
	return filepath.Join(d.Root, p)
}

// Discover returns every job found. Errors are collected per source and do
// not stop the discovery of other sources.
func (d *Discoverer) Discover() ([]protocol.Job, []error) {
	var jobs []protocol.Job
	var errs []error
	var allEntries []sourced

	add := func(source string, system bool, owner string) {
		data, err := d.readFile(source)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, err)
			}
			return
		}
		for _, e := range ParseCrontabWith(string(data), system, owner, d.Options) {
			allEntries = append(allEntries, sourced{source, e})
		}
	}

	add(SystemCrontab, true, "")
	for _, dir := range CronDDirs {
		for _, name := range d.listFiles(dir, validCronDName) {
			add(dir+"/"+name, true, "")
		}
	}
	seenSpool := map[string]bool{}
	for _, dir := range SpoolDirs {
		for _, name := range d.listFiles(dir, validUserName) {
			if name == "cron.update" {
				continue
			}
			src := dir + "/" + name
			if seenSpool[src] {
				continue
			}
			seenSpool[src] = true
			add(src, false, name)
		}
	}
	for _, c := range d.Crontabs {
		for _, e := range ParseCrontabWith(c.Content, false, c.Owner, d.Options) {
			allEntries = append(allEntries, sourced{c.Source, e})
		}
	}
	jobs = append(jobs, cronJobs(allEntries)...)

	anacron, err := d.anacronJobs()
	if err != nil {
		errs = append(errs, err)
	}
	jobs = append(jobs, anacron...)
	jobs = append(jobs, d.runPartsJobs(allEntries)...)

	if d.Exec != nil {
		timers, err := d.TimerJobs()
		if err != nil {
			errs = append(errs, err)
		}
		jobs = append(jobs, timers...)
	}
	return jobs, errs
}

type sourced struct {
	source string
	entry  Entry
}

func cronJobs(entries []sourced) []protocol.Job {
	jobs := make([]protocol.Job, 0, len(entries))
	seen := map[string]int{}
	for _, s := range entries {
		e := s.entry
		cmd := e.EffectiveCommand()
		// The key is always derived from the definition, never taken from
		// the --job argument written in the line: anyone who can edit a
		// crontab could otherwise claim another job's key.
		base := JobKey("cron", s.source, e.User, e.Schedule, cmd)
		seen[base]++
		key := occurrenceKey(base, s.source, e, cmd, seen[base])
		jobs = append(jobs, protocol.Job{
			Key:          key,
			Type:         protocol.JobCron,
			Source:       s.source,
			Line:         e.Line,
			User:         e.User,
			Schedule:     e.Schedule,
			Timezone:     e.Timezone,
			Command:      cmd,
			FullTracking: e.Tracked && e.TrackedKey == key,
			Trackable:    true,
			CronEnv:      cronEnv(e),
		})
	}
	return jobs
}

// cronEnv is the environment of a crontab line as the server gets it:
// the values of PATH and SHELL, the names of the others.
func cronEnv(e Entry) *protocol.CronEnv {
	env := &protocol.CronEnv{Shell: e.Shell}
	for _, kv := range e.Env {
		name, value, _ := strings.Cut(kv, "=")
		if name == "PATH" {
			env.Path = value
		}
		if len(env.Names) < protocol.MaxCronEnvNames {
			env.Names = append(env.Names, name)
		}
	}
	return env
}

func occurrenceKey(base, source string, e Entry, cmd string, n int) string {
	if n > 1 {
		return JobKey("cron", source, e.User, e.Schedule, cmd, strconv.Itoa(n))
	}
	return base
}

// KeyForEntry recomputes the key of an entry within the list of entries of
// the same source, the same way Discover does.
func KeyForEntry(source string, entries []Entry, index int) string {
	e := entries[index]
	cmd := e.EffectiveCommand()
	base := JobKey("cron", source, e.User, e.Schedule, cmd)
	count := 0
	for i := 0; i <= index; i++ {
		o := entries[i]
		if JobKey("cron", source, o.User, o.Schedule, o.EffectiveCommand()) == base {
			count++
		}
	}
	return occurrenceKey(base, source, e, cmd, count)
}

// TrackedWithKey reports whether an entry is wrapped with exactly key.
func TrackedWithKey(e Entry, key string) bool {
	return e.Tracked && e.TrackedKey == key
}

func (d *Discoverer) listFiles(dir string, valid func(string) bool) []string {
	ents, err := d.readDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		if valid(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// validCronDName follows what Debian cron and cronie both accept: no hidden
// files, editor backups or package manager leftovers.
func validCronDName(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") {
		return false
	}
	for _, bad := range []string{".dpkg-", ".rpmsave", ".rpmnew", ".rpmorig", ".swp", ".bak"} {
		if strings.Contains(name, bad) {
			return false
		}
	}
	return name != "README"
}

func validUserName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "#") || strings.HasPrefix(name, "tmp.") {
		return false
	}
	return !strings.HasSuffix(name, "~")
}

// validRunPartsName mirrors Debian run-parts: letters, digits, '_' and '-'.
func validRunPartsName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// AnacronEntry is one job of /etc/anacrontab.
type AnacronEntry struct {
	Line    int
	Period  string // days, or @daily/@weekly/@monthly
	Delay   int    // minutes
	ID      string
	Command string
}

// ParseAnacrontab parses /etc/anacrontab content.
func ParseAnacrontab(content string) []AnacronEntry {
	var out []AnacronEntry
	for i, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || envLine.MatchString(line) {
			continue
		}
		fields, rest, ok := splitFields(line, 3)
		if !ok || rest == "" {
			continue
		}
		period := fields[0]
		if !strings.HasPrefix(period, "@") {
			if _, err := strconv.Atoi(period); err != nil {
				continue
			}
		}
		delay, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		out = append(out, AnacronEntry{Line: i + 1, Period: period, Delay: delay, ID: fields[2], Command: rest})
	}
	return out
}

// AnacronSchedule converts an anacron period into a cron-like macro when
// possible ("1" -> "@daily", "7" -> "@weekly"); other values stay as
// "every N days".
func AnacronSchedule(period string) string {
	switch period {
	case "1", "@daily":
		return "@daily"
	case "7", "@weekly":
		return "@weekly"
	case "30", "31", "@monthly":
		return "@monthly"
	}
	return "every " + period + " days"
}

func (d *Discoverer) anacronJobs() ([]protocol.Job, error) {
	data, err := d.readFile(Anacrontab)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var jobs []protocol.Job
	for _, e := range ParseAnacrontab(string(data)) {
		// Entries that only run a run-parts folder are reported through
		// the folder's scripts instead.
		if runPartsDir(e.Command) != "" {
			continue
		}
		jobs = append(jobs, protocol.Job{
			Key:         JobKey("anacron", Anacrontab, e.ID),
			Type:        protocol.JobAnacron,
			Source:      Anacrontab,
			Line:        e.Line,
			User:        "root",
			Schedule:    AnacronSchedule(e.Period),
			Command:     e.Command,
			Description: e.ID,
		})
	}
	return jobs, nil
}

// runPartsDir returns the cron.* folder a command runs with run-parts.
func runPartsDir(cmd string) string {
	if !strings.Contains(cmd, "run-parts") {
		return ""
	}
	for _, rp := range RunPartsDirs {
		if strings.Contains(cmd, rp.Dir) {
			return rp.Dir
		}
	}
	return ""
}

func (d *Discoverer) runPartsJobs(entries []sourced) []protocol.Job {
	// Find which schedule triggers each folder.
	schedules := map[string]string{}
	via := map[string]string{}
	anacronInstalled := false
	if _, err := d.stat(AnacronBinary); err == nil {
		anacronInstalled = true
	}
	if anacronInstalled {
		if data, err := d.readFile(Anacrontab); err == nil {
			for _, e := range ParseAnacrontab(string(data)) {
				if dir := runPartsDir(e.Command); dir != "" {
					schedules[dir] = AnacronSchedule(e.Period)
					via[dir] = Anacrontab
				}
			}
		}
	}
	for _, s := range entries {
		dir := runPartsDir(s.entry.Command)
		if dir == "" || schedules[dir] != "" {
			continue
		}
		// Debian's /etc/crontab skips folders when anacron is installed.
		if anacronInstalled && strings.Contains(s.entry.Command, "anacron") {
			continue
		}
		schedules[dir] = s.entry.Schedule
		via[dir] = s.source
	}

	var jobs []protocol.Job
	for _, rp := range RunPartsDirs {
		ents, err := d.readDir(rp.Dir)
		if err != nil {
			continue
		}
		sched := schedules[rp.Dir]
		if sched == "" {
			sched = rp.Schedule
		}
		for _, e := range ents {
			if !validRunPartsName(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			full := rp.Dir + "/" + e.Name()
			desc := ""
			if v := via[rp.Dir]; v != "" {
				desc = fmt.Sprintf("run by run-parts from %s", v)
			}
			jobs = append(jobs, protocol.Job{
				Key:         JobKey("run-parts", full),
				Type:        protocol.JobRunParts,
				Source:      rp.Dir,
				User:        "root",
				Schedule:    sched,
				Command:     full,
				Description: desc,
			})
		}
	}
	return jobs
}
