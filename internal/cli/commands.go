package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

var commandTable = map[string]command{
	"jobs": {args: "", help: "Lists the jobs, with their state, last and next runs.", flags: jobsFlags, run: runJobs},
	"runs": {args: "JOB", nargs: 1, help: "Lists the latest runs of a job (a job id, or host/label).", flags: runsFlags, run: runRuns},
	"logs": {args: "RUN", nargs: 1, help: "Shows the output of a run; --follow waits for a running one to end.\nThe token needs the runs:output scope.",
		flags: logsFlags, run: runLogs},
	"incidents": {args: "", help: "Lists incidents (the active ones by default).", flags: incidentsFlags, run: runIncidents},
	"ack": {args: "INCIDENT", nargs: 1, help: "Acknowledges an incident, with an optional note. The token needs the incidents:ack scope.",
		flags: ackFlags, run: runAck},
	"config export": {args: "", help: "Writes the server's configuration, as YAML, on stdout (secrets are references).\nThe token needs the config:write scope.",
		flags: noFlags, run: runConfigExport},
	"config diff": {args: "FILE", nargs: 1, help: "Shows what applying FILE would change (- reads stdin). The token needs the config:write scope.",
		flags: diffFlags, run: runConfigDiff},
	"config apply": {args: "FILE", nargs: 1, help: "Applies FILE (- reads stdin), all or nothing, after showing the changes.\nThe token needs the config:write scope.",
		flags: applyFlags, run: runConfigApply},
	"import healthchecks": {args: "", help: "Imports the checks of a Healthchecks.io project as push checks: shows what would be created,\n" +
		"and creates it with --apply. The API key (a read-only one is enough) is read from a variable\n" +
		"or a file, sent for this request only, and never stored. The token needs the checks:import scope.",
		flags: healthchecksFlags, run: runImportHealthchecks},
	"import cronitor": {args: "FILE", nargs: 1, help: "Imports a Cronitor export (the JSON of GET /api/monitors, or cronitor.yaml; - reads stdin)\n" +
		"as push checks: shows what would be created, and creates it with --apply.\nThe token needs the checks:import scope.",
		flags: cronitorFlags, run: runImportCronitor},
}

func noFlags(*flag.FlagSet) any { return nil }

// --- formatting ---------------------------------------------------------------------

func (c *client) table(header string, rows [][]string) error {
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, header)
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, v := range r {
			cells[i] = cell(v)
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	return w.Flush()
}

