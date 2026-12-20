package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"text/template"
	"text/template/parse"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Config keys of the generic webhook's custom body.
const (
	KeyTemplate    = "template"     // Go text/template of the body
	KeyContentType = "content_type" // of the rendered body, application/json by default
	KeyHeaders     = "headers"      // extra headers, one "Name: value" per line
)

// Limits of custom webhook bodies.
const (
	MaxTemplateSize = 16 * 1024 // template source, in bytes
	MaxRenderedSize = 64 * 1024 // rendered body, in bytes
	MaxHeaders      = 20
	MaxHeadersSize  = 8 * 1024 // the whole headers field
	maxHeaderValue  = 1024
	maxContentType  = 200
	// renderTimeout bounds one rendering, on top of the parse-time bounds
	// of a template's work (see ParseTemplate).
	renderTimeout = time.Second
	// MaxListItems caps each of the digest's lists as templates see them.
	MaxListItems = 10
)

// ConfigLimit returns the longest value accepted for a channel config key.
func ConfigLimit(key string) int {
	switch key {
	case KeyTemplate:
		return MaxTemplateSize
	case KeyHeaders:
		return MaxHeadersSize
	case KeyAppriseURLs:
		return MaxAppriseURLsSize
	}
	return 2048
}

// DefaultContentType is the content type of a templated body when the
// channel sets none.
const DefaultContentType = "application/json"

// listFields are the only fields a template may range over: the digest's
// lists, and the changes of a schedule_changed message. Anything else (a number, since Go ranges over integers) is
// refused, so a template cannot loop for long.
var listFields = map[string]bool{"top_failing": true, "slowest": true, "offline_hosts": true, "changes": true}

// Bounds of a template's shape, checked when it is parsed: with them, the
// data's fixed size and lists of MaxListItems, a rendering does at most
// maxCommands times MaxListItems small steps.
const (
	maxCommands  = 200 // commands (field reads and function calls) in all
	maxNesting   = 4   // parenthesized pipelines within one another
	maxRangeHint = "range only works over .digest.top_failing, .digest.slowest, .digest.offline_hosts and .changes"
)

// builtins are the text/template functions templates may use. None of
// them builds a value larger than its arguments.
var builtins = map[string]bool{
	"eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true,
	"and": true, "or": true, "not": true, "len": true, "index": true,
}

// ownFuncs are Croncrow's functions; each charges what it builds to the
// rendering's budget.
var ownFuncs = map[string]bool{"json": true, "upper": true, "lower": true, "default": true}

// refused replaces the built-ins that are not offered, should a template
// reach them despite the parse-time checks.
var refused = []string{"print", "printf", "println", "call", "html", "js", "urlquery", "slice"}

// renderState is shared by the functions and the writer of one rendering:
// the bytes built so far, and whether the rendering was given up.
type renderState struct {
	built     atomic.Int64
	abandoned atomic.Bool
}

var (
	errTooLarge = fmt.Errorf("the rendered body is larger than %d KB", MaxRenderedSize/1024)
	errTooLong  = fmt.Errorf("the template took too long to render (%s at most)", renderTimeout)
)

// charge counts n bytes built by a function, and fails once the
// rendering was given up or built more than MaxRenderedSize.
func (st *renderState) charge(n int) error {
	if st.abandoned.Load() {
		return errTooLong
	}
	if st.built.Add(int64(n)) > MaxRenderedSize {
		return errTooLarge
	}
	return nil
}

func (st *renderState) funcs() template.FuncMap {
	m := template.FuncMap{
		"json": func(v any) (string, error) {
			if err := st.charge(0); err != nil {
				return "", err
			}
			s, err := jsonString(v)
			if err != nil {
				return "", err
			}
			return s, st.charge(len(s))
		},
		"upper": func(s string) (string, error) {
			out := strings.ToUpper(s)
			return out, st.charge(len(out))
		},
		"lower": func(s string) (string, error) {
			out := strings.ToLower(s)
			return out, st.charge(len(out))
		},
		"default": func(def, v any) (any, error) { return defaultValue(def, v), st.charge(0) },
	}
	for _, name := range refused {
		m[name] = func(...any) (string, error) { return "", fmt.Errorf("%s is not available in templates", name) }
	}
	return m
}

