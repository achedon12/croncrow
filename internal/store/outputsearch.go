package store

import (
	"context"
	"errors"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Bounds of a search through run output.
const (
	// MaxRegexProgram is the most instructions a compiled pattern may
	// have: it bounds the time spent on each byte.
	MaxRegexProgram = 2000
	// MaxMatchLines is the most matching lines shown per run.
	MaxMatchLines = 5
	// matchLineBytes is how much of a long line is matched.
	matchLineBytes = 16 << 10
	// shownLineBytes is how much of a matching line is shown.
	shownLineBytes = 300
	// indexedChars is how much of a run's output the full-text index holds
	// (migration 019), in characters.
	indexedChars = 65536
)

// ScanLimits bound one regular expression search.
type ScanLimits struct {
	// Runs is the most runs read.
	Runs int
	// Bytes is the most output read.
	Bytes int64
	// Time is the time given to the search.
	Time time.Duration
}

// DefaultScanLimits are the limits of a regular expression search.
var DefaultScanLimits = ScanLimits{Runs: 2000, Bytes: 64 << 20, Time: 3 * time.Second}

// Why a regular expression search stopped before the end.
const (
	TruncatedTime  = "time"
	TruncatedBytes = "bytes"
	TruncatedRuns  = "runs"
)

// ErrBadPattern is returned for a regular expression that is refused.
var ErrBadPattern = errors.New("bad pattern")

// PatternError says why a regular expression is refused.
type PatternError struct{ Msg string }

func (e *PatternError) Error() string { return e.Msg }

// Is makes a PatternError an ErrBadPattern for errors.Is.
func (e *PatternError) Is(target error) bool { return target == ErrBadPattern }

// OutputQuery is a search through run output, among the runs of the teams
// Scope sees.
type OutputQuery struct {
	Query string
	// Regex: Query is a regular expression (RE2 syntax), matched line by
	// line on the whole stored output; otherwise words looked up in the
	// full-text index.
	Regex bool
	// IgnoreCase for a regular expression; words always ignore case.
	IgnoreCase bool
	JobID      int64
	HostID     int64
	Tag        string
	Status     string
	// From and To bound the runs' start (To excluded); zero: no bound.
	From, To time.Time
	// Before is the cursor of the next page: runs older than this id.
	Before int64
	Limit  int
	Scope  Scope
	Limits ScanLimits
}

// MatchLine is a line of output that matches, the matches between
// MatchStart and MatchEnd. Line counts from 1.
type MatchLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// OutputMatch is a run whose output matches.
type OutputMatch struct {
	OutputHit
	// Lines are the first matching lines, MatchCount how many lines match.
	Lines      []MatchLine
	MatchCount int
}

// OutputResult is a page of an output search.
type OutputResult struct {
	Runs []OutputMatch
	// Next is the cursor of the next page, 0 at the end.
	Next int64
	// Truncated says why a regular expression search stopped early.
	Truncated    string
	ScannedRuns  int
	ScannedBytes int64
}

// CompileOutputRegex checks and compiles a pattern for SearchRunOutput:
// 200 characters and MaxRegexProgram instructions at most.
func CompileOutputRegex(pattern string, ignoreCase bool) (*regexp.Regexp, *syntax.Regexp, error) {
	if pattern == "" {
		return nil, nil, &PatternError{"the pattern is empty"}
	}
	if len(pattern) > MaxSearchLength {
		return nil, nil, &PatternError{"a pattern is 200 characters at most"}
	}
	flags := syntax.Perl
	if ignoreCase {
		flags |= syntax.FoldCase
	}
	tree, err := syntax.Parse(pattern, flags)
	if err != nil {
		return nil, nil, &PatternError{"invalid pattern: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")}
	}
	tree = tree.Simplify()
	prog, err := syntax.Compile(tree)
	if err != nil || len(prog.Inst) > MaxRegexProgram {
		return nil, nil, &PatternError{"the pattern is too complex"}
	}
	if ignoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, nil, &PatternError{"invalid pattern"}
	}
	return re, tree, nil
}

// SearchRunOutput searches run output, newest runs first. Words are
// looked up in the full-text index (the first 64 KB of each run). A
// regular expression reads the stored output of the candidate runs, within
// q.Limits: what was found until then comes back with Truncated set. The
// scope and the filters are applied in SQL, before any output is read.
func (s *Store) SearchRunOutput(ctx context.Context, q OutputQuery) (*OutputResult, error) {
	if q.Regex {
		return s.scanOutput(ctx, q)
	}
	return s.searchOutputWords(ctx, q)
}

const outputHitCols = `r.id, r.job_id, j.host_id, h.hostname, r.started_at, r.status, j.type, j.command, j.unit, j.description`

