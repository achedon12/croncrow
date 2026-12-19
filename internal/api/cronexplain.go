package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
)

// Limits of GET /api/cron/explain (docs/api.md#cron-expression-helper).
const (
	cronExprMaxLen   = 200
	cronZoneMaxLen   = 64
	cronRunsDefault  = 10
	cronRunsMax      = 50
	cronDSTDays      = 366
	cronErrZone      = "zone" // a CRON_TZ= prefix naming an unknown zone
	cronSyntaxCron   = "cron"
	cronSyntaxGoCron = "go-cron"
)

type cronRunDTO struct {
	Time string `json:"time"` // RFC 3339 in the zone
	UTC  string `json:"utc"`
}

type cronErrorDTO struct {
	Code     string `json:"code"`
	Field    string `json:"field"`
	Position int    `json:"position"`
	Length   int    `json:"length"`
	Text     string `json:"text"`
	Min      int    `json:"min"`
	Max      int    `json:"max"`
	Got      int    `json:"got"`
	Message  string `json:"message"`
}

type cronDSTDTO struct {
	At           string       `json:"at"`
	Date         string       `json:"date"`
	Forward      bool         `json:"forward"`
	OffsetBefore string       `json:"offset_before"`
	OffsetAfter  string       `json:"offset_after"`
	From         string       `json:"from"`
	To           string       `json:"to"`
	Skipped      []string     `json:"skipped"`
	SkippedCount int          `json:"skipped_count"`
	Twice        []string     `json:"twice"`
	TwiceCount   int          `json:"twice_count"`
	Once         []cronRunDTO `json:"once"`
	OnceCount    int          `json:"once_count"`
}

type cronExplanationDTO struct {
	Expression   string             `json:"expression"`
	Valid        bool               `json:"valid"`
	Syntax       string             `json:"syntax"`
	Kind         string             `json:"kind"`
	Macro        string             `json:"macro"`
	Expanded     string             `json:"expanded"`
	EverySeconds int64              `json:"every_seconds"`
	ZonePrefix   string             `json:"zone_prefix"`
	Timezone     string             `json:"timezone"`
	From         string             `json:"from"`
	Fields       []cronexpr.Field   `json:"fields"`
	NextRuns     []cronRunDTO       `json:"next_runs"`
	Warnings     []cronexpr.Warning `json:"schedule_warnings"`
	DST          []cronDSTDTO       `json:"dst"`
	Error        *cronErrorDTO      `json:"error"`
}

// explainCron explains a cron expression for the cron helper: its fields,
// its next runs in a time zone, the lint warnings and what the coming
// daylight-saving changes do to it, all computed by the parser the
// monitor uses. A parse error is an answer (valid false), not a failure.
func (s *Server) explainCron(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("expr"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "expr is required")
		return
	}
	if len(raw) > cronExprMaxLen {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("expr is longer than %d characters", cronExprMaxLen))
		return
	}
	loc := time.UTC
	if tz := strings.TrimSpace(q.Get("tz")); tz != "" {
		l, err := loadZone(tz)
		if err != nil {
			writeError(w, http.StatusBadRequest, "unknown time zone")
			return
		}
		loc = l
	}
	count := cronRunsDefault
	if c := q.Get("count"); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 1 || n > cronRunsMax {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("count must be between 1 and %d", cronRunsMax))
			return
		}
		count = n
	}
	writeJSON(w, http.StatusOK, explainExpression(raw, loc, count, time.Now()))
}

// loadZone loads an IANA time zone by name; "Local" and "" are not names.
func loadZone(name string) (*time.Location, error) {
	if len(name) > cronZoneMaxLen || name == "Local" {
		return nil, errors.New("unknown time zone")
	}
	return time.LoadLocation(name)
}

