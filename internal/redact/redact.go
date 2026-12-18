// Package redact masks secrets in shell commands before they leave the UI
// (notifications, logs).
package redact

import "regexp"

// Mask replaces secret values.
const Mask = "****"

var rules = []struct {
	re   *regexp.Regexp
	repl string
}{
	// NAME=value assignments whose name looks secret (PGPASSWORD=..., API_KEY='...').
	{regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:PASS|SECRET|TOKEN|KEY|PWD)[A-Z0-9_]*)=("[^"]*"|'[^']*'|\S+)`), `${1}=` + Mask},
	// Authorization headers and bearer tokens.
	{regexp.MustCompile(`(?i)(Authorization:\s*)(?:(Bearer|Basic|Token)\s+)?[^"'\s]+`), `${1}${2} ` + Mask},
	{regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]+`), `${1}` + Mask},
	// --password=value, --token value, --api-key value, ...
	{regexp.MustCompile(`(?i)(--(?:password|passwd|pass|token|api-key|apikey|api_key|secret|auth-token|access-token)(?:=|\s+))("[^"]*"|'[^']*'|\S+)`), `${1}` + Mask},
	// -p value / -pvalue (mysql style).
	{regexp.MustCompile(`(\s-p)(\s+)?("[^"]*"|'[^']*'|[^\s-]\S*)`), `${1}${2}` + Mask},
	// URL user info: scheme://user:pass@host.
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)[^@\s/]+@`), `${1}` + Mask + `@`},
	// Token-like query parameters.
	{regexp.MustCompile(`(?i)([?&](?:token|access_token|api_key|apikey|key|secret|password|pass|pwd|auth|sig|signature)=)[^&\s"']+`), `${1}` + Mask},
}

// Command masks secrets in a shell command.
func Command(cmd string) string {
	for _, r := range rules {
		cmd = r.re.ReplaceAllString(cmd, r.repl)
	}
	return cmd
}