// jsonString encodes v as JSON, HTML characters left as they are.
func jsonString(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// defaultValue returns v, or def when v is empty (null, "" or 0).
func defaultValue(def, v any) any {
	switch x := v.(type) {
	case nil:
		return def
	case string:
		if x == "" {
			return def
		}
	case int64:
		if x == 0 {
			return def
		}
	}
	return v
}

// ParseTemplate parses a body template and checks that it only uses what
// templates may: fields, the functions of builtins and ownFuncs, if and
// else, and one level of range over the digest's lists; no variables, no
// with, no define, block or template; at most maxCommands commands and
// maxNesting levels of parentheses.
func ParseTemplate(src string) (*template.Template, error) {
	return parseTemplate(src, &renderState{})
}

func parseTemplate(src string, st *renderState) (*template.Template, error) {
	if len(src) > MaxTemplateSize {
		return nil, fmt.Errorf("template is too long (%d KB at most)", MaxTemplateSize/1024)
	}
	t, err := template.New("body").Option("missingkey=error").Funcs(st.funcs()).Parse(src)
	if err != nil {
		return nil, err
	}
	if len(t.Templates()) > 1 {
		return nil, errors.New("template: define and block are not available")
	}
	if t.Tree != nil {
		c := &checker{}
		if err := c.node(t.Root, false); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// checker walks a parsed template and applies the rules of ParseTemplate.
type checker struct {
	commands int
}

func (c *checker) node(n parse.Node, inRange bool) error {
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, x := range n.Nodes {
			if err := c.node(x, inRange); err != nil {
				return err
			}
		}
	case *parse.TextNode, *parse.CommentNode, *parse.BreakNode, *parse.ContinueNode:
	case *parse.ActionNode:
		return c.pipe(n.Pipe, 0)
	case *parse.IfNode:
		if err := c.pipe(n.Pipe, 0); err != nil {
			return err
		}
		if err := c.node(n.List, inRange); err != nil {
			return err
		}
		return c.node(n.ElseList, inRange)
	case *parse.RangeNode:
		if inRange {
			return errors.New("template: a range cannot contain another range")
		}
		if n.Pipe == nil || len(n.Pipe.Decl) > 0 || !rangesOverList(n.Pipe) {
			return errors.New("template: " + maxRangeHint + ", without variables")
		}
		if err := c.pipe(n.Pipe, 0); err != nil {
			return err
		}
		if err := c.node(n.List, true); err != nil {
			return err
		}
		return c.node(n.ElseList, true)
	case *parse.WithNode:
		return errors.New("template: with is not available: use if, and the full field name")
	case *parse.TemplateNode:
		return errors.New("template: {{template}} is not available")
	default:
		return fmt.Errorf("template: %s is not available", n)
	}
	return nil
}

// pipe checks a pipeline at a depth of parentheses.
func (c *checker) pipe(p *parse.PipeNode, depth int) error {
	if p == nil {
		return nil
	}
	if depth > maxNesting {
		return fmt.Errorf("template: %d levels of parentheses at most", maxNesting)
	}
	if len(p.Decl) > 0 || p.IsAssign {
		return errors.New("template: variables ($x := …) are not available")
	}
	for _, cmd := range p.Cmds {
		c.commands++
		if c.commands > maxCommands {
			return fmt.Errorf("template: %d actions and function calls at most", maxCommands)
		}
		for _, arg := range cmd.Args {
			switch a := arg.(type) {
			case *parse.IdentifierNode:
				if !builtins[a.Ident] && !ownFuncs[a.Ident] {
					return fmt.Errorf("template: function %q is not available", a.Ident)
				}
			case *parse.PipeNode:
				if err := c.pipe(a, depth+1); err != nil {
					return err
				}
			case *parse.ChainNode:
				return errors.New("template: (…).field is not available")
			}
		}
	}
	return nil
}

// rangesOverList reports whether a range pipeline is a plain field that
// names one of the digest's lists, like .digest.slowest.
func rangesOverList(p *parse.PipeNode) bool {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
		return false
	}
	f, ok := p.Cmds[0].Args[0].(*parse.FieldNode)
	return ok && len(f.Ident) > 0 && listFields[f.Ident[len(f.Ident)-1]]
}

// limitedWriter fails once the body grows past max, or once the
// rendering was given up.
type limitedWriter struct {
	buf bytes.Buffer
	max int
	st  *renderState
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.st.abandoned.Load() {
		return 0, errTooLong
	}
	if w.buf.Len()+len(p) > w.max {
		return 0, errTooLarge
	}
	return w.buf.Write(p)
}

// IsJSON reports whether a content type is JSON (application/json or a
// +json type).
func IsJSON(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mt == "application/json" || strings.HasSuffix(mt, "+json"))
}

