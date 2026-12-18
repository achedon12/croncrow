package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Text from the server (job labels, incident titles, error messages, run
// output) is written to a terminal: a control character in it could clear
// or rewrite the screen, set the window title, write to the clipboard
// (OSC 52) or hide a link. Control characters are therefore shown as
// visible \xNN escapes.

// escape shows the C0 and C1 control characters, ESC and DEL of s, and the
// bytes that are not UTF-8, as \xNN. With layout, newlines and tabs are kept.
func escape(s string, layout bool) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < 0x20 || b >= 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case layout && (r == '\n' || r == '\t'):
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// cell is a table cell or a one-line value: newlines and tabs are escaped
// too, so they cannot break the layout.
func cell(s string) string { return escape(s, false) }

// escaper writes to a terminal stream with the control characters escaped
// (newlines and tabs kept). Each Write is escaped on its own: the client
// writes whole lines.
type escaper struct{ w io.Writer }

func (e escaper) Write(p []byte) (int, error) {
	if _, err := io.WriteString(e.w, escape(string(p), true)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// isTerminal reports whether w is a terminal (a character device).
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
