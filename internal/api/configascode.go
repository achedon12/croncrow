package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// Configuration as code: GET /api/config/export writes the server's
// configuration as a YAML file (without its secrets), and POST
// /api/config/import compares such a file with the server (dry_run) or
// applies it, all or nothing. Objects are matched by a natural key: the
// name of a channel or an escalation rule, the title of a status page,
// the host or job of tags and retention rules, everything a silence says.

// Bounds of a configuration file.
const (
	configVersion   = 1
	maxConfigSize   = 1 << 20
	maxConfigItems  = 500
	configEnvPrefix = "CRONCROW_CFG_"
)

// storeError is a database error met while validating: the server's
// fault, not the client's.
type storeError struct{ err error }

func (e storeError) Error() string { return e.err.Error() }

type configFile struct {
	Version     int                 `yaml:"version"`
	Settings    *settingsBody       `yaml:"settings,omitempty"`
	Channels    *[]configChannel    `yaml:"channels,omitempty"`
	Escalations *[]configEscalation `yaml:"escalations,omitempty"`
	Silences    *[]configSilence    `yaml:"silences,omitempty"`
	Tags        *configTags         `yaml:"tags,omitempty"`
	Retention   *[]configRetention  `yaml:"retention,omitempty"`
	StatusPages *[]configStatusPage `yaml:"status_pages,omitempty"`
	Teams       *[]configTeam       `yaml:"teams,omitempty"`
	Owners      *configOwners       `yaml:"owners,omitempty"`
	Runbooks    *configRunbooks     `yaml:"runbooks,omitempty"`
}

// configRunbooks are the runbooks of jobs (by reference) and tags, in
// Markdown.
type configRunbooks struct {
	Jobs map[string]string `yaml:"jobs,omitempty"`
	Tags map[string]string `yaml:"tags,omitempty"`
}

// configTeam is a team, by name, and its members (email: role) and
// four-eyes approval when the file lists them.
type configTeam struct {
	Name     string            `yaml:"name"`
	Members  map[string]string `yaml:"members,omitempty"`
	Approval *configApproval   `yaml:"approval,omitempty"`
}

// configApproval is a team's four-eyes approval (approvals.go).
type configApproval struct {
	Required   bool `yaml:"required"`
	TTLMinutes int  `yaml:"ttl_minutes,omitempty"`
}

// configOwners are the owners of jobs (by reference) and tags: an
// account's email or "team:<name>".
type configOwners struct {
	Jobs map[string]string `yaml:"jobs,omitempty"`
	Tags map[string]string `yaml:"tags,omitempty"`
}

type configChannel struct {
	Name        string            `yaml:"name"`
	Type        string            `yaml:"type"`
	Enabled     *bool             `yaml:"enabled,omitempty"`
	Events      []string          `yaml:"events,flow"`
	Tags        []string          `yaml:"tags,flow,omitempty"`
	ExcludeTags []string          `yaml:"exclude_tags,flow,omitempty"`
	Config      map[string]string `yaml:"config,omitempty"`
	// Team limits the channel to one team's alerts.
	Team string `yaml:"team,omitempty"`
}

type configEscalation struct {
	Name         string `yaml:"name"`
	Match        string `yaml:"match"`
	Channel      string `yaml:"channel,omitempty"`
	Tag          string `yaml:"tag,omitempty"`
	AfterMinutes int    `yaml:"after_minutes"`
	Target       string `yaml:"target"`
	Enabled      *bool  `yaml:"enabled,omitempty"`
}

type configWeekly struct {
	Days            []int  `yaml:"days,flow"`
	Start           string `yaml:"start"`
	DurationMinutes int    `yaml:"duration_minutes"`
	Timezone        string `yaml:"timezone,omitempty"`
}

type configSilence struct {
	Scope    string        `yaml:"scope"`
	Host     string        `yaml:"host,omitempty"`
	Job      string        `yaml:"job,omitempty"`
	Tag      string        `yaml:"tag,omitempty"`
	Reason   string        `yaml:"reason,omitempty"`
	StartsAt *time.Time    `yaml:"starts_at,omitempty"`
	EndsAt   *time.Time    `yaml:"ends_at,omitempty"`
	Weekly   *configWeekly `yaml:"weekly,omitempty"`
	// Team limits a silence on a tag or on everything to one team.
	Team string `yaml:"team,omitempty"`
}

// configTags are the tags of hosts (by hostname) and jobs (by reference).
type configTags struct {
	Hosts map[string][]string `yaml:"hosts,omitempty"`
	Jobs  map[string][]string `yaml:"jobs,omitempty"`
}

type configRetention struct {
	Job  string `yaml:"job,omitempty"`
	Tag  string `yaml:"tag,omitempty"`
	Team string `yaml:"team,omitempty"`
	Days int    `yaml:"days"`
	// MaxOutputBytes cuts the output of the runs beyond it (0: no limit).
	MaxOutputBytes int64 `yaml:"max_output_bytes,omitempty"`
}

type configStatusItem struct {
	Job   string `yaml:"job,omitempty"`
	Tag   string `yaml:"tag,omitempty"`
	Label string `yaml:"label"`
}

type configStatusPage struct {
	Title string             `yaml:"title"`
	Items []configStatusItem `yaml:"items"`
	// Team: the page's team (default: the default team).
	Team string `yaml:"team,omitempty"`
}

// --- what the server holds ------------------------------------------------------

// jobIndex finds jobs by reference: "host/label", or "host/key:<key>"
// when several jobs of a host share a label.
type jobIndex struct {
	byRef map[string][]*store.Job
	refOf map[int64]string
}

func newJobIndex(jobs []store.Job) *jobIndex {
	x := &jobIndex{byRef: map[string][]*store.Job{}, refOf: map[int64]string{}}
	for i := range jobs {
		j := &jobs[i]
		ref := j.Hostname + "/" + j.Label()
		x.byRef[ref] = append(x.byRef[ref], j)
		x.byRef[j.Hostname+"/key:"+j.Key] = []*store.Job{j}
	}
	for ref, list := range x.byRef {
		if strings.Contains(ref, "/key:") {
			continue
		}
		for _, j := range list {
			x.refOf[j.ID] = ref
			if len(list) > 1 {
				x.refOf[j.ID] = j.Hostname + "/key:" + j.Key
			}
		}
	}
	return x
}

func (x *jobIndex) find(ref string) (*store.Job, error) {
	list := x.byRef[ref]
	switch {
	case len(list) == 1:
		return list[0], nil
	case len(list) > 1:
		return nil, fmt.Errorf("several jobs are %q: name one as host/key:<key>", ref)
	case !strings.Contains(ref, "/"):
		return nil, fmt.Errorf("job %q: expected host/label", ref)
	}
	return nil, fmt.Errorf("unknown job %q", ref)
}

type configState struct {
	settings    map[string]string
	channels    []store.Channel
	escalations []store.EscalationRule
	silences    []store.Silence
	hosts       []store.Host
	jobs        *jobIndex
	retention   []store.RetentionRule
	pages       []store.StatusPage
	teams       []store.Team
	members     map[int64][]store.TeamMember
	users       []store.User
	tagOwners   []store.TagOwner
	runbooks    []store.Runbook
}

func (s *Server) loadConfigState(ctx context.Context) (*configState, error) {
	st := &configState{}
	var err error
	if st.channels, err = s.Store.Channels(ctx); err != nil {
		return nil, err
	}
	if st.escalations, err = s.Store.EscalationRules(ctx); err != nil {
		return nil, err
	}
	if st.silences, err = s.Store.Silences(ctx); err != nil {
		return nil, err
	}
	if st.hosts, err = s.Store.Hosts(ctx); err != nil {
		return nil, err
	}
	jobs, err := s.Store.Jobs(ctx, store.JobFilter{})
	if err != nil {
		return nil, err
	}
	st.jobs = newJobIndex(jobs)
	if st.retention, err = s.Store.RetentionRules(ctx); err != nil {
		return nil, err
	}
	if st.pages, err = s.Store.StatusPages(ctx); err != nil {
		return nil, err
	}
	if st.teams, err = s.Store.Teams(ctx, store.AllTeams()); err != nil {
		return nil, err
	}
	if st.members, err = s.Store.Memberships(ctx); err != nil {
		return nil, err
	}
	if st.users, err = s.Store.Users(ctx); err != nil {
		return nil, err
	}
	if st.tagOwners, err = s.Store.TagOwners(ctx); err != nil {
		return nil, err
	}
	if st.runbooks, err = s.Store.Runbooks(ctx); err != nil {
		return nil, err
	}
	cur := s.Monitor.Settings(ctx)
	grace, slow := int(cur.DefaultGrace/time.Minute), cur.SlowFactor
	zone := cur.DigestZone().String()
	b := settingsBody{RetentionDays: &cur.RetentionDays, DefaultGraceMinutes: &grace, PublicURL: &cur.PublicURL, SlowFactor: &slow,
		DigestWeekday: &cur.DigestWeekday, DigestHour: &cur.DigestHour, DigestTimezone: &zone, AuditRetentionDays: &cur.AuditRetentionDays,
		BackupIntervalHours: &cur.BackupIntervalHours, BackupKeep: &cur.BackupKeep}
	st.settings = map[string]string{}
	for _, v := range b.values() {
		st.settings[v.key] = v.value
	}
	return st, nil
}