func explainExpression(raw string, loc *time.Location, count int, now time.Time) cronExplanationDTO {
	out := cronExplanationDTO{
		Expression: strings.Join(strings.Fields(raw), " "),
		Timezone:   loc.String(),
		From:       now.UTC().Format(time.RFC3339),
		Fields:     []cronexpr.Field{},
		NextRuns:   []cronRunDTO{},
		Warnings:   []cronexpr.Warning{},
		DST:        []cronDSTDTO{},
	}
	// Classic cron first: what crontabs accept. The go-cron syntax of
	// Kubernetes, Ofelia, Windows and launchd jobs adds to it, so its
	// error is the more precise one ("60 * * * * *": the seconds field,
	// not the number of fields).
	syntax := cronSyntaxCron
	sched, err := cronexpr.Parse(raw)
	if err != nil {
		sched, err = cronexpr.ParseExtended(raw)
		syntax = cronSyntaxGoCron
	}
	var pe *cronexpr.ParseError
	if errors.As(err, &pe) {
		out.Error = &cronErrorDTO{Code: pe.Code, Field: pe.Field, Position: pe.Position, Length: pe.Length, Text: pe.Text,
			Min: pe.Min, Max: pe.Max, Got: pe.Got, Message: pe.Error()}
		return out
	}
	if zone := sched.Zone(); zone != "" {
		l, err := loadZone(zone)
		if err != nil {
			out.Error = &cronErrorDTO{Code: cronErrZone, Position: strings.IndexByte(raw, '=') + 1, Length: len(zone),
				Text: zone, Message: "unknown time zone " + strconv.Quote(zone)}
			return out
		}
		out.ZonePrefix, loc = zone, l
		out.Timezone = loc.String()
	}
	out.Valid, out.Syntax, out.Macro = true, syntax, sched.Macro()
	if f := sched.Fields(); f != nil {
		out.Fields = f
	}
	texts := make([]string, len(out.Fields))
	for i, f := range out.Fields {
		texts[i] = f.Text
	}
	out.Expanded = strings.Join(texts, " ")
	switch {
	case sched.IsReboot():
		out.Kind = "reboot"
	case sched.Every() > 0:
		out.Kind, out.EverySeconds = "every", int64(sched.Every()/time.Second)
	case out.Macro != "":
		out.Kind = "macro"
	default:
		out.Kind = "fields"
	}
	for _, t := range sched.NextN(now.In(loc), count) {
		out.NextRuns = append(out.NextRuns, cronRun(t))
	}
	// The lint rules read classic cron: a go-cron expression is linted
	// when it is one in disguise (five fields, "?" for "*").
	lintable := ""
	switch {
	case sched.IsReboot():
		lintable = "@reboot"
	case len(texts) == 5:
		lintable = strings.ReplaceAll(out.Expanded, "?", "*")
	}
	if lintable != "" {
		out.Warnings = append(out.Warnings, cronexpr.Lint(lintable, cronexpr.LintOptions{Location: loc, Now: now})...)
	}
	for _, c := range sched.DSTChanges(loc, now, cronDSTDays) {
		out.DST = append(out.DST, dstDTO(c, loc))
	}
	return out
}

func cronRun(t time.Time) cronRunDTO {
	return cronRunDTO{Time: t.Format(time.RFC3339), UTC: t.UTC().Format(time.RFC3339)}
}

// dstDTO writes a daylight-saving change: its instant, the wall-clock
// stretch it skips or repeats, and the runs it touches.
func dstDTO(c cronexpr.DSTChange, loc *time.Location) cronDSTDTO {
	// The stretch, in wall-clock time read without a zone.
	from := c.At.Add(time.Duration(min(c.OffsetBefore, c.OffsetAfter)) * time.Second).UTC()
	to := c.At.Add(time.Duration(max(c.OffsetBefore, c.OffsetAfter)) * time.Second).UTC()
	d := cronDSTDTO{
		At:           c.At.UTC().Format(time.RFC3339),
		Date:         from.Format(time.DateOnly),
		Forward:      c.Forward(),
		OffsetBefore: offsetText(c.OffsetBefore),
		OffsetAfter:  offsetText(c.OffsetAfter),
		From:         from.Format("15:04"),
		To:           to.Format("15:04"),
		Skipped:      append([]string{}, c.Skipped...),
		SkippedCount: c.SkippedCount,
		Twice:        append([]string{}, c.Twice...),
		TwiceCount:   c.TwiceCount,
		Once:         []cronRunDTO{},
		OnceCount:    c.OnceCount,
	}
	for _, t := range c.Once {
		d.Once = append(d.Once, cronRun(t.In(loc)))
	}
	return d
}

// offsetText writes a UTC offset in seconds as "+01:00".
func offsetText(seconds int) string {
	sign := '+'
	if seconds < 0 {
		sign, seconds = '-', -seconds
	}
	return fmt.Sprintf("%c%02d:%02d", sign, seconds/3600, seconds%3600/60)
}
