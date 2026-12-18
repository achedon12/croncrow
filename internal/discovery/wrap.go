package discovery

import (
	"fmt"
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

var (
	validKey    = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	validBinary = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
)

// ValidKey reports whether key may appear in a wrapped crontab line.
func ValidKey(key string) bool { return validKey.MatchString(key) }

// Wrap returns cmd wrapped for full tracking with the given agent binary.
// binary must be an absolute path made of safe characters and key must
// match [A-Za-z0-9_.-]+, so that nothing but the quoted original command
// can reach the shell.
func Wrap(cmd, binary, key string) (string, error) {
	if !validKey.MatchString(key) {
		return "", fmt.Errorf("invalid job key %q", key)
	}
	if !validBinary.MatchString(binary) || strings.Contains(binary, "..") {
		return "", fmt.Errorf("invalid agent binary path %q", binary)
	}
	if strings.ContainsAny(cmd, "\n\r") {
		return "", fmt.Errorf("command must be a single line")
	}
	head, tail := CommandHead(cmd)
	return binary + " run --job " + key + " -- /bin/sh -c " + shellQuote(head) + tail, nil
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
