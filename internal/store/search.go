package store

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Snippet markers around the matched words of an output search hit.
const (
	MatchStart = "\x02"
	MatchEnd   = "\x03"
)

// Bounds of a search query.
const (
	MaxSearchLength = 200
	MaxSearchTerms  = 10
)

// OutputHit is a run whose output matches a search.
type OutputHit struct {
	RunID      int64     `json:"run_id"`
	JobID      int64     `json:"job_id"`
	HostID     int64     `json:"host_id"`
	Hostname   string    `json:"hostname"`
	StartedAt  time.Time `json:"started_at"`
	Status     string    `json:"status"`
	Snippet    string    `json:"snippet"`
	JobType    string    `json:"job_type"`
	JobCommand string    `json:"-"`
	JobUnit    string    `json:"-"`
	JobDesc    string    `json:"-"`
}

// JobLabel is the label of the hit's job.
func (h *OutputHit) JobLabel() string { return LabelFor(h.JobType, h.JobCommand, h.JobUnit, h.JobDesc) }

// FTSQuery turns what someone typed into a full-text query that only
// means "all these words": each word is quoted (so that FTS5 operators,
// column filters and parentheses are plain text), the last one also
// matches as a prefix. Words without a letter or a digit are left out.
// ok is false when nothing is left to search.
func FTSQuery(q string) (string, bool) {
	if len(q) > MaxSearchLength {
		q = q[:MaxSearchLength]
	}
	var terms []string
	last := ""
	for _, w := range strings.Fields(q) {
		// The tokens of a word (backup.sh: backup, sh) make a phrase;
		// quotes and operators are only punctuation.
		tokens := strings.FieldsFunc(w, notWordRune)
		if len(tokens) == 0 {
			continue
		}
		terms = append(terms, `"`+strings.Join(tokens, " ")+`"`)
		last = tokens[len(tokens)-1]
		if len(terms) == MaxSearchTerms {
			break
		}
	}
	if len(terms) == 0 {
		return "", false
	}
	// The word being typed matches as a prefix, once long enough.
	if utf8.RuneCountInString(last) >= 4 {
		terms[len(terms)-1] += "*"
	}
	return strings.Join(terms, " "), true
}

// notWordRune is a character that separates words.
func notWordRune(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }

// SearchOutput finds the runs whose output (its first 64 KB) holds every
// word of q, newest first, among the runs of the teams a scope sees.
func (s *Store) SearchOutput(ctx context.Context, q string, limit int, sc Scope) ([]OutputHit, error) {
	query, ok := FTSQuery(q)
	if !ok {
		return []OutputHit{}, nil
	}
	cond, args := sc.where(jobTeam)
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.job_id, r.host_id, h.hostname, r.started_at, r.status,
		snippet(run_output_fts, 0, char(2), char(3), '…', 24), j.type, j.command, j.unit, j.description
		FROM run_output_fts f JOIN runs r ON r.id = f.rowid JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE run_output_fts MATCH ?`+cond+` ORDER BY f.rowid DESC LIMIT ?`, append(append([]any{query}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OutputHit{}
	for rows.Next() {
		var h OutputHit
		var started int64
		if err := rows.Scan(&h.RunID, &h.JobID, &h.HostID, &h.Hostname, &started, &h.Status, &h.Snippet, &h.JobType, &h.JobCommand, &h.JobUnit, &h.JobDesc); err != nil {
			return nil, err
		}
		h.StartedAt = time.Unix(started, 0).UTC()
		h.Snippet = cleanSnippet(h.Snippet)
		out = append(out, h)
	}
	return out, rows.Err()
}

// cleanSnippet keeps a snippet on one line, without ANSI escape sequences
// or control characters other than the match markers.
func cleanSnippet(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x1b {
			// CSI: ESC [ params final-byte; other escapes: ESC + one byte.
			if i+1 < len(s) && s[i+1] == '[' {
				i += 2
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
			} else {
				i++
			}
			continue
		}
		switch {
		case c == '\n' || c == '\r' || c == '\t':
			b.WriteByte(' ')
		case c == 0x02 || c == 0x03:
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
		default:
			b.WriteByte(c)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
