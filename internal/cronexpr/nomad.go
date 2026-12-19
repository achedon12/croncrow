package cronexpr

import (
	"fmt"
	"strings"
)

// ParseNomad parses the cron syntax of Nomad periodic jobs: 5 fields as in
// a crontab, 6 fields (the same with a year after them), 7 fields (seconds
// first, a year last), "?" in the day fields, and the @-macros but
// @reboot. The year must be "*" (or "?"): a schedule limited to some
// years, like the L, W and # forms Nomad also reads, is refused, so that
// nothing is expected of the job rather than runs it will not start.
func ParseNomad(expr string) (*Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	fields := strings.Fields(trimmed)
	refuse := func(why string) error {
		return &ParseError{Code: ErrFields, Length: len(trimmed), Text: trimmed, Got: len(fields),
			msg: fmt.Sprintf("cronexpr: %s in the Nomad schedule %q", why, trimmed)}
	}
	if strings.HasPrefix(trimmed, "@") {
		lower := strings.ToLower(trimmed)
		if lower == "@reboot" || strings.HasPrefix(lower, "@every") {
			return nil, refuse("no calendar")
		}
		return parse(trimmed, false)
	}
	if len(fields) > 0 && strings.Contains(fields[0], "=") {
		return nil, refuse("a time zone prefix")
	}
	switch len(fields) {
	case 5:
	case 6, 7:
		if year := fields[len(fields)-1]; year != "*" && year != "?" {
			return nil, refuse("a year")
		}
		fields = fields[:len(fields)-1]
	default:
		return nil, refuse("expected 5, 6 or 7 fields")
	}
	// 5 fields are a crontab's (with "?" allowed), 6 have seconds first.
	s, err := parse(strings.Join(fields, " "), true)
	if err != nil {
		return nil, err
	}
	s.expr = trimmed
	return s, nil
}