// outputFilter is the WHERE clause of the scope and the filters of q.
func outputFilter(q *OutputQuery) (string, []any) {
	cond, args := q.Scope.where(jobTeam)
	where := ` WHERE r.output != ''` + cond
	if !q.From.IsZero() {
		where += ` AND r.started_at >= ?`
		args = append(args, q.From.Unix())
	}
	if !q.To.IsZero() {
		where += ` AND r.started_at < ?`
		args = append(args, q.To.Unix())
	}
	if q.Before > 0 {
		where += ` AND r.id < ?`
		args = append(args, q.Before)
	}
	if q.JobID > 0 {
		where += ` AND r.job_id = ?`
		args = append(args, q.JobID)
	}
	if q.HostID > 0 {
		where += ` AND j.host_id = ?`
		args = append(args, q.HostID)
	}
	if q.Status != "" {
		where += ` AND r.status = ?`
		args = append(args, q.Status)
	}
	if q.Tag != "" {
		where += taggedJob
		args = append(args, q.Tag, q.Tag)
	}
	return where, args
}

func (s *Store) searchOutputWords(ctx context.Context, q OutputQuery) (*OutputResult, error) {
	res := &OutputResult{Runs: []OutputMatch{}}
	query, ok := FTSQuery(q.Query)
	if !ok {
		return res, nil
	}
	words := searchWords(q.Query)
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(quoted, "|"))
	where, args := outputFilter(&q)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+outputHitCols+`, substr(r.output, 1, `+strconv.Itoa(indexedChars)+`),
		snippet(run_output_fts, 0, char(2), char(3), '…', 24)
		FROM run_output_fts f JOIN runs r ON r.id = f.rowid JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id`+
		where+` AND run_output_fts MATCH ? ORDER BY f.rowid DESC LIMIT ?`, append(args, query, q.Limit+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m OutputMatch
		var output string
		if err := scanOutputHit(rows, &m.OutputHit, &output, &m.Snippet); err != nil {
			return nil, err
		}
		if len(res.Runs) == q.Limit {
			res.Next = res.Runs[len(res.Runs)-1].RunID
			break
		}
		m.Snippet = cleanSnippet(m.Snippet)
		m.Lines, m.MatchCount, _ = matchLines(ctx, re, output)
		res.Runs = append(res.Runs, m)
	}
	return res, rows.Err()
}

// searchWords are the words of a search, as FTSQuery reads them.
func searchWords(q string) []string {
	if len(q) > MaxSearchLength {
		q = q[:MaxSearchLength]
	}
	var out []string
	for _, w := range strings.Fields(q) {
		out = append(out, strings.FieldsFunc(w, notWordRune)...)
	}
	return out
}

func (s *Store) scanOutput(ctx context.Context, q OutputQuery) (*OutputResult, error) {
	res := &OutputResult{Runs: []OutputMatch{}}
	re, tree, err := CompileOutputRegex(q.Query, q.IgnoreCase)
	if err != nil {
		return nil, err
	}
	lim := q.Limits
	if lim.Runs <= 0 {
		lim = DefaultScanLimits
	}
	ctx, cancel := context.WithTimeout(ctx, lim.Time)
	defer cancel()
	where, args := outputFilter(&q)
	// Runs whose indexed part lacks the pattern's words cannot match,
	// unless their output goes past the index or has escape sequences
	// (the index reads their parameters as part of the next word, lines
	// are matched without them).
	if fts, ok := regexPrefilter(tree); ok {
		where += ` AND (r.id IN (SELECT rowid FROM run_output_fts WHERE run_output_fts MATCH ?)
			OR length(r.output) > ` + strconv.Itoa(indexedChars) + ` OR instr(r.output, char(27)) > 0)`
		args = append(args, fts)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+outputHitCols+`, r.output
		FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id`+where+
		` ORDER BY r.id DESC LIMIT ?`, append(args, lim.Runs)...)
	if err != nil {
		if ctx.Err() != nil {
			res.Truncated = TruncatedTime
			return res, nil
		}
		return nil, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		var m OutputMatch
		var output string
		if err := scanOutputHit(rows, &m.OutputHit, &output, nil); err != nil {
			return nil, err
		}
		if res.ScannedRuns > 0 && res.ScannedBytes+int64(len(output)) > lim.Bytes {
			res.Truncated = TruncatedBytes
			break
		}
		var done bool
		m.Lines, m.MatchCount, done = matchLines(ctx, re, output)
		if !done {
			res.Truncated = TruncatedTime
			break
		}
		res.ScannedRuns++
		res.ScannedBytes += int64(len(output))
		last = m.RunID
		if m.MatchCount > 0 {
			res.Runs = append(res.Runs, m)
			if len(res.Runs) == q.Limit {
				res.Next = last
				return res, nil
			}
		}
	}
	if err := rows.Err(); err != nil && ctx.Err() == nil {
		return nil, err
	}
	if res.Truncated == "" && ctx.Err() != nil {
		res.Truncated = TruncatedTime
	}
	if res.Truncated == "" && res.ScannedRuns == lim.Runs {
		res.Truncated = TruncatedRuns
	}
	if res.Truncated != "" && last > 0 {
		res.Next = last
	}
	return res, nil
}

