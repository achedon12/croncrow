package logsafe

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestString(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain value", "plain value"},
		{"alice\nlevel=ERROR msg=forged", "alice level=ERROR msg=forged"},
		{"a\r\nb", "a  b"},
		{"tab\there", "tab here"},
		{"nul\x00bell\x07esc\x1b[31m", "nulbellesc[31m"},
		{"next\u0085line", "nextline"},
		{"sep\u2028para\u2029end", "sepparaend"},
		{"bidi\u202eevil\u2066x\u2069", "bidievilx"},
		{"bad\xffutf8", "bad\uFFFDutf8"},
		{"", ""},
	}
	for _, c := range cases {
		if got := String(c.in); got != c.want {
			t.Errorf("String(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStringCapsLength(t *testing.T) {
	got := String(strings.Repeat("é", MaxLen)) // 2 bytes each
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("a long value is not marked as cut: %q", got)
	}
	body := strings.TrimSuffix(got, "…")
	if len(body) > MaxLen || !utf8.ValidString(body) {
		t.Fatalf("cut value is %d bytes (max %d), valid UTF-8: %t", len(body), MaxLen, utf8.ValidString(body))
	}
	short := strings.Repeat("a", MaxLen)
	if String(short) != short {
		t.Fatal("a value of exactly MaxLen bytes was cut")
	}
}

func TestErrAndAny(t *testing.T) {
	if Err(nil) != "" {
		t.Fatal("Err(nil) is not empty")
	}
	if got := Err(errors.New("origin \"https://x\nfake\" refused")); strings.ContainsAny(got, "\r\n") {
		t.Fatalf("Err kept a line break: %q", got)
	}
	if got := Any("panic\r\nforged"); got != "panic  forged" {
		t.Fatalf("Any = %q", got)
	}
	if got := Any(42); got != "42" {
		t.Fatalf("Any(42) = %q", got)
	}
}
