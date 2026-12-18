package sshpoll

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/journal"
	"github.com/achedon12/croncrow/internal/protocol"
	"golang.org/x/crypto/ssh"
)

// Result is what a poll found: the facts of the host, its jobs (as an
// agent's inventory) and the runs its logs show (as an agent's events).
type Result struct {
	Host protocol.HostInfo
	Jobs []protocol.Job
	Runs []protocol.RunEvent
	// Warnings: sources that could not be read (the journal without the
	// rights to read it...); the rest of the poll still counts.
	Warnings []string
}

// Runner runs one of the fixed commands.
type Runner func(ctx context.Context, cmd string) (*Output, error)

// ClientRunner runs commands on an SSH connection.
func ClientRunner(c *ssh.Client) Runner {
	return func(ctx context.Context, cmd string) (*Output, error) { return Run(ctx, c, cmd) }
}

// Collect runs the fixed commands and parses their output. username is
// the account the commands run as (the owner of the crontab -l jobs);
// catchup reads 24 hours of journal instead of 2.
func Collect(ctx context.Context, run Runner, username string, catchup bool) (*Result, error) {
	res := &Result{}
	info, err := run(ctx, CmdHostInfo)
	if err != nil {
		return nil, fmt.Errorf("host facts: %w", err)
	}
	res.Host = ParseHostInfo(info.Stdout)
	loc, err := time.LoadLocation(res.Host.Timezone)
	if err != nil {
		loc, res.Host.Timezone = time.UTC, "UTC"
	}

	d := &discovery.Discoverer{Location: loc}
	files, err := run(ctx, CmdCronFiles)
	if err != nil {
		return nil, fmt.Errorf("cron files: %w", err)
	}
	d.Files = ParseCronFiles(files.Stdout)
	tab, err := run(ctx, CmdCrontab)
	if err != nil {
		return nil, fmt.Errorf("crontab -l: %w", err)
	}
	switch {
	case tab.Exit == 0:
		d.Crontabs = []discovery.Crontab{{Source: "crontab -l", Owner: username, Content: string(tab.Stdout)}}
	case tab.Exit == 1 && len(bytes.TrimSpace(tab.Stdout)) == 0:
		// No crontab for this account.
	default:
		res.Warnings = append(res.Warnings, "crontab -l: "+failure(tab))
	}
	jobs, errs := d.Discover()
	for _, e := range errs {
		res.Warnings = append(res.Warnings, e.Error())
	}

	timers, err := timerJobs(ctx, run, loc)
	if err != nil {
		res.Warnings = append(res.Warnings, err.Error())
	}
	jobs = append(jobs, timers...)
	for i := range jobs {
		// No wrapper and no agent: runs only come from the logs.
		jobs[i].Trackable, jobs[i].FullTracking = false, false
	}
	res.Jobs = jobs

	cmd := CmdJournal
	if catchup {
		cmd = CmdJournalCatchup
	}
	logs, err := run(ctx, cmd)
	switch {
	case errors.Is(err, ErrTooLarge):
		res.Warnings = append(res.Warnings, "journal: "+err.Error()+", only its oldest entries were read")
		res.Host.LogSource = "journal"
		res.Runs = Runs(jobs, logs.Stdout)
	case err != nil:
		res.Warnings = append(res.Warnings, "journal: "+err.Error())
	case logs.Exit != 0:
		res.Warnings = append(res.Warnings, "journal: "+failure(logs))
	default:
		res.Host.LogSource = "journal"
		res.Runs = Runs(jobs, logs.Stdout)
	}
	return res, nil
}

// failure describes a command that did not succeed, from its error output.
func failure(o *Output) string {
	msg := strings.TrimSpace(o.Stderr)
	if msg == "" {
		msg = "no output"
	}
	return fmt.Sprintf("exit status %d: %s", o.Exit, msg)
}

// timerJobs lists the systemd timers. A host without systemd has none.
func timerJobs(ctx context.Context, run Runner, loc *time.Location) ([]protocol.Job, error) {
	var listed []discovery.ListedTimer
	if out, err := run(ctx, CmdTimersJSON); err == nil && out.Exit == 0 {
		if rows, perr := discovery.ParseListTimersJSON(out.Stdout); perr == nil {
			listed = rows
		}
	}
	if listed == nil {
		out, err := run(ctx, CmdTimersText)
		if err != nil {
			return nil, fmt.Errorf("systemctl list-timers: %w", err)
		}
		if out.Exit != 0 {
			// 127: no systemctl, a host without systemd.
			if out.Exit == 127 {
				return nil, nil
			}
			return nil, fmt.Errorf("systemctl list-timers: %s", failure(out))
		}
		listed = discovery.ParseListTimersText(out.Stdout)
	}
	kept := listed[:0]
	for _, l := range listed {
		if !ValidUnitName(l.Unit) {
			continue
		}
		if !ValidUnitName(l.Activates) {
			l.Activates = ""
		}
		kept = append(kept, l)
	}
	if len(kept) == 0 {
		return nil, nil
	}
	props, err := run(ctx, CmdTimerProps)
	if err != nil || props.Exit != 0 {
		return nil, errors.New("systemctl show (timers) failed")
	}
	services := map[string]map[string]string{}
	if out, err := run(ctx, CmdServiceProps); err == nil && out.Exit == 0 {
		services = discovery.ShowByID(out.Stdout)
	}
	timers := discovery.ShowByID(props.Stdout)
	for _, p := range timers {
		if !ValidUnitName(p["Unit"]) {
			delete(p, "Unit")
		}
	}
	return discovery.BuildTimerJobs(kept, timers, services, loc), nil
}

