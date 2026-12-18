package store

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// MaxPatternLength is the longest output assertion pattern, in bytes.
const MaxPatternLength = 512

// Failure reasons stored on a run failed by an output assertion: the rule
// and its pattern, as "<rule>:<pattern>".
const (
	ReasonMissing = "missing" // the output did not match the success pattern
	ReasonMatched = "matched" // the output matched the failure pattern
)

// Assertions are the output rules of a job: the output must match Success
// (when set) and must not match Failure (when set).
type Assertions struct {
	Success, Failure *regexp.Regexp
}

// Empty reports whether no rule is set.
func (a *Assertions) Empty() bool { return a == nil || (a.Success == nil && a.Failure == nil) }

// Check returns why output breaks a rule, or "" when it does not. Output
// is checked as it is stored (the first CRONCROW_OUTPUT_LIMIT_KB).
func (a *Assertions) Check(output string) string {
	if a.Empty() {
		return ""
	}
	if a.Failure != nil && a.Failure.MatchString(output) {
		return ReasonMatched + ":" + a.Failure.String()
	}
	if a.Success != nil && !a.Success.MatchString(output) {
		return ReasonMissing + ":" + a.Success.String()
	}
	return ""
}

// ValidatePattern checks an assertion pattern: at most MaxPatternLength
// bytes of valid UTF-8 without control characters, and a valid RE2
// expression (Go's regexp syntax: no backreferences or lookarounds, and
// matching time linear in the output).
func ValidatePattern(p string) error {
	if p == "" {
		return nil
	}
	if len(p) > MaxPatternLength {
		return fmt.Errorf("a pattern is %d characters at most", MaxPatternLength)
	}
	if !utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("a pattern cannot hold control characters")
	}
	if _, err := regexp.Compile(p); err != nil {
		return fmt.Errorf("invalid regular expression: %s", strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return nil
}

var patternCache sync.Map // pattern -> *regexp.Regexp
var patternCount int
var patternMu sync.Mutex

func compiled(p string) *regexp.Regexp {
	if p == "" {
		return nil
	}
	if re, ok := patternCache.Load(p); ok {
		return re.(*regexp.Regexp)
	}
	re, err := regexp.Compile(p)
	if err != nil || len(p) > MaxPatternLength {
		return nil
	}
	patternMu.Lock()
	if patternCount >= 2000 {
		patternCache.Clear()
		patternCount = 0
	}
	patternCount++
	patternMu.Unlock()
	patternCache.Store(p, re)
	return re
}

// Assertions returns the job's output rules (nil when it has none).
func (j *Job) Assertions() *Assertions {
	if j.OutputSuccessPattern == "" && j.OutputFailurePattern == "" {
		return nil
	}
	return &Assertions{Success: compiled(j.OutputSuccessPattern), Failure: compiled(j.OutputFailurePattern)}
}

// SplitReason splits a stored failure reason into its rule and pattern.
func SplitReason(reason string) (rule, pattern string, ok bool) {
	rule, pattern, ok = strings.Cut(reason, ":")
	if !ok || (rule != ReasonMissing && rule != ReasonMatched) {
		return "", "", false
	}
	return rule, pattern, true
}