// teamName names a team ("" for none or an unknown one).
func (st *configState) teamName(id *int64) string {
	if id == nil {
		return ""
	}
	for _, t := range st.teams {
		if t.ID == *id {
			return t.Name
		}
	}
	return ""
}

// userEmail is the email of an account ("" if unknown).
func (st *configState) userEmail(id int64) string {
	for _, u := range st.users {
		if u.ID == id {
			return u.Email
		}
	}
	return ""
}

// ownerRef writes an owner as a file has it: an email or "team:<name>".
func (st *configState) ownerRef(user, team *int64) string {
	switch {
	case user != nil:
		return st.userEmail(*user)
	case team != nil:
		return "team:" + st.teamName(team)
	}
	return ""
}

func (st *configState) channelName(id int64) string {
	for _, c := range st.channels {
		if c.ID == id {
			return c.Name
		}
	}
	return ""
}

// --- secrets ----------------------------------------------------------------------

// urlIsCredential lists the channel types whose URL is the credential
// itself (anyone holding it can post); for the others it is the address
// of a server, and their secrets are separate keys.
var urlIsCredential = map[string]bool{notify.TypeWebhook: true, notify.TypeDiscord: true, notify.TypeSlack: true}

// secretKey reports whether a config key of a channel type holds a
// secret: tokens, header values, and the URL of the types whose URL is
// the credential. Only these keys are exported as references, and only
// these may take one on import.
func secretKey(typ, key string) bool {
	for _, k := range notify.SecretKeys {
		if key == k {
			return true
		}
	}
	switch key {
	case notify.KeyHeaders:
		return true
	case "url":
		return notify.SecretURL(typ) || urlIsCredential[typ]
	}
	return false
}

// shownMasked reports whether the API masks a value, wholly or in part:
// secret keys, and URLs with a masked part. The diff never shows them.
func shownMasked(typ, key, value string) bool {
	return secretKey(typ, key) || key == "url" && value != "" && maskURL(value, typ) != value
}

var envNamePart = regexp.MustCompile(`[^A-Z0-9]+`)

// secretRef is the reference a channel's secret is exported as: its name
// says the channel and the key.
func secretRef(channel, key string) string {
	name := strings.Trim(envNamePart.ReplaceAllString(strings.ToUpper(channel+"_"+key), "_"), "_")
	return "${" + configEnvPrefix + name + "}"
}

// envRef is a whole value that is a reference.
var envRef = regexp.MustCompile(`^\$\{(CRONCROW_CFG_[A-Z0-9_]{1,100})\}$`)

// resolveRef reads the value of a channel config key in a file. A value
// holding "${" must be a reference and nothing else, on a secret key,
// named after its channel and key (the reference the export writes), so a
// file can neither pull another variable of the server's environment (or
// another channel's secret) nor send it somewhere by putting it in a
// URL or a field the interface shows. An unset variable is an error.
func resolveRef(channel, typ, key, v string, lookup func(string) (string, bool)) (string, error) {
	if !strings.Contains(v, "${") {
		return v, nil
	}
	m := envRef.FindStringSubmatch(v)
	if m == nil {
		return "", fmt.Errorf("a reference must be the whole value, ${%s<NAME>} (letters A-Z, digits and _)", configEnvPrefix)
	}
	if !secretKey(typ, key) {
		return "", fmt.Errorf("references are only taken by secret fields, not by %s of a %s channel", key, typ)
	}
	if want := secretRef(channel, key); v != want {
		return "", fmt.Errorf("the reference for this field must be %s", want)
	}
	val, ok := lookup(m[1])
	if !ok {
		return "", fmt.Errorf("${%s} is not set in the server's environment", m[1])
	}
	return val, nil
}

// --- export -----------------------------------------------------------------------

func (st *configState) export(now time.Time) *configFile {
	f := &configFile{Version: configVersion}
	f.Settings = &settingsBody{}
	atoi := func(k string) *int {
		n, _ := strconv.Atoi(st.settings[k])
		return &n
	}
	str := func(k string) *string {
		v := st.settings[k]
		return &v
	}
	slow, _ := strconv.ParseFloat(st.settings["slow_factor"], 64)
	*f.Settings = settingsBody{RetentionDays: atoi("retention_days"), DefaultGraceMinutes: atoi("default_grace_minutes"), PublicURL: str("public_url"),
		SlowFactor: &slow, DigestWeekday: atoi("digest_weekday"), DigestHour: atoi("digest_hour"), DigestTimezone: str("digest_timezone"),
		AuditRetentionDays: atoi("audit_retention_days"), BackupIntervalHours: atoi("backup_interval_hours"), BackupKeep: atoi("backup_keep")}

	channels := []configChannel{}
	for _, c := range st.channels {
		enabled := c.Enabled
		cc := configChannel{Name: c.Name, Type: c.Type, Enabled: &enabled, Events: c.Events, Tags: c.Tags, ExcludeTags: c.ExcludeTags, Config: map[string]string{},
			Team: st.teamName(c.TeamID)}
		for k, v := range c.Config {
			if v == "" {
				continue
			}
			switch {
			case secretKey(c.Type, k):
				v = secretRef(c.Name, k)
			case k == "url" && maskURL(v, c.Type) != v:
				// A server address with a token in it: exported as the API
				// shows it, which an import of the same channel keeps.
				v = maskURL(v, c.Type)
			}
			cc.Config[k] = v
		}
		channels = append(channels, cc)
	}
	f.Channels = &channels

	rules := []configEscalation{}
	for _, r := range st.escalations {
		enabled := r.Enabled
		e := configEscalation{Name: r.Name, Match: r.Match, Tag: r.Tag, AfterMinutes: r.AfterMinutes, Target: st.channelName(r.TargetChannelID), Enabled: &enabled}
		if r.ChannelID != nil {
			e.Channel = st.channelName(*r.ChannelID)
		}
		rules = append(rules, e)
	}
	f.Escalations = &rules

	silences := []configSilence{}
	for i := range st.silences {
		si := &st.silences[i]
		if _, _, ok := si.Window(now); !ok {
			continue // over: nothing to keep
		}
		silences = append(silences, st.exportSilence(si, now))
	}
	f.Silences = &silences

	tags := &configTags{Hosts: map[string][]string{}, Jobs: map[string][]string{}}
	for _, h := range st.hosts {
		if len(h.Tags) > 0 {
			tags.Hosts[h.Hostname] = h.Tags
		}
	}
	for ref, list := range st.jobs.byRef {
		for _, j := range list {
			if len(j.Tags) > 0 && st.jobs.refOf[j.ID] == ref {
				tags.Jobs[ref] = j.Tags
			}
		}
	}
	f.Tags = tags

	retention := []configRetention{}
	for _, r := range st.retention {
		switch {
		case r.JobID != nil:
			if ref, ok := st.jobs.refOf[*r.JobID]; ok {
				retention = append(retention, configRetention{Job: ref, Days: r.Days, MaxOutputBytes: r.MaxOutputBytes})
			}
		case r.Scope == store.RetentionTeam:
			if name := st.teamName(r.TeamID); name != "" {
				retention = append(retention, configRetention{Team: name, Days: r.Days, MaxOutputBytes: r.MaxOutputBytes})
			}
		default:
			retention = append(retention, configRetention{Tag: r.Tag, Days: r.Days, MaxOutputBytes: r.MaxOutputBytes})
		}
	}
	f.Retention = &retention

	pages := []configStatusPage{}
	for _, p := range st.pages {
		cp := configStatusPage{Title: p.Title, Items: []configStatusItem{}}
		if p.TeamID != store.DefaultTeamID {
			cp.Team = st.teamName(&p.TeamID)
		}
		for _, it := range p.Items {
			item := configStatusItem{Tag: it.Tag, Label: it.Label}
			if it.JobID != nil {
				item.Job = st.jobs.refOf[*it.JobID]
			}
			cp.Items = append(cp.Items, item)
		}
		pages = append(pages, cp)
	}
	f.StatusPages = &pages

	teams := []configTeam{}
	for _, t := range st.teams {
		ct := configTeam{Name: t.Name, Members: map[string]string{}}
		if t.RequireApproval || t.ApprovalTTLMinutes != store.DefaultApprovalTTLMinutes {
			ct.Approval = &configApproval{Required: t.RequireApproval, TTLMinutes: t.ApprovalTTLMinutes}
		}
		for _, list := range st.members {
			for _, m := range list {
				if m.TeamID == t.ID {
					ct.Members[m.Email] = m.Role
				}
			}
		}
		teams = append(teams, ct)
	}
	f.Teams = &teams

	owners := &configOwners{Jobs: map[string]string{}, Tags: map[string]string{}}
	for ref, list := range st.jobs.byRef {
		for _, j := range list {
			if st.jobs.refOf[j.ID] != ref {
				continue
			}
			if o := st.ownerRef(j.OwnerUserID, j.OwnerTeamID); o != "" {
				owners.Jobs[ref] = o
			}
		}
	}
	for _, o := range st.tagOwners {
		owners.Tags[o.Tag] = st.ownerRef(o.UserID, o.TeamID)
	}
	f.Owners = owners

	runbooks := &configRunbooks{Jobs: map[string]string{}, Tags: map[string]string{}}
	for _, rb := range st.runbooks {
		switch {
		case rb.Tag != "":
			runbooks.Tags[rb.Tag] = rb.Body
		case rb.JobID != nil:
			if ref, ok := st.jobs.refOf[*rb.JobID]; ok {
				runbooks.Jobs[ref] = rb.Body
			}
		}
	}
	f.Runbooks = runbooks
	return f
}