// RenderTemplate renders a body template for m. When the content type is
// JSON, the result must be valid JSON.
func RenderTemplate(src, contentType string, m Message) ([]byte, error) {
	st := &renderState{}
	t, err := parseTemplate(src, st)
	if err != nil {
		return nil, err
	}
	out, err := execute(t, st, TemplateData(m), renderTimeout)
	if err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = DefaultContentType
	}
	if IsJSON(contentType) {
		var v any
		if err := json.Unmarshal(out, &v); err != nil {
			var se *json.SyntaxError
			if errors.As(err, &se) {
				return nil, fmt.Errorf("the rendered body is not valid JSON: %v (at byte %d)", se, se.Offset)
			}
			return nil, fmt.Errorf("the rendered body is not valid JSON: %v", err)
		}
	}
	return out, nil
}

// execute renders t, whose functions share st, in a goroutine, and gives
// up at the deadline whether or not the template writes anything. Once
// given up, the next function call or write fails, and the parse-time
// bounds keep what lies between two of them small.
func execute(t *template.Template, st *renderState, data any, timeout time.Duration) ([]byte, error) {
	w := &limitedWriter{max: MaxRenderedSize, st: st}
	done := make(chan error, 1)
	go func() { done <- t.Execute(w, data) }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			var ee template.ExecError
			if errors.As(err, &ee) && errors.Is(ee.Err, errTooLarge) {
				return nil, errTooLarge
			}
			if errors.Is(err, errTooLarge) {
				return nil, errTooLarge
			}
			return nil, err
		}
		return w.buf.Bytes(), nil
	case <-timer.C:
		st.abandoned.Store(true)
		return nil, errTooLong
	}
}

