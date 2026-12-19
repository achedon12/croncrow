// Package logsafe makes values that come from outside (requests, agents,
// remote servers) safe to write to the log: one log entry stays one line,
// whatever the value holds.
package logsafe

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLen bounds a value written to the log, in bytes.
const MaxLen = 256

// String returns s as valid UTF-8, without control characters or
// bidirectional overrides, and at most MaxLen bytes (cut on a character
// boundary, marked with an ellipsis). Line breaks become spaces.
func String(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r':
			return r // replaced below
		case r == '\t':
			return ' '
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0x2028, r == 0x2029:
			return -1
		}
		return r
	}, s)
	if len(s) > MaxLen {
		s = s[:MaxLen]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "\n", " ")
}

// Err returns the message of err made safe by String, or "" for nil.
func Err(err error) string {
	if err == nil {
		return ""
	}
	return String(err.Error())
}

// Any returns the value v prints as, made safe by String.
func Any(v any) string {
	return String(fmt.Sprint(v))
}