func (st *configState) exportSilence(si *store.Silence, now time.Time) configSilence {
	cs := configSilence{Scope: silenceScopeAll, Reason: si.Reason, Team: st.teamName(si.Team)}
	switch {
	case si.Tag != "":
		cs.Scope, cs.Tag = silenceScopeTag, si.Tag
	case si.JobID != nil:
		cs.Scope, cs.Job = silenceScopeJob, st.jobs.refOf[*si.JobID]
	case si.HostID != nil:
		cs.Scope, cs.Host = silenceScopeHost, si.Hostname
	}
	if si.StartsAt.After(now) {
		start := si.StartsAt
		cs.StartsAt = &start
	}
	if si.Weekly() {
		d := toSilence(si, now).Weekly
		cs.Weekly = &configWeekly{Days: d.Days, Start: d.Start, DurationMinutes: d.DurationMinutes, Timezone: d.Timezone}
	} else {
		cs.EndsAt = si.EndsAt
	}
	return cs
}

func (s *Server) exportConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, err := s.loadConfigState(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := time.Now().UTC()
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Croncrow %s configuration, exported %s.\n", version.Version, now.Format(time.RFC3339))
	buf.WriteString("# Secrets are not exported: each one is a ${CRONCROW_CFG_…} reference,\n" +
		"# read from the server's environment on import (or left out to keep the\n" +
		"# value the server has). See https://achedon12.github.io/croncrow/config-as-code\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(st.export(now)); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = enc.Close()
	s.audit(r, "config.export", "", auditNote{targetType: "config", target: "configuration"})
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="croncrow-config.yaml"`)
	_, _ = w.Write(buf.Bytes())
}

// --- import -----------------------------------------------------------------------

// configChange is one object the import creates, updates or deletes.
type configChange struct {
	Kind   string        `json:"kind"`
	Key    string        `json:"key"`
	Action string        `json:"action"`
	Fields []fieldChange `json:"fields,omitempty"`
}

// fieldChange is one field of an update; a secret shows neither value.
type fieldChange struct {
	Field  string `json:"field"`
	Old    any    `json:"old"`
	New    any    `json:"new"`
	Secret bool   `json:"secret,omitempty"`
}

// Change actions.
const (
	actionCreate = "create"
	actionUpdate = "update"
	actionDelete = "delete"
)

type configResult struct {
	DryRun    bool           `json:"dry_run"`
	Prune     bool           `json:"prune"`
	Applied   bool           `json:"applied"`
	Changes   []configChange `json:"changes"`
	Created   int            `json:"created"`
	Updated   int            `json:"updated"`
	Deleted   int            `json:"deleted"`
	Unchanged int            `json:"unchanged"`
}

// plannedEscalation is a rule to save once its channels have ids.
type plannedEscalation struct {
	rule            *store.EscalationRule
	channel, target string
}

// deletion is a row an import deletes.
type deletion struct {
	table string
	id    int64
}

// configPlan is what an import changes, validated.
type configPlan struct {
	result      configResult
	deletes     []deletion
	settings    []setting
	hostTags    map[int64][]string
	jobTags     map[int64][]string
	channels    []*store.Channel
	escalations []plannedEscalation
	silences    []*store.Silence
	retention   []*store.RetentionRule
	pages       []*store.StatusPage
	problems    []string
	// Teams by lowercase name: the server's, and the file's new ones with
	// a placeholder id (-1, -2...), the index in newTeams.
	teamIDs     map[string]int64
	newTeams    []string
	teamMembers map[int64]map[int64]string
	// teamApproval: the four-eyes approval of the teams whose file entry
	// changes it.
	teamApproval map[int64]configApproval
	jobOwners    map[int64]store.Owner
	tagOwners    map[string]store.Owner
	// runbooks: the new bodies of runbooks (empty: deleted), saved as a
	// new version by the account that imports.
	runbooks   map[store.RunbookKey]string
	actorID    *int64
	actorEmail string
}

// team resolves a team name of the file: nil for "", an error for a team
// neither the server nor the file has.
func (p *configPlan) team(name string) (*int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	id, ok := p.teamIDs[strings.ToLower(name)]
	if !ok {
		return nil, fmt.Errorf("unknown team %q", name)
	}
	return &id, nil
}

func (p *configPlan) problem(where string, err error) {
	if len(p.problems) < 50 {
		p.problems = append(p.problems, where+": "+err.Error())
	}
}

func (p *configPlan) change(kind, key, action string, fields []fieldChange) {
	if action == actionUpdate && len(fields) == 0 {
		p.result.Unchanged++
		return
	}
	switch action {
	case actionCreate:
		p.result.Created++
	case actionUpdate:
		p.result.Updated++
	case actionDelete:
		p.result.Deleted++
	}
	p.result.Changes = append(p.result.Changes, configChange{Kind: kind, Key: key, Action: action, Fields: fields})
}

// diff adds a field change when old and new differ.
func diff(fields *[]fieldChange, name string, old, new any) {
	if !reflect.DeepEqual(old, new) {
		*fields = append(*fields, fieldChange{Field: name, Old: old, New: new})
	}
}

// parseConfig reads a configuration file, refusing unknown fields.
func parseConfig(data []byte) (*configFile, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f configFile
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, fmt.Errorf("not a configuration file: %v", err)
	}
	if f.Version != configVersion {
		return nil, fmt.Errorf("version must be %d", configVersion)
	}
	for name, n := range map[string]int{"channels": lenOf(f.Channels), "escalations": lenOf(f.Escalations), "silences": lenOf(f.Silences),
		"retention": lenOf(f.Retention), "status_pages": lenOf(f.StatusPages), "teams": lenOf(f.Teams)} {
		if n > maxConfigItems {
			return nil, fmt.Errorf("%s: at most %d", name, maxConfigItems)
		}
	}
	if f.Owners != nil && (len(f.Owners.Jobs) > maxConfigItems*10 || len(f.Owners.Tags) > store.MaxTagOwners) {
		return nil, fmt.Errorf("owners: at most %d jobs and %d tags", maxConfigItems*10, store.MaxTagOwners)
	}
	if f.Runbooks != nil && (len(f.Runbooks.Jobs) > maxConfigItems*10 || len(f.Runbooks.Tags) > store.MaxTagRunbooks) {
		return nil, fmt.Errorf("runbooks: at most %d jobs and %d tags", maxConfigItems*10, store.MaxTagRunbooks)
	}
	if f.Tags != nil && (len(f.Tags.Hosts) > maxConfigItems*10 || len(f.Tags.Jobs) > maxConfigItems*10) {
		return nil, fmt.Errorf("tags: at most %d hosts and %d jobs", maxConfigItems*10, maxConfigItems*10)
	}
	return &f, nil
}

func lenOf[T any](list *[]T) int {
	if list == nil {
		return 0
	}
	return len(*list)
}

// plan compares a file with the server and validates every object with
// the API's own checks. Sections the file leaves out are not touched;
// with prune, the objects of the sections it has but not the file are
// deleted.
func (s *Server) plan(ctx context.Context, st *configState, f *configFile, prune bool, lookup func(string) (string, bool), now time.Time) (*configPlan, error) {
	p := &configPlan{hostTags: map[int64][]string{}, jobTags: map[int64][]string{}, teamIDs: map[string]int64{},
		teamMembers: map[int64]map[int64]string{}, teamApproval: map[int64]configApproval{}, jobOwners: map[int64]store.Owner{}, tagOwners: map[string]store.Owner{},
		runbooks: map[store.RunbookKey]string{}}
	p.result.Prune = prune
	if f.Settings != nil {
		p.planSettings(st, f.Settings)
	}
	for _, t := range st.teams {
		p.teamIDs[strings.ToLower(t.Name)] = t.ID
	}
	if f.Teams != nil {
		p.planTeams(st, *f.Teams)
	}
	// Channel names, known once the import is applied: the existing ids,
	// and placeholders for the new ones.
	channelIDs := map[string]int64{}
	if f.Channels != nil {
		p.planChannels(st, *f.Channels, prune, lookup, channelIDs)
	} else {
		for _, c := range st.channels {
			channelIDs[c.Name] = c.ID
		}
	}
	if f.Escalations != nil {
		p.planEscalations(st, *f.Escalations, prune, channelIDs)
	} else {
		p.cascadeEscalations(st)
	}
	if f.Silences != nil {
		if err := s.planSilences(ctx, st, *f.Silences, prune, now, p); err != nil {
			return nil, err
		}
	}
	if f.Tags != nil {
		p.planTags(st, f.Tags, prune)
	}
	if f.Retention != nil {
		if err := s.planRetention(ctx, st, *f.Retention, prune, p); err != nil {
			return nil, err
		}
	}
	if f.StatusPages != nil {
		if err := s.planPages(ctx, st, *f.StatusPages, prune, p); err != nil {
			return nil, err
		}
	}
	if f.Owners != nil {
		p.planOwners(st, f.Owners, prune)
	}
	if f.Runbooks != nil {
		p.planRunbooks(st, f.Runbooks, prune)
	}
	return p, nil
}

// planTeams creates the file's new teams and, for the teams that list
// members, replaces them. Teams are never deleted by an import (their
// hosts and jobs would have nowhere to go).
func (p *configPlan) planTeams(st *configState, list []configTeam) {
	byEmail := map[string]*store.User{}
	for i := range st.users {
		byEmail[strings.ToLower(st.users[i].Email)] = &st.users[i]
	}
	seen := map[string]bool{}
	for i, ct := range list {
		name := strings.TrimSpace(ct.Name)
		where := fmt.Sprintf("teams[%d] (%s)", i+1, name)
		if err := validTeamName(name); err != nil {
			p.problem(where, err)
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			p.problem(where, errors.New("two teams have this name"))
			continue
		}
		seen[key] = true
		id, exists := p.teamIDs[key]
		if !exists {
			p.newTeams = append(p.newTeams, name)
			id = -int64(len(p.newTeams))
			p.teamIDs[key] = id
			p.change("team", name, actionCreate, nil)
		}
		approval, ok := p.planTeamApproval(st, where, id, exists, ct.Approval)
		if !ok {
			continue
		}
		if ct.Members == nil {
			if exists {
				p.change("team", name, actionUpdate, approval)
			}
			continue
		}
		members := map[int64]string{}
		var names []string
		failed := false
		for email, role := range ct.Members {
			u := byEmail[strings.ToLower(strings.TrimSpace(email))]
			switch {
			case u == nil:
				p.problem(where, fmt.Errorf("unknown account %q", email))
				failed = true
			case u.IsAdmin():
				p.problem(where, fmt.Errorf("%s is a server administrator, who sees every team", email))
				failed = true
			case !store.ValidTeamRole(role):
				p.problem(where, fmt.Errorf("%s: role must be admin, editor or viewer", email))
				failed = true
			default:
				members[u.ID] = role
				names = append(names, u.Email+" ("+role+")")
			}
		}
		if failed {
			continue
		}
		sort.Strings(names)
		p.teamMembers[id] = members
		if !exists {
			continue
		}
		var old []string
		for _, m := range st.members {
			for _, tm := range m {
				if tm.TeamID == id {
					old = append(old, tm.Email+" ("+tm.Role+")")
				}
			}
		}
		sort.Strings(old)
		if old == nil {
			old = []string{}
		}
		if names == nil {
			names = []string{}
		}
		var fields []fieldChange
		diff(&fields, "members", old, names)
		p.change("team", name, actionUpdate, append(fields, approval...))
	}
}

// planTeamApproval checks the four-eyes approval of a team of the file
// (nil: left as it is) and keeps it to apply when it changes: the changed
// fields, and false on a problem.
func (p *configPlan) planTeamApproval(st *configState, where string, id int64, exists bool, a *configApproval) ([]fieldChange, bool) {
	if a == nil {
		return nil, true
	}
	want := *a
	if want.TTLMinutes == 0 {
		want.TTLMinutes = store.DefaultApprovalTTLMinutes
	}
	if want.TTLMinutes < store.MinApprovalTTLMinutes || want.TTLMinutes > store.MaxApprovalTTLMinutes {
		p.problem(where, fmt.Errorf("approval.ttl_minutes must be from %d to %d", store.MinApprovalTTLMinutes, store.MaxApprovalTTLMinutes))
		return nil, false
	}
	cur := configApproval{TTLMinutes: store.DefaultApprovalTTLMinutes}
	if exists {
		for _, t := range st.teams {
			if t.ID == id {
				cur = configApproval{Required: t.RequireApproval, TTLMinutes: t.ApprovalTTLMinutes}
			}
		}
	}
	var fields []fieldChange
	diff(&fields, "approval.required", cur.Required, want.Required)
	diff(&fields, "approval.ttl_minutes", cur.TTLMinutes, want.TTLMinutes)
	if len(fields) > 0 {
		p.teamApproval[id] = want
	}
	return fields, true
}

// owner resolves an owner of the file: an account's email or
// "team:<name>"; "" is none.
func (p *configPlan) owner(st *configState, ref string) (store.Owner, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return store.Owner{}, nil
	}
	if name, ok := strings.CutPrefix(ref, "team:"); ok {
		id, err := p.team(name)
		if err != nil || id == nil {
			return store.Owner{}, fmt.Errorf("unknown team %q", name)
		}
		return store.Owner{TeamID: id}, nil
	}
	for i := range st.users {
		if strings.EqualFold(st.users[i].Email, ref) {
			return store.Owner{UserID: &st.users[i].ID}, nil
		}
	}
	return store.Owner{}, fmt.Errorf("unknown account %q", ref)
}

// canOwn reports whether an owner may answer for a job of a team: an
// account that sees the team, or the team itself.
func (p *configPlan) canOwn(st *configState, o store.Owner, team int64) bool {
	if o.TeamID != nil {
		return *o.TeamID == team
	}
	if o.UserID == nil {
		return true
	}
	for i := range st.users {
		if st.users[i].ID == *o.UserID && st.users[i].IsAdmin() {
			return true
		}
	}
	if m, ok := p.teamMembers[team]; ok {
		_, in := m[*o.UserID]
		return in
	}
	for _, tm := range st.members[*o.UserID] {
		if tm.TeamID == team {
			return true
		}
	}
	return false
}

func (p *configPlan) planOwners(st *configState, f *configOwners, prune bool) {
	refs := sortedNames(f.Jobs)
	listed := map[int64]bool{}
	for _, ref := range refs {
		where := "owners.jobs." + ref
		j, err := st.jobs.find(ref)
		if err != nil {
			p.problem(where, err)
			continue
		}
		o, err := p.owner(st, f.Jobs[ref])
		if err != nil {
			p.problem(where, err)
			continue
		}
		if !p.canOwn(st, o, j.TeamID) {
			p.problem(where, errors.New("the owner must be the job's team or an account that sees it"))
			continue
		}
		listed[j.ID] = true
		old := st.ownerRef(j.OwnerUserID, j.OwnerTeamID)
		var fields []fieldChange
		diff(&fields, "owner", old, strings.TrimSpace(f.Jobs[ref]))
		if old != "" && strings.EqualFold(old, strings.TrimSpace(f.Jobs[ref])) {
			fields = nil
		}
		if len(fields) > 0 {
			p.jobOwners[j.ID] = o
		}
		p.change("owner", "job "+ref, actionUpdate, fields)
	}
	if prune {
		for ref, list := range st.jobs.byRef {
			for _, j := range list {
				if st.jobs.refOf[j.ID] != ref || listed[j.ID] || (j.OwnerUserID == nil && j.OwnerTeamID == nil) {
					continue
				}
				p.jobOwners[j.ID] = store.Owner{}
				p.change("owner", "job "+ref, actionDelete, nil)
			}
		}
	}
	current := map[string]string{}
	for _, o := range st.tagOwners {
		current[o.Tag] = st.ownerRef(o.UserID, o.TeamID)
	}
	for _, tag := range sortedNames(f.Tags) {
		where := "owners.tags." + tag
		if !store.ValidTag(tag) {
			p.problem(where, errors.New("tag must be 1 to 32 lowercase letters, digits, - or _"))
			continue
		}
		o, err := p.owner(st, f.Tags[tag])
		if err != nil {
			p.problem(where, err)
			continue
		}
		old, had := current[tag]
		switch {
		case !had:
			p.tagOwners[tag] = o
			p.change("owner", "tag "+tag, actionCreate, nil)
		case !strings.EqualFold(old, strings.TrimSpace(f.Tags[tag])):
			p.tagOwners[tag] = o
			p.change("owner", "tag "+tag, actionUpdate, []fieldChange{{Field: "owner", Old: old, New: strings.TrimSpace(f.Tags[tag])}})
		default:
			p.result.Unchanged++
		}
	}
	if prune {
		for tag := range current {
			if _, ok := f.Tags[tag]; !ok {
				p.tagOwners[tag] = store.Owner{}
				p.change("owner", "tag "+tag, actionDelete, nil)
			}
		}
	}
	if len(current)+len(f.Tags) > store.MaxTagOwners {
		n := 0
		for tag := range current {
			if _, ok := f.Tags[tag]; !ok && !prune {
				n++
			}
		}
		if n+len(f.Tags) > store.MaxTagOwners {
			p.problem("owners.tags", fmt.Errorf("too many tag owners (at most %d)", store.MaxTagOwners))
		}
	}
}

// runbookSize describes a runbook in a diff: its lines and size.
func runbookSize(body string) string {
	return fmt.Sprintf("%d lines, %s", strings.Count(body, "\n")+1, sizeText(len(body)))
}

// planRunbooks saves the runbooks whose text changes; with prune, those
// of the jobs and tags the file leaves out are deleted.
func (p *configPlan) planRunbooks(st *configState, f *configRunbooks, prune bool) {
	current := map[store.RunbookKey]string{}
	tags := 0
	for _, rb := range st.runbooks {
		if rb.Tag != "" {
			current[store.RunbookKey{Tag: rb.Tag}] = rb.Body
			tags++
		} else if rb.JobID != nil {
			current[store.RunbookKey{JobID: *rb.JobID}] = rb.Body
		}
	}
	listed := map[store.RunbookKey]bool{}
	plan := func(k store.RunbookKey, where, key, text string) {
		body, err := store.NormalizeRunbook(text)
		if err != nil {
			p.problem(where, err)
			return
		}
		listed[k] = true
		old, had := current[k]
		switch {
		case old == body:
			p.result.Unchanged++
		case body == "":
			p.runbooks[k] = ""
			p.change("runbook", key, actionDelete, nil)
		case !had:
			p.runbooks[k] = body
			p.change("runbook", key, actionCreate, nil)
			if k.Tag != "" {
				tags++
			}
		default:
			p.runbooks[k] = body
			p.change("runbook", key, actionUpdate, []fieldChange{{Field: "body", Old: runbookSize(old), New: runbookSize(body)}})
		}
	}
	for _, ref := range sortedNames(f.Jobs) {
		where := "runbooks.jobs." + ref
		j, err := st.jobs.find(ref)
		if err != nil {
			p.problem(where, err)
			continue
		}
		plan(store.RunbookKey{JobID: j.ID}, where, "job "+ref, f.Jobs[ref])
	}
	for _, tag := range sortedNames(f.Tags) {
		where := "runbooks.tags." + tag
		if !store.ValidTag(tag) {
			p.problem(where, errors.New("tag must be 1 to 32 lowercase letters, digits, - or _"))
			continue
		}
		plan(store.RunbookKey{Tag: tag}, where, "tag "+tag, f.Tags[tag])
	}
	if prune {
		for _, rb := range st.runbooks {
			k, key := store.RunbookKey{Tag: rb.Tag}, "tag "+rb.Tag
			if rb.Tag == "" {
				ref, ok := st.jobs.refOf[*rb.JobID]
				if !ok {
					continue
				}
				k, key = store.RunbookKey{JobID: *rb.JobID}, "job "+ref
			}
			if !listed[k] {
				p.runbooks[k] = ""
				p.change("runbook", key, actionDelete, nil)
			}
		}
	}
	if tags > store.MaxTagRunbooks {
		p.problem("runbooks.tags", fmt.Errorf("too many tag runbooks (at most %d)", store.MaxTagRunbooks))
	}
}

func (p *configPlan) planSettings(st *configState, b *settingsBody) {
	if err := b.validate(); err != nil {
		p.problem("settings", err)
		return
	}
	var fields []fieldChange
	for _, v := range b.values() {
		if st.settings[v.key] != v.value {
			fields = append(fields, fieldChange{Field: v.key, Old: st.settings[v.key], New: v.value})
			p.settings = append(p.settings, v)
		}
	}
	p.change("settings", "server", actionUpdate, fields)
}

func (p *configPlan) planChannels(st *configState, list []configChannel, prune bool, lookup func(string) (string, bool), ids map[string]int64) {
	byName := map[string][]*store.Channel{}
	for i := range st.channels {
		byName[st.channels[i].Name] = append(byName[st.channels[i].Name], &st.channels[i])
	}
	seen := map[string]bool{}
	for i, cc := range list {
		where := fmt.Sprintf("channels[%d]", i+1)
		name := strings.TrimSpace(cc.Name)
		if name != "" {
			where += " (" + name + ")"
		}
		if seen[name] {
			p.problem(where, errors.New("two channels have this name"))
			continue
		}
		seen[name] = true
		if len(byName[name]) > 1 {
			p.problem(where, errors.New("several channels of the server have this name: rename them first"))
			continue
		}
		team, err := p.team(cc.Team)
		if err != nil {
			p.problem(where, err)
			continue
		}
		b := channelBody{Name: cc.Name, Type: cc.Type, Events: cc.Events, Tags: cc.Tags, ExcludeTags: cc.ExcludeTags, Enabled: cc.Enabled, Config: map[string]string{},
			TeamID: team}
		failed := false
		for k, v := range cc.Config {
			val, err := resolveRef(strings.TrimSpace(cc.Name), cc.Type, k, v, lookup)
			if err != nil {
				p.problem(where+": config."+k, err)
				failed = true
			}
			b.Config[k] = val
		}
		if failed {
			continue
		}
		var old *store.Channel
		c := &store.Channel{}
		if list := byName[name]; len(list) == 1 {
			old = list[0]
			cfg := map[string]string{}
			for k, v := range old.Config {
				cfg[k] = v
				// A secret left out keeps the server's value: sent masked,
				// as the API would get it back.
				if _, given := b.Config[k]; !given && v != "" && cc.Type == old.Type && secretKey(old.Type, k) {
					switch k {
					case "url":
						b.Config[k] = maskURL(v, old.Type)
					case notify.KeyHeaders:
						b.Config[k] = notify.MaskHeaders(v, secretMask)
					default:
						b.Config[k] = secretMask
					}
				}
			}
			*c = *old
			c.Config = cfg
		}
		if err := b.apply(c); err != nil {
			p.problem(where, err)
			continue
		}
		if err := notify.Validate(c); err != nil {
			p.problem(where, err)
			continue
		}
		p.channels = append(p.channels, c)
		if old == nil {
			ids[c.Name] = -int64(len(p.channels))
			p.change("channel", c.Name, actionCreate, nil)
			continue
		}
		ids[c.Name] = c.ID
		var fields []fieldChange
		diff(&fields, "type", old.Type, c.Type)
		diff(&fields, "enabled", old.Enabled, c.Enabled)
		diff(&fields, "events", old.Events, c.Events)
		diff(&fields, "tags", old.Tags, c.Tags)
		diff(&fields, "exclude_tags", old.ExcludeTags, c.ExcludeTags)
		diff(&fields, "team", st.teamName(old.TeamID), strings.TrimSpace(cc.Team))
		keys := map[string]bool{}
		for k := range old.Config {
			keys[k] = true
		}
		for k := range c.Config {
			keys[k] = true
		}
		for _, k := range sortedKeys(keys) {
			ov, nv := old.Config[k], c.Config[k]
			if ov == nv {
				continue
			}
			if shownMasked(old.Type, k, ov) || shownMasked(c.Type, k, nv) {
				fields = append(fields, fieldChange{Field: "config." + k, Secret: true})
				continue
			}
			fields = append(fields, fieldChange{Field: "config." + k, Old: ov, New: nv})
		}
		p.change("channel", c.Name, actionUpdate, fields)
	}
	for _, c := range st.channels {
		if seen[c.Name] {
			continue
		}
		if prune {
			p.deletes = append(p.deletes, deletion{"channels", c.ID})
			p.change("channel", c.Name, actionDelete, nil)
			continue
		}
		if _, dup := ids[c.Name]; !dup {
			ids[c.Name] = c.ID
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (p *configPlan) planEscalations(st *configState, list []configEscalation, prune bool, ids map[string]int64) {
	byName := map[string][]*store.EscalationRule{}
	for i := range st.escalations {
		byName[st.escalations[i].Name] = append(byName[st.escalations[i].Name], &st.escalations[i])
	}
	known := map[int64]bool{}
	for _, id := range ids {
		known[id] = true
	}
	channel := func(name string) *int64 {
		if id, ok := ids[name]; ok {
			return &id
		}
		return nil
	}
	seen := map[string]bool{}
	for i, ce := range list {
		name := strings.TrimSpace(ce.Name)
		where := fmt.Sprintf("escalations[%d] (%s)", i+1, name)
		if seen[name] {
			p.problem(where, errors.New("two escalation rules have this name"))
			continue
		}
		seen[name] = true
		if len(byName[name]) > 1 {
			p.problem(where, errors.New("several escalation rules of the server have this name: rename them first"))
			continue
		}
		b := escalationBody{Name: ce.Name, Match: ce.Match, Tag: ce.Tag, AfterMinutes: ce.AfterMinutes, Enabled: ce.Enabled}
		if ce.Match == store.MatchChannel {
			b.ChannelID = channel(ce.Channel)
			if b.ChannelID == nil {
				p.problem(where, fmt.Errorf("channel %q: no such channel", ce.Channel))
				continue
			}
		}
		target := channel(ce.Target)
		if target == nil {
			p.problem(where, fmt.Errorf("target %q: no such channel", ce.Target))
			continue
		}
		b.TargetChannelID = *target
		rule := &store.EscalationRule{Enabled: true}
		var old *store.EscalationRule
		if list := byName[name]; len(list) == 1 {
			old = list[0]
			*rule = *old
		}
		if err := escalationFrom(&b, rule, func(id int64) bool { return known[id] }); err != nil {
			p.problem(where, err)
			continue
		}
		pe := plannedEscalation{rule: rule, target: ce.Target}
		if rule.ChannelID != nil {
			pe.channel = ce.Channel
		}
		p.escalations = append(p.escalations, pe)
		if old == nil {
			p.change("escalation", rule.Name, actionCreate, nil)
			continue
		}
		oldChannel := ""
		if old.ChannelID != nil {
			oldChannel = st.channelName(*old.ChannelID)
		}
		var fields []fieldChange
		diff(&fields, "match", old.Match, rule.Match)
		diff(&fields, "channel", oldChannel, pe.channel)
		diff(&fields, "tag", old.Tag, rule.Tag)
		diff(&fields, "after_minutes", old.AfterMinutes, rule.AfterMinutes)
		diff(&fields, "target", st.channelName(old.TargetChannelID), pe.target)
		diff(&fields, "enabled", old.Enabled, rule.Enabled)
		p.change("escalation", rule.Name, actionUpdate, fields)
	}
	kept := 0
	for _, r := range st.escalations {
		switch {
		case seen[r.Name]:
		case prune:
			p.deletes = append(p.deletes, deletion{"escalation_rules", r.ID})
			p.change("escalation", r.Name, actionDelete, nil)
		default:
			kept++
		}
	}
	if kept+len(p.escalations) > maxEscalationRules {
		p.problem("escalations", fmt.Errorf("too many escalation rules (at most %d)", maxEscalationRules))
	}
}

// cascadeEscalations lists the escalation rules that go with the
// channels the import deletes, when the file has no escalations.
func (p *configPlan) cascadeEscalations(st *configState) {
	gone := map[int64]bool{}
	for _, d := range p.deletes {
		if d.table == "channels" {
			gone[d.id] = true
		}
	}
	for _, r := range st.escalations {
		if gone[r.TargetChannelID] || r.ChannelID != nil && gone[*r.ChannelID] {
			p.change("escalation", r.Name, actionDelete, nil)
		}
	}
}

// silenceKey is what identifies a silence: everything it says, but a
// start that is already past.
func silenceKey(si *store.Silence, now time.Time, target string) string {
	k := fmt.Sprintf("%s|%q", target, si.Reason)
	if si.StartsAt.After(now) {
		k += "|from " + si.StartsAt.UTC().Format(time.RFC3339)
	}
	if si.Weekly() {
		return k + fmt.Sprintf("|weekly %d %d %d %s", si.Weekdays, si.StartMinute, si.DurationMinutes, si.Timezone)
	}
	return k + "|until " + si.EndsAt.UTC().Format(time.RFC3339)
}

// silenceTarget names what a silence covers: "all", "host db-1"...
func silenceTarget(scope, name string) string {
	if scope == silenceScopeAll || scope == "" {
		return silenceScopeAll
	}
	return scope + " " + name
}

func (s *Server) planSilences(ctx context.Context, st *configState, list []configSilence, prune bool, now time.Time, p *configPlan) error {
	hosts := map[string][]int64{}
	for _, h := range st.hosts {
		hosts[h.Hostname] = append(hosts[h.Hostname], h.ID)
	}
	existing := map[string]bool{}
	for i := range st.silences {
		d := toSilence(&st.silences[i], now)
		name := silenceName(d)
		if d.JobID != nil {
			name = st.jobs.refOf[*d.JobID]
		}
		existing[silenceKey(&st.silences[i], now, silenceTarget(d.Scope, name))+"|team "+strings.ToLower(st.teamName(st.silences[i].Team))] = true
	}
	keys := map[string]bool{}
	for i, cs := range list {
		where := fmt.Sprintf("silences[%d]", i+1)
		b := silenceBody{Scope: cs.Scope, Tag: cs.Tag, Reason: cs.Reason, StartsAt: cs.StartsAt, EndsAt: cs.EndsAt}
		if cs.Weekly != nil {
			b.Weekly = &weeklyDTO{Days: cs.Weekly.Days, Start: cs.Weekly.Start, DurationMinutes: cs.Weekly.DurationMinutes, Timezone: cs.Weekly.Timezone}
		}
		name := ""
		switch cs.Scope {
		case silenceScopeHost:
			name = cs.Host
			ids := hosts[cs.Host]
			if len(ids) != 1 {
				p.problem(where, fmt.Errorf("host %q: %s", cs.Host, map[bool]string{true: "several hosts have this name", false: "no such host"}[len(ids) > 1]))
				continue
			}
			b.HostID = &ids[0]
		case silenceScopeJob:
			name = cs.Job
			j, err := st.jobs.find(cs.Job)
			if err != nil {
				p.problem(where, err)
				continue
			}
			b.JobID = &j.ID
		case silenceScopeTag:
			name = strings.ToLower(strings.TrimSpace(cs.Tag))
		}
		si, err := s.silenceFrom(ctx, &b, now)
		if err != nil {
			p.problem(where, err)
			continue
		}
		if si.Team, err = p.team(cs.Team); err != nil {
			p.problem(where, err)
			continue
		}
		if si.Team != nil && (si.HostID != nil || si.JobID != nil) {
			p.problem(where, errors.New("team is for a silence on a tag or on everything (a host or job has its own)"))
			continue
		}
		key := silenceKey(si, now, silenceTarget(cs.Scope, name)) + "|team " + strings.ToLower(strings.TrimSpace(cs.Team))
		if keys[key] {
			p.problem(where, errors.New("the same silence is listed twice"))
			continue
		}
		keys[key] = true
		if !existing[key] {
			p.silences = append(p.silences, si)
			p.change("silence", silenceTarget(cs.Scope, name), actionCreate, nil)
		} else {
			p.result.Unchanged++
		}
	}
	kept := 0
	for i := range st.silences {
		si := &st.silences[i]
		d := toSilence(si, now)
		name := silenceName(d)
		if d.JobID != nil {
			name = st.jobs.refOf[*d.JobID]
		}
		target := silenceTarget(d.Scope, name)
		switch {
		case keys[silenceKey(si, now, target)+"|team "+strings.ToLower(st.teamName(si.Team))]:
			kept++
		case prune:
			p.deletes = append(p.deletes, deletion{"silences", si.ID})
			p.change("silence", target, actionDelete, nil)
		default:
			kept++
		}
	}
	if kept+len(p.silences) > maxSilences {
		p.problem("silences", fmt.Errorf("too many silences (at most %d)", maxSilences))
	}
	return nil
}

func (p *configPlan) planTags(st *configState, t *configTags, prune bool) {
	hosts := map[string][]*store.Host{}
	for i := range st.hosts {
		hosts[st.hosts[i].Hostname] = append(hosts[st.hosts[i].Hostname], &st.hosts[i])
	}
	given := map[int64]bool{}
	for _, name := range sortedNames(t.Hosts) {
		where := "tags.hosts." + name
		list := hosts[name]
		if len(list) != 1 {
			p.problem(where, errors.New(map[bool]string{true: "several hosts have this name", false: "no such host"}[len(list) > 1]))
			continue
		}
		tags, err := store.NormalizeTags(t.Hosts[name])
		if err != nil {
			p.problem(where, err)
			continue
		}
		h := list[0]
		given[h.ID] = true
		p.tagChange("host_tags", name, h.Tags, tags, func() { p.hostTags[h.ID] = tags })
	}
	if prune {
		for _, h := range st.hosts {
			if !given[h.ID] && len(h.Tags) > 0 {
				id := h.ID
				p.hostTags[id] = []string{}
				p.change("host_tags", h.Hostname, actionDelete, nil)
			}
		}
	}
	givenJobs := map[int64]bool{}
	for _, ref := range sortedNames(t.Jobs) {
		where := "tags.jobs." + ref
		j, err := st.jobs.find(ref)
		if err != nil {
			p.problem(where, err)
			continue
		}
		tags, err := store.NormalizeTags(t.Jobs[ref])
		if err != nil {
			p.problem(where, err)
			continue
		}
		givenJobs[j.ID] = true
		p.tagChange("job_tags", ref, j.Tags, tags, func() { p.jobTags[j.ID] = tags })
	}
	if prune {
		for _, list := range st.jobs.byRef {
			for _, j := range list {
				if !givenJobs[j.ID] && len(j.Tags) > 0 && p.jobTags[j.ID] == nil {
					p.jobTags[j.ID] = []string{}
					p.change("job_tags", st.jobs.refOf[j.ID], actionDelete, nil)
				}
			}
		}
	}
}

// tagChange records new tags for a host or a job, when they change.
func (p *configPlan) tagChange(kind, key string, old, tags []string, set func()) {
	if old == nil {
		old = []string{}
	}
	switch {
	case reflect.DeepEqual(old, tags):
		p.result.Unchanged++
	case len(old) == 0:
		set()
		p.change(kind, key, actionCreate, []fieldChange{{Field: "tags", Old: old, New: tags}})
	default:
		set()
		p.change(kind, key, actionUpdate, []fieldChange{{Field: "tags", Old: old, New: tags}})
	}
}

func sortedNames[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Server) planRetention(ctx context.Context, st *configState, list []configRetention, prune bool, p *configPlan) error {
	existing := map[string]*store.RetentionRule{}
	keyOf := func(r *store.RetentionRule) string {
		switch {
		case r.JobID != nil:
			return "job " + st.jobs.refOf[*r.JobID]
		case r.Scope == store.RetentionTeam && r.TeamID != nil && *r.TeamID < 0:
			return "team " + strings.ToLower(p.newTeams[-*r.TeamID-1])
		case r.Scope == store.RetentionTeam:
			return "team " + strings.ToLower(st.teamName(r.TeamID))
		}
		return "tag " + r.Tag
	}
	for i := range st.retention {
		existing[keyOf(&st.retention[i])] = &st.retention[i]
	}
	seen := map[string]bool{}
	for i, cr := range list {
		where := fmt.Sprintf("retention[%d]", i+1)
		size := cr.MaxOutputBytes
		b := retentionBody{Scope: store.RetentionTag, Tag: cr.Tag, Days: cr.Days, MaxOutputBytes: &size}
		if n := len(slices.DeleteFunc([]string{cr.Job, cr.Tag, cr.Team}, func(v string) bool { return v == "" })); n > 1 {
			p.problem(where, errors.New("give one of job, tag or team"))
			continue
		}
		switch {
		case cr.Job != "":
			j, err := st.jobs.find(cr.Job)
			if err != nil {
				p.problem(where, err)
				continue
			}
			b.Scope, b.JobID = store.RetentionJob, &j.ID
		case cr.Team != "":
			team, err := p.team(cr.Team)
			if err != nil {
				p.problem(where, err)
				continue
			}
			b.Scope, b.TeamID, b.newTeam = store.RetentionTeam, team, *team < 0
		}
		rule, _, err := s.retentionRuleFrom(ctx, &b)
		if err != nil {
			var se storeError
			if errors.As(err, &se) {
				return se.err
			}
			p.problem(where, err)
			continue
		}
		key := keyOf(rule)
		if seen[key] {
			p.problem(where, errors.New("two rules are for the same "+strings.SplitN(key, " ", 2)[0]))
			continue
		}
		seen[key] = true
		old := existing[key]
		if old == nil {
			p.retention = append(p.retention, rule)
			p.change("retention", key, actionCreate, nil)
			continue
		}
		if old.Days != rule.Days || old.MaxOutputBytes != rule.MaxOutputBytes {
			p.retention = append(p.retention, rule)
		}
		var fields []fieldChange
		diff(&fields, "days", old.Days, rule.Days)
		diff(&fields, "max_output_bytes", old.MaxOutputBytes, rule.MaxOutputBytes)
		p.change("retention", key, actionUpdate, fields)
	}
	kept := 0
	for i := range st.retention {
		r := &st.retention[i]
		switch key := keyOf(r); {
		case seen[key]:
		case prune:
			p.deletes = append(p.deletes, deletion{"retention_rules", r.ID})
			p.change("retention", key, actionDelete, nil)
		default:
			kept++
		}
	}
	if kept+len(seen) > store.MaxRetentionRules {
		p.problem("retention", fmt.Errorf("too many retention rules (at most %d)", store.MaxRetentionRules))
	}
	return nil
}

func (s *Server) planPages(ctx context.Context, st *configState, list []configStatusPage, prune bool, p *configPlan) error {
	byTitle := map[string][]*store.StatusPage{}
	for i := range st.pages {
		byTitle[st.pages[i].Title] = append(byTitle[st.pages[i].Title], &st.pages[i])
	}
	itemsOf := func(items []store.StatusItem) []string {
		out := make([]string, 0, len(items))
		for _, it := range items {
			if it.JobID != nil {
				out = append(out, "job "+st.jobs.refOf[*it.JobID]+": "+it.Label)
			} else {
				out = append(out, "tag "+it.Tag+": "+it.Label)
			}
		}
		return out
	}
	seen := map[string]bool{}
	for i, cp := range list {
		title := strings.TrimSpace(cp.Title)
		where := fmt.Sprintf("status_pages[%d] (%s)", i+1, title)
		if seen[title] {
			p.problem(where, errors.New("two status pages have this title"))
			continue
		}
		seen[title] = true
		if len(byTitle[title]) > 1 {
			p.problem(where, errors.New("several status pages of the server have this title: rename them first"))
			continue
		}
		team, err := p.team(cp.Team)
		if err != nil {
			p.problem(where, err)
			continue
		}
		b := statusPageBody{Title: cp.Title}
		failed := false
		for n, it := range cp.Items {
			item := statusItemBody{Kind: "tag", Tag: it.Tag, Label: it.Label}
			if it.Job != "" {
				j, err := st.jobs.find(it.Job)
				if err != nil {
					p.problem(fmt.Sprintf("%s: item %d", where, n+1), err)
					failed = true
					continue
				}
				item.Kind, item.JobID = "job", &j.ID
			}
			b.Items = append(b.Items, item)
		}
		if failed {
			continue
		}
		page := &store.StatusPage{}
		var old *store.StatusPage
		if list := byTitle[title]; len(list) == 1 {
			old = list[0]
			*page = *old
		}
		page.TeamID = store.DefaultTeamID
		if team != nil {
			page.TeamID = *team
		}
		if err := s.statusPageFrom(ctx, &b, page); err != nil {
			var se storeError
			if errors.As(err, &se) {
				return se.err
			}
			p.problem(where, err)
			continue
		}
		if old == nil {
			page.PublicID = auth.Token("")
			p.pages = append(p.pages, page)
			p.change("status_page", page.Title, actionCreate, nil)
			continue
		}
		var fields []fieldChange
		diff(&fields, "items", itemsOf(old.Items), itemsOf(page.Items))
		diff(&fields, "team", st.teamName(&old.TeamID), st.teamName(&page.TeamID))
		if len(fields) > 0 {
			p.pages = append(p.pages, page)
		}
		p.change("status_page", page.Title, actionUpdate, fields)
	}
	kept := 0
	for _, pg := range st.pages {
		switch {
		case seen[pg.Title]:
		case prune:
			p.deletes = append(p.deletes, deletion{"status_pages", pg.ID})
			p.change("status_page", pg.Title, actionDelete, nil)
		default:
			kept++
		}
	}
	if kept+len(seen) > store.MaxStatusPages {
		p.problem("status_pages", fmt.Errorf("too many status pages (at most %d)", store.MaxStatusPages))
	}
	return nil
}

// apply makes the plan's changes in one transaction.
func (s *Server) apply(ctx context.Context, p *configPlan) error {
	return s.Store.ApplyConfig(ctx, func(tx *store.ConfigTx) error {
		// New teams first: the other objects may name them.
		created := map[int64]int64{}
		for i, name := range p.newTeams {
			id, err := tx.CreateTeam(ctx, name)
			if err != nil {
				return err
			}
			created[-int64(i+1)] = id
		}
		team := func(id *int64) *int64 {
			if id != nil && *id < 0 {
				real := created[*id]
				return &real
			}
			return id
		}
		for id, members := range p.teamMembers {
			if err := tx.SetTeamMembers(ctx, *team(&id), members); err != nil {
				return err
			}
		}
		for id, a := range p.teamApproval {
			if err := tx.SetTeamApproval(ctx, *team(&id), a.Required, a.TTLMinutes); err != nil {
				return err
			}
		}
		for _, c := range p.channels {
			c.TeamID = team(c.TeamID)
		}
		for _, si := range p.silences {
			si.Team = team(si.Team)
		}
		for _, pg := range p.pages {
			pg.TeamID = *team(&pg.TeamID)
		}
		for _, r := range p.retention {
			r.TeamID = team(r.TeamID)
		}
		for _, d := range p.deletes {
			if err := tx.Delete(ctx, d.table, d.id); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		for _, v := range p.settings {
			if err := tx.SetSetting(ctx, v.key, v.value); err != nil {
				return err
			}
		}
		for id, tags := range p.hostTags {
			if err := tx.SetHostTags(ctx, id, tags); err != nil {
				return err
			}
		}
		for id, tags := range p.jobTags {
			if err := tx.SetJobTags(ctx, id, tags); err != nil {
				return err
			}
		}
		ids := map[string]int64{}
		for _, c := range p.channels {
			if err := tx.SaveChannel(ctx, c); err != nil {
				return err
			}
			ids[c.Name] = c.ID
		}
		resolve := func(name string, current int64) int64 {
			if id, ok := ids[name]; ok {
				return id
			}
			return current
		}
		for _, e := range p.escalations {
			if e.rule.ChannelID != nil {
				id := resolve(e.channel, *e.rule.ChannelID)
				e.rule.ChannelID = &id
			}
			e.rule.TargetChannelID = resolve(e.target, e.rule.TargetChannelID)
			err := tx.SaveEscalationRule(ctx, e.rule)
			if errors.Is(err, store.ErrNotFound) {
				// Gone with a channel deleted above: saved anew.
				e.rule.ID = 0
				err = tx.SaveEscalationRule(ctx, e.rule)
			}
			if err != nil {
				return err
			}
		}
		for _, si := range p.silences {
			if err := tx.CreateSilence(ctx, si); err != nil {
				return err
			}
		}
		for _, r := range p.retention {
			if err := tx.SaveRetentionRule(ctx, r); err != nil {
				return err
			}
		}
		for _, pg := range p.pages {
			if err := tx.SaveStatusPage(ctx, pg); err != nil {
				return err
			}
		}
		for id, o := range p.jobOwners {
			o.TeamID = team(o.TeamID)
			if err := tx.SetJobOwner(ctx, id, o); err != nil {
				return err
			}
		}
		for tag, o := range p.tagOwners {
			o.TeamID = team(o.TeamID)
			if err := tx.SetTagOwner(ctx, tag, o); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		for k, body := range p.runbooks {
			if err := tx.SaveRunbook(ctx, k, body, p.actorID, p.actorEmail, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// configContentTypes are the content types an import body may have.
var configContentTypes = map[string]bool{"application/yaml": true, "application/x-yaml": true, "text/yaml": true, "text/x-yaml": true, "text/plain": true}

func queryBool(r *http.Request, name string) (bool, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", name)
	}
	return b, nil
}

func (s *Server) importConfig(w http.ResponseWriter, r *http.Request) {
	dryRun, err := queryBool(r, "dry_run")
	if err == nil {
		var prune bool
		if prune, err = queryBool(r, "prune"); err == nil {
			s.runImport(w, r, dryRun, prune)
			return
		}
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) runImport(w http.ResponseWriter, r *http.Request, dryRun, prune bool) {
	if dryRun {
		auditSkip(r)
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || !configContentTypes[mt] {
			writeError(w, http.StatusUnsupportedMediaType, "expected a YAML file (application/yaml)")
			return
		}
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConfigSize))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the file is too large (1 MB at most)")
			return
		}
		writeError(w, http.StatusBadRequest, "could not read the file")
		return
	}
	f, err := parseConfig(data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "problems": []string{err.Error()}})
		return
	}
	ctx := r.Context()
	st, err := s.loadConfigState(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	p, err := s.plan(ctx, st, f, prune, os.LookupEnv, time.Now().UTC())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(p.problems) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": p.problems[0], "problems": p.problems})
		return
	}
	p.result.DryRun = dryRun
	if p.result.Changes == nil {
		p.result.Changes = []configChange{}
	}
	if dryRun || len(p.result.Changes) == 0 {
		if !dryRun {
			auditSkip(r)
		}
		writeJSON(w, http.StatusOK, p.result)
		return
	}
	p.actorID, p.actorEmail = actor(r)
	if err := s.apply(ctx, p); err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrTooMany) {
			writeError(w, http.StatusConflict, "too many objects: the import would pass a limit")
			return
		}
		s.internalError(w, r, err)
		return
	}
	p.result.Applied = true
	auditTarget(r, "config", 0, "configuration")
	mode := "merge"
	if prune {
		mode = "prune"
	}
	auditDetail(r, "mode: %s; created: %d, updated: %d, deleted: %d", mode, p.result.Created, p.result.Updated, p.result.Deleted)
	for i, c := range p.result.Changes {
		if i == 40 {
			auditDetail(r, "and %d more", len(p.result.Changes)-i)
			break
		}
		auditDetail(r, "%s %s %s", c.Action, strings.ReplaceAll(c.Kind, "_", " "), c.Key)
	}
	writeJSON(w, http.StatusOK, p.result)
}