func (c *client) when(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.In(c.loc).Format("2006-01-02 15:04")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func duration(ms *int64) string {
	if ms == nil {
		return "-"
	}
	d := time.Duration(*ms) * time.Millisecond
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

// --- jobs ---------------------------------------------------------------------------

type runRef struct {
	StartedAt *time.Time `json:"started_at"`
	Status    string     `json:"status"`
}

type job struct {
	ID        int64      `json:"id"`
	Hostname  string     `json:"hostname"`
	Key       string     `json:"key"`
	Label     string     `json:"label"`
	Type      string     `json:"type"`
	Schedule  string     `json:"schedule"`
	Status    string     `json:"status"`
	LastRun   *runRef    `json:"last_run"`
	NextRunAt *time.Time `json:"next_run_at"`
	Tags      []string   `json:"effective_tags"`
}

type jobsOptions struct{ host, tag, status string }

func jobsFlags(fs *flag.FlagSet) any {
	o := &jobsOptions{}
	fs.StringVar(&o.host, "host", "", "only the jobs of this host")
	fs.StringVar(&o.tag, "tag", "", "only the jobs carrying this tag (theirs or their host's)")
	fs.StringVar(&o.status, "status", "", "only the jobs in this state: ok, failing, missed, running or unknown")
	return o
}

func runJobs(ctx context.Context, c *client, flags any, _ []string) error {
	o := flags.(*jobsOptions)
	q := url.Values{}
	if o.tag != "" {
		q.Set("tag", o.tag)
	}
	if o.status != "" {
		q.Set("status", o.status)
	}
	raw, jobs, err := all[job](ctx, c, "/api/jobs", q)
	if err != nil {
		return err
	}
	keptRaw, kept := []json.RawMessage{}, []job{}
	for i, j := range jobs {
		if o.host == "" || strings.EqualFold(j.Hostname, o.host) {
			keptRaw, kept = append(keptRaw, raw[i]), append(kept, j)
		}
	}
	if c.json {
		return c.printJSON(keptRaw)
	}
	if len(kept) == 0 {
		fmt.Fprintln(c.errOut, "No jobs.")
		return nil
	}
	rows := make([][]string, 0, len(kept))
	for _, j := range kept {
		last := "-"
		if j.LastRun != nil {
			last = c.when(j.LastRun.StartedAt) + " " + j.LastRun.Status
		}
		rows = append(rows, []string{strconv.FormatInt(j.ID, 10), j.Hostname, j.Label, j.Type, orDash(j.Schedule), j.Status, last, c.when(j.NextRunAt)})
	}
	return c.table("ID\tHOST\tJOB\tTYPE\tSCHEDULE\tSTATUS\tLAST RUN\tNEXT RUN", rows)
}

// findJob reads a job id, or a host/label reference (host/key:KEY when a
// host has several jobs of that label).
func (c *client) findJob(ctx context.Context, ref string) (int64, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	host, label, ok := strings.Cut(ref, "/")
	if !ok || host == "" || label == "" {
		return 0, usagef("a job is an id or host/label, not %q", ref)
	}
	_, jobs, err := all[job](ctx, c, "/api/jobs", url.Values{})
	if err != nil {
		return 0, err
	}
	var found []job
	key, byKey := strings.CutPrefix(label, "key:")
	for _, j := range jobs {
		if strings.EqualFold(j.Hostname, host) && (byKey && j.Key == key || !byKey && j.Label == label) {
			found = append(found, j)
		}
	}
	switch len(found) {
	case 0:
		return 0, &apiError{status: http.StatusNotFound, msg: fmt.Sprintf("no job %q", ref)}
	case 1:
		return found[0].ID, nil
	}
	ids := make([]string, len(found))
	for i, j := range found {
		ids[i] = strconv.FormatInt(j.ID, 10)
	}
	return 0, usagef("several jobs are %q: use an id (%s)", ref, strings.Join(ids, ", "))
}

// --- runs ---------------------------------------------------------------------------

type jobRun struct {
	ID              int64      `json:"id"`
	JobID           int64      `json:"job_id"`
	Status          string     `json:"status"`
	StartedAt       *time.Time `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationMs      *int64     `json:"duration_ms"`
	ExitCode        *int       `json:"exit_code"`
	Manual          bool       `json:"manual"`
	Output          *string    `json:"output"`
	OutputTruncated bool       `json:"output_truncated"`
}

func runsFlags(fs *flag.FlagSet) any {
	n := fs.Int("limit", 20, "how many runs, newest first (at most 200)")
	return n
}

func runRuns(ctx context.Context, c *client, flags any, args []string) error {
	limit := *flags.(*int)
	if limit < 1 || limit > 200 {
		return usagef("--limit must be between 1 and 200")
	}
	id, err := c.findJob(ctx, args[0])
	if err != nil {
		return err
	}
	var p paged[json.RawMessage]
	if err := c.get(ctx, fmt.Sprintf("/api/jobs/%d/runs?per_page=%d", id, limit), &p); err != nil {
		return err
	}
	if c.json {
		if p.Items == nil {
			p.Items = []json.RawMessage{}
		}
		return c.printJSON(p.Items)
	}
	runs, err := decode[jobRun](p.Items)
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		fmt.Fprintln(c.errOut, "No runs.")
		return nil
	}
	rows := make([][]string, 0, len(runs))
	for _, r := range runs {
		code := "-"
		if r.ExitCode != nil {
			code = strconv.Itoa(*r.ExitCode)
		}
		status := r.Status
		if r.Manual {
			status += " (run now)"
		}
		rows = append(rows, []string{strconv.FormatInt(r.ID, 10), c.when(r.StartedAt), duration(r.DurationMs), status, code})
	}
	return c.table("RUN\tSTARTED\tDURATION\tSTATUS\tEXIT", rows)
}

// --- logs ---------------------------------------------------------------------------

type logsOptions struct {
	follow, raw bool
	wait        time.Duration
}

func logsFlags(fs *flag.FlagSet) any {
	o := &logsOptions{}
	fs.BoolVar(&o.follow, "follow", false, "wait for a running run to end, showing its output")
	fs.BoolVar(&o.follow, "f", false, "short for --follow")
	fs.BoolVar(&o.raw, "raw", false, "print the output's exact bytes, control characters included, even on a terminal")
	fs.DurationVar(&o.wait, "max-wait", time.Hour, "how long --follow waits at most")
	return o
}

func (c *client) getRun(ctx context.Context, id int64) (json.RawMessage, *jobRun, error) {
	var raw json.RawMessage
	if err := c.get(ctx, fmt.Sprintf("/api/runs/%d", id), &raw); err != nil {
		return nil, nil, err
	}
	var r jobRun
	return raw, &r, json.Unmarshal(raw, &r)
}

func runLogs(ctx context.Context, c *client, flags any, args []string) error {
	o := flags.(*logsOptions)
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return usagef("a run is a number, not %q", args[0])
	}
	if o.wait <= 0 || o.wait > 24*time.Hour {
		return usagef("--max-wait must be between 1s and 24h")
	}
	raw, r, err := c.getRun(ctx, id)
	if err != nil {
		return err
	}
	// On a terminal the output's control characters are escaped, unless
	// --raw; through a pipe or into a file it is written as it is.
	write := func(s string) { _, _ = io.WriteString(c.out, s) }
	if c.tty && !o.raw {
		write = func(s string) { _, _ = io.WriteString(c.out, escape(s, true)) }
	}
	shown, streamed := "", false
	show := func(r *jobRun) {
		out := ""
		if r.Output != nil {
			out = *r.Output
		}
		switch {
		case strings.HasPrefix(out, shown):
			write(out[len(shown):])
		case streamed && out == "":
			// Still running: a fully tracked run's output is stored at
			// its end.
			return
		case streamed:
			fmt.Fprintf(c.errOut, "\n(part of the output was missed while following: croncrow logs %d shows all of it)\n", id)
		default:
			write(out)
		}
		shown = out
	}
	if !c.json {
		show(r)
	}
	if o.follow {
		deadline := time.Now().Add(o.wait)
		// A fully tracked run streams its output (0.7.0); older servers,
		// and runs whose output only comes at the end, are polled.
		if !c.json && shown == "" && r.Status == "running" {
			var live string
			if live, streamed, err = c.followLive(ctx, id, deadline, o.wait, write); err != nil {
				return err
			}
			if streamed {
				shown = live
				if raw, r, err = c.getRun(ctx, id); err != nil {
					return err
				}
				show(r)
			}
		}
		for r.EndedAt == nil && r.Status == "running" {
			if time.Now().After(deadline) {
				return codeError{ExitError, fmt.Sprintf("run %d still running after %s", id, o.wait)}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(c.poll):
			}
			if raw, r, err = c.getRun(ctx, id); err != nil {
				return err
			}
			if !c.json {
				show(r)
			}
		}
	}
	if c.json {
		return c.printJSON(raw)
	}
	if shown != "" && !strings.HasSuffix(shown, "\n") {
		fmt.Fprintln(c.out)
	}
	if r.OutputTruncated {
		fmt.Fprintln(c.errOut, "(output truncated by the agent)")
	}
	if o.follow || shown == "" {
		code := ""
		if r.ExitCode != nil {
			code = fmt.Sprintf(", exit code %d", *r.ExitCode)
		}
		fmt.Fprintf(c.errOut, "run %d: %s%s\n", id, r.Status, code)
	}
	return nil
}

// liveReconnects: how many times in a row a broken live stream is opened
// again before following falls back to polling.
const liveReconnects = 5

// followLive writes a running run's output as the server streams it, until
// the run ends. It returns the text written, and false (having written
// nothing) when the server does not stream it: a server older than 0.7.0
// answers with something else than an event stream.
func (c *client) followLive(ctx context.Context, id int64, deadline time.Time, wait time.Duration, write func(string)) (string, bool, error) {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	// The client's own timeout bounds whole requests: not this one.
	hc := *c.http
	hc.Timeout = 0
	var live strings.Builder
	lastID := ""
	for tries := 0; tries < liveReconnects; tries++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/runs/%d/live", c.base, id), nil)
		if err != nil {
			return "", false, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("User-Agent", "croncrow-cli/"+version.Version)
		req.Header.Set("Accept", "text/event-stream")
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		res, err := hc.Do(req)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", false, codeError{ExitError, fmt.Sprintf("run %d still running after %s", id, wait)}
			}
			if ctx.Err() != nil {
				return "", false, ctx.Err()
			}
			continue
		}
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			res.Body.Close()
			return live.String(), live.Len() > 0, nil
		}
		ended, progress := readEvents(res.Body, func(name, data string) {
			var v struct {
				Text  string `json:"text"`
				Bytes int64  `json:"bytes"`
			}
			if json.Unmarshal([]byte(data), &v) != nil {
				return
			}
			switch name {
			case "output":
				write(v.Text)
				live.WriteString(v.Text)
			case "skipped":
				fmt.Fprintf(c.errOut, "\n(%d bytes of output skipped)\n", v.Bytes)
			case "truncated":
				fmt.Fprintln(c.errOut, "\n(live output truncated: the output limit was reached)")
			}
		}, &lastID)
		res.Body.Close()
		if ended {
			return live.String(), true, nil
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", false, codeError{ExitError, fmt.Sprintf("run %d still running after %s", id, wait)}
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		if progress {
			tries = -1
		}
	}
	return live.String(), live.Len() > 0, nil
}

// readEvents reads a Server-Sent Events stream, calling fn for each event
// but the end, and keeping the last event id. It returns whether the end
// event came, and whether any event did.
func readEvents(body io.Reader, fn func(name, data string), lastID *string) (ended, progress bool) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	name, data := "", ""
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if name == "end" {
				return true, true
			}
			if data != "" {
				fn(name, data)
				progress = true
			}
			name, data = "", ""
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			*lastID = value
		case "event":
			name = value
		case "data":
			data += value
		}
	}
	return false, progress
}

// --- incidents ----------------------------------------------------------------------

type actor struct {
	Name string `json:"name"`
}

type incident struct {
	ID             int64      `json:"id"`
	Status         string     `json:"status"`
	Hostname       string     `json:"hostname"`
	JobLabel       string     `json:"job_label"`
	Title          string     `json:"title"`
	OpenedAt       *time.Time `json:"opened_at"`
	AcknowledgedBy *actor     `json:"acknowledged_by"`
}

func incidentsFlags(fs *flag.FlagSet) any {
	return fs.String("status", "active", "active (open or acknowledged), open, acknowledged, resolved or all")
}

func runIncidents(ctx context.Context, c *client, flags any, _ []string) error {
	q := url.Values{"status": {*flags.(*string)}}
	raw, list, err := all[incident](ctx, c, "/api/incidents", q)
	if err != nil {
		return err
	}
	if c.json {
		if raw == nil {
			raw = []json.RawMessage{}
		}
		return c.printJSON(raw)
	}
	if len(list) == 0 {
		fmt.Fprintln(c.errOut, "No incidents.")
		return nil
	}
	rows := make([][]string, 0, len(list))
	for _, i := range list {
		ack := "-"
		if i.AcknowledgedBy != nil {
			ack = i.AcknowledgedBy.Name
		}
		rows = append(rows, []string{strconv.FormatInt(i.ID, 10), i.Status, i.Hostname + "/" + i.JobLabel, c.when(i.OpenedAt), ack, i.Title})
	}
	return c.table("ID\tSTATUS\tJOB\tOPENED\tACKNOWLEDGED BY\tTITLE", rows)
}

func ackFlags(fs *flag.FlagSet) any {
	return fs.String("note", "", "a note added to the incident's timeline")
}

func runAck(ctx context.Context, c *client, flags any, args []string) error {
	note := *flags.(*string)
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return usagef("an incident is a number, not %q", args[0])
	}
	path := fmt.Sprintf("/api/incidents/%d", id)
	body, err := c.do(ctx, http.MethodPost, path+"/ack", nil, "")
	if err != nil {
		var ae *apiError
		if !errors.As(err, &ae) || ae.status != http.StatusConflict {
			return err
		}
		fmt.Fprintf(c.errOut, "croncrow: incident %d: %s\n", id, ae.msg)
		if note == "" {
			return codeError{code: ExitError}
		}
	}
	if note != "" {
		b, _ := json.Marshal(map[string]string{"text": note})
		if body, err = c.do(ctx, http.MethodPost, path+"/notes", strings.NewReader(string(b)), "application/json"); err != nil {
			return err
		}
	}
	if c.json {
		return c.printJSON(json.RawMessage(body))
	}
	var i incident
	if err := json.Unmarshal(body, &i); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Incident %d (%s): %s.\n", i.ID, cell(i.Title), cell(i.Status))
	return nil
}
