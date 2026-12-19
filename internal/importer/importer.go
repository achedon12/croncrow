// Package importer reads the checks of other monitoring services
// (Healthchecks.io through its Management API, Cronitor from an export)
// and maps each to a push check, or says why it cannot be one. It only
// reads and maps: the server validates, previews and creates.
package importer

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of what an import reads.
const (
	// MaxChecks is the most checks one import takes.
	MaxChecks = 500
	// MaxGraceMinutes is the longest grace period of a push check.
	MaxGraceMinutes = 7 * 24 * 60
	minPeriod       = 60              // seconds
	maxPeriod       = 366 * 24 * 3600 // seconds
	// maxField bounds the strings kept from a source (names, keys,
	// schedules), before the server cleans them.
	maxField = 1024
)

// Codes of the reasons and notes of a preview: the interface translates
// them, Message says the same in English.
const (
	// Reasons to skip a check.
	CodeUnsupportedType     = "unsupported_type"
	CodeNoSchedule          = "no_schedule"
	CodeUnsupportedSchedule = "unsupported_schedule"
	CodePeriodTooShort      = "period_too_short"
	CodePeriodTooLong       = "period_too_long"
	CodeUnknownTimezone     = "unknown_timezone"
	// Notes on a check that is imported with changes.
	CodeTagsDropped = "tags_dropped"
	CodeGraceCapped = "grace_capped"
	CodePaused      = "paused"
)

// Note is a reason to skip a check, or a change made to import it.
type Note struct {
	Code string `json:"code"`
	// Detail is the value the message is about (a type, a schedule,
	// tags), "" when there is none.
	Detail  string `json:"detail,omitempty"`
	Message string `json:"message"`
}

func note(code, detail, format string, args ...any) Note {
	return Note{Code: code, Detail: detail, Message: fmt.Sprintf(format, args...)}
}

// Candidate is one check of the source, mapped.
type Candidate struct {
	// SourceID identifies the check at the source (a UUID, a key, a
	// slug); SourceName is its name there.
	SourceID   string
	SourceName string
	// Name of the push check, not yet cleaned or shortened.
	Name string
	// PeriodSeconds, or Schedule in Timezone ("" for UTC).
	PeriodSeconds int
	Schedule      string
	Timezone      string
	// GraceMinutes: 0 keeps the server's default grace period.
	GraceMinutes int
	Tags         []string
	// Skip says why the check cannot be imported (nil: it can).
	Skip  *Note
	Notes []Note
}

func (c *Candidate) skip(n Note) { c.Skip = &n }

// clip cuts what a source sent to a size the server cleans.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxField {
		s = s[:maxField]
	}
	return s
}

// setTags keeps the tags that are valid Croncrow tags, at most
// store.MaxTags, and notes the others.
func (c *Candidate) setTags(in []string) {
	var keep, dropped []string
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		if !store.ValidTag(t) || len(keep) == store.MaxTags {
			if len(t) > store.MaxTagLen {
				t = t[:store.MaxTagLen] + "…"
			}
			dropped = append(dropped, t)
			continue
		}
		keep = append(keep, t)
	}
	tags, err := store.NormalizeTags(keep)
	if err != nil {
		// Each tag was checked: this cannot happen.
		tags = []string{}
	}
	c.Tags = tags
	if len(dropped) > 0 {
		list := strings.Join(dropped, " ")
		c.Notes = append(c.Notes, note(CodeTagsDropped, list, "tags left out (Croncrow tags are 1 to %d lowercase letters, digits, - or _, at most %d): %s", store.MaxTagLen, store.MaxTags, list))
	}
}

// setGrace turns a grace period in seconds into whole minutes, rounded
// up, at least 1 and at most MaxGraceMinutes. No value (or zero) keeps
// the server's default.
func (c *Candidate) setGrace(seconds float64) {
	if seconds <= 0 || math.IsNaN(seconds) {
		return
	}
	if seconds > MaxGraceMinutes*60 {
		c.GraceMinutes = MaxGraceMinutes
		c.Notes = append(c.Notes, note(CodeGraceCapped, strconv.Itoa(MaxGraceMinutes), "grace period shortened to %d minutes (7 days), the longest Croncrow allows", MaxGraceMinutes))
		return
	}
	c.GraceMinutes = max(int(math.Ceil(seconds/60)), 1)
}

// setPeriod sets a period in seconds, or skips the check when Croncrow
// cannot watch it.
func (c *Candidate) setPeriod(seconds float64) {
	switch {
	case seconds < minPeriod || math.IsNaN(seconds):
		c.skip(note(CodePeriodTooShort, "", "the period is shorter than a minute, the shortest Croncrow watches"))
	case seconds > maxPeriod:
		c.skip(note(CodePeriodTooLong, "", "the period is longer than 366 days, the longest Croncrow watches"))
	default:
		c.PeriodSeconds = int(math.Ceil(seconds))
	}
}

// setSchedule sets a cron schedule and its time zone, or skips the check.
func (c *Candidate) setSchedule(expr, tz string) {
	expr = strings.Join(strings.Fields(expr), " ")
	if len(expr) > 200 {
		expr = expr[:200]
	}
	if sched, err := cronexpr.Parse(expr); err != nil || sched.IsReboot() {
		c.skip(note(CodeUnsupportedSchedule, expr, "the schedule %q is not a cron expression Croncrow reads", expr))
		return
	}
	tz = strings.TrimSpace(tz)
	if tz == "UTC" || tz == "Etc/UTC" {
		tz = ""
	}
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || len(tz) > 64 {
			if len(tz) > 64 {
				tz = tz[:64]
			}
			c.skip(note(CodeUnknownTimezone, tz, "unknown time zone %q", tz))
			return
		}
	}
	c.Schedule, c.Timezone = expr, tz
}

// every reads the interval schedules of Cronitor: "every 5 minutes",
// "every hour", "every 2 days".
var every = regexp.MustCompile(`^every\s+(?:(\d{1,6})\s+)?(second|minute|hour|day|week)s?$`)

var unitSeconds = map[string]float64{"second": 1, "minute": 60, "hour": 3600, "day": 86400, "week": 7 * 86400}

// interval returns the seconds of an interval schedule, or false.
func interval(s string) (float64, bool) {
	m := every.FindStringSubmatch(strings.ToLower(strings.Join(strings.Fields(s), " ")))
	if m == nil {
		return 0, false
	}
	n := 1.0
	if m[1] != "" {
		v, err := strconv.Atoi(m[1])
		if err != nil || v == 0 {
			return 0, false
		}
		n = float64(v)
	}
	return n * unitSeconds[m[2]], true
}
