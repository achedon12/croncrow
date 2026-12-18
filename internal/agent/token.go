package agent

import (
	"errors"
	"io"
	"os"
	"strings"
)

// TokenEnv is the environment variable that can hold the enrollment token.
const TokenEnv = "CRONCROW_TOKEN"

// EnrollmentToken returns the enrollment token for `register`, from the
// first of: --token (works, but any local user can read a command line in
// the process list), --token-file (a path, or - for standard input), or
// the CRONCROW_TOKEN environment variable.
func EnrollmentToken(flagValue, file string, getenv func(string) string, stdin io.Reader) (string, error) {
	tok := flagValue
	if tok == "" && file != "" {
		var r io.Reader = stdin
		if file != "-" {
			f, err := os.Open(file)
			if err != nil {
				return "", err
			}
			defer f.Close()
			r = f
		}
		b, err := io.ReadAll(io.LimitReader(r, 4096))
		if err != nil {
			return "", err
		}
		tok = string(b)
	}
	if tok == "" {
		tok = getenv(TokenEnv)
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", errors.New("no enrollment token: set " + TokenEnv + ", or use --token-file PATH (- for standard input)")
	}
	if strings.ContainsAny(tok, " \t\r\n") {
		return "", errors.New("the enrollment token must be a single word")
	}
	return tok, nil
}