func rfc3339(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// TemplateData is what a body template sees: a flat map of plain values
// (strings, numbers, null), the digest as a map of the same, and nothing
// else. Every key is always present, so that a misspelt field fails.
func TemplateData(m Message) map[string]any {
	d := map[string]any{
		"event": m.Type, "title": m.Title, "message": m.Text, "host": m.Hostname, "url": m.URL,
		"server_url": m.ServerURL, "time": rfc3339(&m.Time),
		"job_id": nil, "job_label": m.Job, "job_type": m.JobType, "schedule": m.Schedule,
		"status": m.Status, "exit_code": nil, "started_at": rfc3339(m.StartedAt), "ended_at": rfc3339(m.EndedAt),
		"duration_ms": nil, "duration": "", "digest": nil,
		"incident_id": nil, "incident_url": m.IncidentURL, "ack_url": m.AckURL, "escalated": m.Escalated,
		"snooze_urls": nil, "snooze_1h_url": m.SnoozeURLs["1h"], "snooze_4h_url": m.SnoozeURLs["4h"], "snooze_24h_url": m.SnoozeURLs["24h"],
		"runbook_url": m.RunbookURL, "changes": nil, "slo": nil, "disk_forecast": nil,
	}
	if m.SLO != nil {
		d["slo"] = sloData(m.SLO)
	}
	if m.DiskForecast != nil {
		d["disk_forecast"] = diskForecastData(m.DiskForecast)
	}
	if m.Changes != nil {
		d["changes"] = changesData(m.Changes)
	}
	if m.IncidentID != 0 {
		d["incident_id"] = m.IncidentID
	}
	if len(m.SnoozeURLs) > 0 {
		urls := make(map[string]any, len(m.SnoozeURLs))
		for k, v := range m.SnoozeURLs {
			urls[k] = v
		}
		d["snooze_urls"] = urls
	}
	if m.JobID != 0 {
		d["job_id"] = m.JobID
	}
	if m.ExitCode != nil {
		d["exit_code"] = int64(*m.ExitCode)
	}
	if m.DurationMs != nil {
		d["duration_ms"] = *m.DurationMs
		d["duration"] = formatDuration(*m.DurationMs)
	}
	if m.Digest != nil {
		d["digest"] = digestData(m.Digest)
	}
	return d
}

func formatDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

// capped returns at most MaxListItems items of a list.
func capped[T any](list []T) []T {
	if len(list) > MaxListItems {
		return list[:MaxListItems]
	}
	return list
}

// changesData is a schedule_changed message's changes, as plain values:
// job_id, job_label, url, kind, fields (the changed fields' names, comma
// separated), summary (what changed, in words; never a command's
// values), old_schedule and new_schedule (empty when the schedule did not
// change).
func changesData(changes []ScheduleChange) []any {
	out := make([]any, 0, len(changes))
	for _, c := range capped(changes) {
		names := make([]string, 0, len(c.Fields))
		for k := range c.Fields {
			names = append(names, k)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, k := range names {
			f := c.Fields[k]
			if k == "command" {
				parts = append(parts, "command changed")
				continue
			}
			parts = append(parts, fmt.Sprintf("%s %q → %q", k, f.Old, f.New))
		}
		summary := strings.Join(parts, ", ")
		if summary == "" {
			summary = c.Kind
		}
		sched := c.Fields["schedule"]
		out = append(out, map[string]any{"job_id": c.JobID, "job_label": c.Job, "url": c.URL, "kind": c.Kind,
			"fields": strings.Join(names, ", "), "summary": summary, "old_schedule": sched.Old, "new_schedule": sched.New})
	}
	return out
}

// sloData is an "slo" message's objective, as plain values (sli is null
// without runs).
func sloData(o *SLOInfo) map[string]any {
	var sli any
	if o.SLI != nil {
		sli = *o.SLI
	}
	return map[string]any{
		"id": o.ID, "name": o.Name, "target": o.Target, "tag": o.Tag, "team_id": o.TeamID, "window_days": int64(o.WindowDays),
		"reason": o.Reason, "threshold": o.Threshold, "objective": o.Objective, "objective_percent": o.ObjectivePercent,
		"sli": sli, "remaining_percent": o.RemainingPercent, "burn_rate_1h": o.BurnRate1h, "burn_rate_24h": o.BurnRate24h,
		"resolved": o.Resolved,
	}
}

// diskForecastData is a disk forecast's alert, as plain values
// (days_left, full_at and growth_bytes_per_day are null when unknown).
func diskForecastData(f *DiskForecastInfo) map[string]any {
	var days, growth any
	if f.DaysLeft != nil {
		days = *f.DaysLeft
	}
	if f.GrowthBytesPerDay != nil {
		growth = *f.GrowthBytesPerDay
	}
	return map[string]any{
		"mount": f.Mount, "used_percent": f.UsedPercent, "days_left": days, "full_at": rfc3339(f.FullAt),
		"growth_bytes_per_day": growth, "threshold_days": int64(f.ThresholdDays), "resolved": f.Resolved,
	}
}

func digestData(g *store.Digest) map[string]any {
	failing := make([]any, 0, len(g.TopFailing))
	for _, j := range capped(g.TopFailing) {
		failing = append(failing, map[string]any{"job_id": j.JobID, "job_label": j.Label, "host": j.Hostname, "failures": int64(j.Failures)})
	}
	slowest := make([]any, 0, len(g.Slowest))
	for _, j := range capped(g.Slowest) {
		slowest = append(slowest, map[string]any{"job_id": j.JobID, "job_label": j.Label, "host": j.Hostname,
			"longest_ms": j.LongestMs, "longest": formatDuration(j.LongestMs), "median_ms": j.MedianMs, "median": formatDuration(j.MedianMs)})
	}
	offline := make([]any, 0, len(g.OfflineHosts))
	for _, h := range capped(g.OfflineHosts) {
		offline = append(offline, map[string]any{"host_id": h.HostID, "host": h.Hostname, "times": int64(h.Times)})
	}
	return map[string]any{
		"from": rfc3339(&g.From), "to": rfc3339(&g.To),
		"runs": int64(g.Runs), "failures": int64(g.Failures), "missed": int64(g.Missed), "silenced": int64(g.Silenced),
		"top_failing": failing, "slowest": slowest, "offline_hosts": offline,
	}
}

// Header is one extra header of a webhook.
type Header struct {
	Name  string
	Value string
}

var headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$")

// forbiddenHeaders are set by Croncrow or by the HTTP client, or only make
// sense between hops.
var forbiddenHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Content-Type": true, "Transfer-Encoding": true, "Connection": true,
	"Keep-Alive": true, "Te": true, "Trailer": true, "Upgrade": true, "Expect": true, "X-Croncrow-Signature": true,
}

// headerLines splits the headers field into its non-empty lines, cut at
// the first colon.
func headerLines(s string) ([]Header, error) {
	var out []Header
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, errors.New(`headers: write one "Name: value" per line`)
		}
		out = append(out, Header{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
	}
	return out, nil
}

// ParseHeaders parses and checks the headers field. Error messages name
// the header but never show its value (it is often a secret).
func ParseHeaders(s string) ([]Header, error) {
	if len(s) > MaxHeadersSize {
		return nil, fmt.Errorf("headers: %d KB at most", MaxHeadersSize/1024)
	}
	list, err := headerLines(s)
	if err != nil {
		return nil, err
	}
	if len(list) > MaxHeaders {
		return nil, fmt.Errorf("headers: %d at most", MaxHeaders)
	}
	seen := map[string]bool{}
	for i, h := range list {
		if !headerName.MatchString(h.Name) {
			return nil, fmt.Errorf("headers: %q is not a valid header name", h.Name)
		}
		canon := http.CanonicalHeaderKey(h.Name)
		if forbiddenHeaders[canon] || strings.HasPrefix(canon, "Proxy-") {
			return nil, fmt.Errorf("headers: %s cannot be set", canon)
		}
		if seen[canon] {
			return nil, fmt.Errorf("headers: %s is given twice", canon)
		}
		seen[canon] = true
		if h.Value == "" || len(h.Value) > maxHeaderValue {
			return nil, fmt.Errorf("headers: the value of %s must be 1 to %d characters", canon, maxHeaderValue)
		}
		for _, r := range h.Value {
			if r < 0x20 && r != '\t' || r == 0x7f {
				return nil, fmt.Errorf("headers: the value of %s contains a control character", canon)
			}
		}
		list[i].Name = canon
	}
	return list, nil
}

func joinHeaders(list []Header) string {
	lines := make([]string, len(list))
	for i, h := range list {
		lines[i] = h.Name + ": " + h.Value
	}
	return strings.Join(lines, "\n")
}

// MaskHeaders returns the headers field with every value replaced by mask.
// A field that does not parse is masked whole.
func MaskHeaders(s, mask string) string {
	if s == "" {
		return ""
	}
	list, err := headerLines(s)
	if err != nil {
		return mask
	}
	for i := range list {
		list[i].Value = mask
	}
	return joinHeaders(list)
}

// RestoreHeaders puts back the stored value of each header sent as mask
// (as MaskHeaders returned it), matched by name in old. It reports whether
// any value was kept, and refuses a masked header that has no stored value.
func RestoreHeaders(s, old, mask string) (string, bool, error) {
	if !strings.Contains(s, mask) {
		return s, false, nil
	}
	list, err := headerLines(s)
	if err != nil {
		return "", false, err
	}
	stored := map[string]string{}
	if prev, err := headerLines(old); err == nil {
		for _, h := range prev {
			stored[http.CanonicalHeaderKey(h.Name)] = h.Value
		}
	}
	kept := false
	for i, h := range list {
		if !strings.Contains(h.Value, mask) {
			continue
		}
		v, ok := stored[http.CanonicalHeaderKey(h.Name)]
		if h.Value != mask || !ok {
			return "", false, fmt.Errorf("headers: enter the value of %s", h.Name)
		}
		list[i].Value, kept = v, true
	}
	return joinHeaders(list), kept, nil
}

// validateWebhookBody checks the custom body settings of a generic
// webhook, rendering the template with sample data for every event the
// channel receives (and the test message).
func validateWebhookBody(c *store.Channel) error {
	ct := c.Config[KeyContentType]
	if ct != "" {
		if _, _, err := mime.ParseMediaType(ct); err != nil || len(ct) > maxContentType {
			return errors.New("content_type must be a media type, like application/json")
		}
	}
	if _, err := ParseHeaders(c.Config[KeyHeaders]); err != nil {
		return err
	}
	src := c.Config[KeyTemplate]
	if src == "" {
		if ct != "" && !IsJSON(ct) {
			return errors.New("content_type needs a body template: the default body is JSON")
		}
		return nil
	}
	for _, ev := range append([]string{"test"}, c.Events...) {
		if _, err := RenderTemplate(src, ct, SampleMessage(ev)); err != nil {
			return fmt.Errorf("%w (with a sample %s message)", err, ev)
		}
	}
	return nil
}

// SampleMessage returns a realistic message of the given kind, to check
// and preview templates.
func SampleMessage(kind string) Message {
	now := time.Now().UTC().Truncate(time.Second)
	started := now.Add(-95 * time.Second)
	code, dur := 1, int64(95_000)
	m := Message{
		Type: kind, Hostname: "db-1", Job: "backup", JobID: 12, JobType: "cron", Schedule: "30 3 * * *",
		URL: "https://croncrow.example.com/jobs/12", ServerURL: "https://croncrow.example.com", Time: now,
	}
	run := func(status string) {
		m.Status, m.StartedAt = status, &started
		if status != store.StatusMissed {
			m.EndedAt, m.DurationMs = &now, &dur
		}
	}
	switch kind {
	case store.AlertFailure:
		run(store.StatusFailed)
		m.ExitCode = &code
		m.Title = `backup failed on db-1`
		m.Text = "backup failed with exit code 1 at " + started.Format(time.RFC3339) + ".\nHost: db-1\nSchedule: 30 3 * * *"
		m.IncidentID, m.IncidentURL = 7, "https://croncrow.example.com/incidents/7"
		m.AckURL = "https://croncrow.example.com/ack/sample-link-0123456789abcdefghijk"
		m.SnoozeURLs = map[string]string{"1h": "https://croncrow.example.com/ack/sample-snooze-1h-0123456789abcdef",
			"4h": "https://croncrow.example.com/ack/sample-snooze-4h-0123456789abcdef", "24h": "https://croncrow.example.com/ack/sample-snooze-24h-0123456789abcde"}
		m.RunbookURL = "https://croncrow.example.com/jobs/12#runbook"
	case store.AlertMissed:
		run(store.StatusMissed)
		m.Title = "backup missed a run on db-1"
		m.Text = "backup was expected at " + started.Format("2006-01-02 15:04 MST") + " and did not start.\nHost: db-1"
	case store.AlertRecovered:
		run(store.StatusSuccess)
		zero := 0
		m.ExitCode = &zero
		m.Title = "backup recovered on db-1"
		m.Text = "backup ran again at " + started.Format(time.RFC3339) + ".\nHost: db-1"
	case store.AlertDuration:
		run(store.StatusSuccess)
		zero := 0
		m.ExitCode = &zero
		m.Title = "backup was unusually slow on db-1"
		m.Text = "backup started at " + started.Format(time.RFC3339) + " and took 1m35s, 3.2 times its usual 30s."
	case store.AlertChain:
		m.Job, m.JobID = "upload", 13
		m.URL = "https://croncrow.example.com/jobs/13"
		m.Title = "upload didn't run after backup on db-1"
		m.Text = "backup on db-1 succeeded at " + started.Format(time.RFC3339) + ", and upload on db-1 didn't start within 1h after it."
	case store.AlertScheduleChanged:
		m.Schedule = "0 4 * * *"
		m.Title = "Schedule of backup changed on db-1"
		m.Text = `backup: schedule "30 3 * * *" → "0 4 * * *"`
		m.Changes = []ScheduleChange{{JobID: 12, Job: "backup", URL: "https://croncrow.example.com/jobs/12", Kind: "changed",
			Fields: map[string]FieldChange{"schedule": {Old: "30 3 * * *", New: "0 4 * * *"}}}}
	case store.AlertDurationAnomaly:
		run(store.StatusSuccess)
		zero := 0
		m.ExitCode = &zero
		m.Title = "backup took much longer than usual on db-1"
		m.Text = "backup started at " + started.Format(time.RFC3339) + " and took 9m12s, 4.1 times its usual 2m15s (the median of its last 50 runs)."
	case store.AlertFreeze:
		run(store.StatusRunning)
		m.Title = "backup ran during a freeze period on db-1"
		m.Text = "backup started at " + started.Format(time.RFC3339) + `, during the freeze period "Year-end freeze" (calendar "France").`
	case store.AlertDiskSpace:
		m.Job, m.JobID, m.JobType, m.Schedule = "", 0, "", ""
		m.URL = "https://croncrow.example.com/hosts/3"
		m.Title = "Disk space low on db-1: /var at 93%"
		m.Text = "/var is 93% full: 6.8 GiB available of 98.3 GiB.\nThe host's disk alert threshold is 90%."
	case store.AlertSLO:
		m.Job, m.JobID, m.JobType, m.Schedule = "", 0, "", ""
		m.Hostname = ""
		m.URL = "https://croncrow.example.com/slos/4"
		m.Title = `Objective "Nightly backups" has 18% of its error budget left`
		m.Text = "Success rate: 99.18% over 30 days (objective 99%), 18% of the error budget left; burn rate 0× over the last hour, 4.1× over 24 hours."
		sli := 99.18
		m.SLO = &SLOInfo{ID: 4, Name: "Nightly backups", Target: store.SLOTargetTag, Tag: "backup", TeamID: 1, WindowDays: 30,
			Reason: "budget", Threshold: 25, Objective: "success", ObjectivePercent: 99, SLI: &sli, RemainingPercent: 18, BurnRate24h: 4.1}
	case store.AlertOffline:
		m.Job, m.JobID, m.JobType, m.Schedule = "", 0, "", ""
		m.URL = "https://croncrow.example.com/hosts/3"
		m.Title = "db-1 is offline"
		m.Text = "No heartbeat from db-1 since " + started.Format(time.RFC3339) + "."
	case EventDigest:
		return SampleDigest(now)
	default:
		m = Message{Type: kind, Title: "Croncrow test notification", Text: "If you can read this, the channel works.",
			URL: "https://croncrow.example.com/alerts", ServerURL: "https://croncrow.example.com", Time: now}
	}
	return m
}