func scanOutputHit(rows interface{ Scan(...any) error }, h *OutputHit, output, snippet *string) error {
	var started int64
	dest := []any{&h.RunID, &h.JobID, &h.HostID, &h.Hostname, &started, &h.Status, &h.JobType, &h.JobCommand, &h.JobUnit, &h.JobDesc, output}
	if snippet != nil {
		dest = append(dest, snippet)
	}
	if err := rows.Scan(dest...); err != nil {
		return err
	}
	h.StartedAt = time.Unix(started, 0).UTC()
	return nil
}

// matchLines finds the lines of output that re matches, escape sequences
// and control characters left out, and the first 16 KB of each line
// matched: the first MaxMatchLines of them and how many there are. done
// is false when ctx ended first.
func matchLines(ctx context.Context, re *regexp.Regexp, output string) (lines []MatchLine, count int, done bool) {
	lines = []MatchLine{}
	for n := 1; output != ""; n++ {
		line := output
		if i := strings.IndexByte(output, '\n'); i >= 0 {
			line, output = output[:i], output[i+1:]
		} else {
			output = ""
		}
		if n%512 == 0 && ctx.Err() != nil {
			return lines, count, false
		}
		text := cleanLine(line)
		if len(text) > matchLineBytes {
			text = text[:matchLineBytes]
		}
		if len(lines) == MaxMatchLines {
			if re.MatchString(text) {
				count++
			}
			continue
		}
		found := re.FindAllStringIndex(text, 20)
		if found == nil {
			continue
		}
		count++
		lines = append(lines, MatchLine{Line: n, Text: markLine(text, found)})
	}
	return lines, count, ctx.Err() == nil
}

// markLine puts the matches of a line between MatchStart and MatchEnd,
// keeping about shownLineBytes around the first one.
func markLine(text string, found [][]int) string {
	start, end := 0, len(text)
	if len(text) > shownLineBytes {
		start = max(0, found[0][0]-shownLineBytes/3)
		for start > 0 && !utf8.RuneStart(text[start]) {
			start--
		}
		end = min(len(text), start+shownLineBytes)
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	at := start
	for _, m := range found {
		if m[0] < at || m[1] > end || m[0] == m[1] {
			continue
		}
		b.WriteString(text[at:m[0]])
		b.WriteString(MatchStart)
		b.WriteString(text[m[0]:m[1]])
		b.WriteString(MatchEnd)
		at = m[1]
	}
	b.WriteString(text[at:end])
	if end < len(text) {
		b.WriteString("…")
	}
	return b.String()
}

// cleanLine is a line without ANSI escape sequences, its other control
// characters turned into spaces (they separate words, as in the index).
func cleanLine(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x1b:
			// CSI: ESC [ params final-byte; other escapes: ESC + one byte.
			if i+1 < len(s) && s[i+1] == '[' {
				i += 2
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
			} else {
				i++
			}
		case c < 0x20 || c == 0x7f:
			b.WriteByte(' ')
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// regexPrefilter is a full-text query that every output a pattern matches
// also matches, from the words of the literal text the pattern requires;
// ok is false when there is none to rely on. Only whole ASCII words count
// (the index splits on anything but letters and digits); the last one of a
// literal matches as a prefix, the first one only when the pattern starts
// a word or a line just before it.
func regexPrefilter(tree *syntax.Regexp) (string, bool) {
	for tree.Op == syntax.OpCapture && len(tree.Sub) == 1 {
		tree = tree.Sub[0]
	}
	var parts []*syntax.Regexp
	switch tree.Op {
	case syntax.OpLiteral:
		parts = []*syntax.Regexp{tree}
	case syntax.OpConcat:
		parts = tree.Sub
	default:
		return "", false
	}
	var terms []string
	for i, p := range parts {
		for p.Op == syntax.OpCapture && len(p.Sub) == 1 {
			p = p.Sub[0]
		}
		if p.Op != syntax.OpLiteral {
			continue
		}
		lit := string(p.Rune)
		bounded := i > 0 && boundaryOp(parts[i-1].Op)
		for _, w := range literalWords(lit, bounded) {
			terms = append(terms, w)
			if len(terms) == MaxSearchTerms {
				return strings.Join(terms, " "), true
			}
		}
	}
	if len(terms) == 0 {
		return "", false
	}
	return strings.Join(terms, " "), true
}

func boundaryOp(op syntax.Op) bool {
	return op == syntax.OpWordBoundary || op == syntax.OpBeginLine || op == syntax.OpBeginText
}

// literalWords are the full-text terms a literal guarantees: its ASCII
// words of 2 characters or more that start after a separator (or at its
// start when bounded), the last one as a prefix.
func literalWords(lit string, bounded bool) []string {
	isWord := func(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
	var out []string
	for i := 0; i < len(lit); {
		if !isWord(lit[i]) {
			i++
			continue
		}
		j := i
		for j < len(lit) && isWord(lit[j]) {
			j++
		}
		whole := i > 0 || bounded
		ascii := (i == 0 || lit[i-1] < utf8.RuneSelf) && (j == len(lit) || lit[j] < utf8.RuneSelf)
		if whole && ascii && j-i >= 2 {
			term := `"` + strings.ToLower(lit[i:j]) + `"`
			if j == len(lit) {
				term += "*"
			}
			out = append(out, term)
		}
		i = j
	}
	return out
}