// Runs turns journal entries (journalctl -o json) into run events with the
// agent's tracker. Each poll reads the entries again from the start of its
// window; run ids come from journal cursors, so a run read twice is the
// same run.
func Runs(jobs []protocol.Job, journalJSON []byte) []protocol.RunEvent {
	t := journal.NewTracker(journal.NewIndex(jobs))
	_ = journal.ReadJournal(bytes.NewReader(journalJSON), func(e journal.Entry) bool {
		t.Feed(e)
		return true
	})
	return t.Drain()
}

// ParseHostInfo reads CmdHostInfo's output.
func ParseHostInfo(out []byte) protocol.HostInfo {
	h := protocol.HostInfo{OS: "Linux", Timezone: "UTC"}
	var tz, localtime, pretty string
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "hostname":
			h.Hostname = v
		case "kernel":
			h.Kernel = v
		case "arch":
			h.Arch = goArch(v)
		case "timezone":
			tz = v
		case "localtime":
			localtime = v
		case "PRETTY_NAME":
			pretty = strings.Trim(v, `"'`)
		case "NAME":
			if n := strings.Trim(v, `"'`); n != "" {
				h.OS = n
			}
		}
	}
	if pretty != "" {
		h.OS = pretty
	}
	// As the agent does: /etc/timezone, else the zone /etc/localtime
	// links to.
	switch {
	case tz != "":
		h.Timezone = tz
	case strings.Contains(localtime, "zoneinfo/"):
		h.Timezone = localtime[strings.Index(localtime, "zoneinfo/")+len("zoneinfo/"):]
	}
	return h
}

// goArch names architectures the way agents report them.
func goArch(m string) string {
	switch m {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "armv7l", "armv7":
		return "armv7"
	case "i386", "i486", "i586", "i686":
		return "386"
	}
	return m
}

// ParseCronFiles reads CmdCronFiles' records into a read-only filesystem
// the discoverer reads like the local one. Paths outside the expected
// folders are ignored.
func ParseCronFiles(out []byte) *Files {
	f := &Files{files: map[string]*memFile{}}
	for _, rec := range bytes.Split(out, []byte{'\036'}) {
		parts := bytes.SplitN(rec, []byte{'\037'}, 3)
		if len(parts) != 3 {
			continue
		}
		name, kind := string(parts[0]), string(parts[1])
		if !expectedPath(name) {
			continue
		}
		m := &memFile{name: path.Base(name), data: parts[2], mode: 0o644}
		switch kind {
		case "f":
		case "fx":
			m.mode = 0o755
		case "l", "lx":
			// As lstat shows a link: every permission bit set.
			m.mode = fs.ModeSymlink | 0o777
		default:
			continue
		}
		f.files[name] = m
	}
	return f
}

func expectedPath(p string) bool {
	if p != path.Clean(p) {
		return false
	}
	switch p {
	case discovery.SystemCrontab, discovery.Anacrontab, discovery.AnacronBinary:
		return true
	}
	dir := path.Dir(p)
	if dir == discovery.CronD {
		return true
	}
	for _, rp := range discovery.RunPartsDirs {
		if dir == rp.Dir {
			return true
		}
	}
	return false
}

// Files is the read-only filesystem made from CmdCronFiles' output.
type Files struct {
	files map[string]*memFile
}

type memFile struct {
	name string
	data []byte
	mode fs.FileMode
}

func (m *memFile) Name() string               { return m.name }
func (m *memFile) Size() int64                { return int64(len(m.data)) }
func (m *memFile) Mode() fs.FileMode          { return m.mode }
func (m *memFile) ModTime() time.Time         { return time.Time{} }
func (m *memFile) IsDir() bool                { return false }
func (m *memFile) Sys() any                   { return nil }
func (m *memFile) Type() fs.FileMode          { return m.mode.Type() }
func (m *memFile) Info() (fs.FileInfo, error) { return m, nil }

// ReadFile implements discovery.Files.
func (f *Files) ReadFile(name string) ([]byte, error) {
	if m, ok := f.files[name]; ok {
		return m.data, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// ReadDir implements discovery.Files: the files of a folder, by name.
func (f *Files) ReadDir(name string) ([]fs.DirEntry, error) {
	var out []fs.DirEntry
	for p, m := range f.files {
		if path.Dir(p) == name {
			out = append(out, m)
		}
	}
	if out == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

// Stat implements discovery.Files.
func (f *Files) Stat(name string) (fs.FileInfo, error) {
	if m, ok := f.files[name]; ok {
		return m, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}
