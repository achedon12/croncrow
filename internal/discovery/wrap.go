package discovery

import (
	"regexp"
	"strings"
)

// The full-tracking wrapper turns
//
//	backup.sh --all && echo done
//
// into
//
//	/usr/local/bin/croncrow-agent run --job <key> -- /bin/sh -c 'backup.sh --all && echo done'
//
// The original command is quoted so that operators (&&, |, ;) and
// redirections keep applying to the original command only. Anything after
// the first unescaped '%' (cron's standard input) stays outside the quotes,
// where cron still handles it.

var wrapped = regexp.MustCompile(`^(\S*croncrow-agent) run --job ([A-Za-z0-9_.-]+) -- /bin/sh -c '((?:[^']|'\\'')*)'(.*)$`)

// Wrap returns cmd wrapped for full tracking with the given agent binary.
func Wrap(cmd, binary, key string) string {
	head, tail := CommandHead(cmd)
	return binary + " run --job " + key + " -- /bin/sh -c " + shellQuote(head) + tail
}

// Unwrap reverses Wrap. ok is false when cmd is not wrapped.
func Unwrap(cmd string) (key, inner string, ok bool) {
	m := wrapped.FindStringSubmatch(cmd)
	if m == nil {
		return "", "", false
	}
	return m[2], strings.ReplaceAll(m[3], `'\''`, `'`) + m[4], true
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
