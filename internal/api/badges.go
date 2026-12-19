package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

const (
	badgePath        = "/badge/"
	maxBadgeLabelLen = 40
)

var badgeFile = regexp.MustCompile(`^([A-Za-z0-9_-]{22})\.svg$`)

// badgeText is what a badge says for each job status, and its colour.
var badgeText = map[string][2]string{
	store.JobOK:      {"passing", "#2e7d32"},
	store.JobFailing: {"failing", "#c62828"},
	store.JobMissed:  {"missed", "#d97706"},
	store.JobRunning: {"running", "#1d4ed8"},
	store.JobUnknown: {"unknown", "#6b7280"},
}

// svgEscaper escapes text for XML content and attributes.
var svgEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

// textWidth estimates the width of text in 11px Verdana, as other badges
// do, without measuring fonts.
func textWidth(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case strings.ContainsRune("il.,:;!|'", r):
			w += 4
		case strings.ContainsRune("mwMW", r):
			w += 10
		case r >= 'A' && r <= 'Z':
			w += 8
		default:
			w += 7
		}
	}
	return w
}

// BadgeSVG draws a flat badge: the label on grey, the status in colour.
func BadgeSVG(label, status string) []byte {
	if utf8.RuneCountInString(label) > maxBadgeLabelLen {
		label = string([]rune(label)[:maxBadgeLabelLen-1]) + "…"
	}
	t, ok := badgeText[status]
	if !ok {
		t = badgeText[store.JobUnknown]
	}
	lw, rw := textWidth(label)+12, textWidth(t[0])+12
	l, s := svgEscaper.Replace(label), svgEscaper.Replace(t[0])
	return fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" width="%[1]d" height="20" role="img" aria-label="%[4]s: %[5]s">`+
		`<title>%[4]s: %[5]s</title>`+
		`<linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>`+
		`<clipPath id="r"><rect width="%[1]d" height="20" rx="3" fill="#fff"/></clipPath>`+
		`<g clip-path="url(#r)"><rect width="%[2]d" height="20" fill="#555"/><rect x="%[2]d" width="%[3]d" height="20" fill="%[6]s"/><rect width="%[1]d" height="20" fill="url(#s)"/></g>`+
		`<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">`+
		`<text x="%[7]d" y="15" fill="#010101" fill-opacity=".3">%[4]s</text><text x="%[7]d" y="14">%[4]s</text>`+
		`<text x="%[8]d" y="15" fill="#010101" fill-opacity=".3">%[5]s</text><text x="%[8]d" y="14">%[5]s</text></g></svg>`,
		lw+rw, lw, rw, l, s, t[1], lw/2, lw+rw/2)
}

// badge serves a job's public status badge: its label and status, nothing
// else. Unknown and revoked ids get the same 404.
func (s *Server) badge(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.badgeLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	m := badgeFile.FindStringSubmatch(r.PathValue("file"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	b, err := s.Store.BadgeByID(r.Context(), m[1])
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.internalError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml; charset=utf-8")
	h.Set("Cache-Control", "no-cache, max-age=0")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	_, _ = w.Write(BadgeSVG(b.Label, b.Status))
}

func (s *Server) badgeURL(r *http.Request, j *store.Job) string {
	if j.BadgeID == "" {
		return ""
	}
	return s.baseURL(r) + badgePath + j.BadgeID + ".svg"
}

func (s *Server) enableBadge(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	id := j.ID
	if _, err := s.Store.SetJobBadge(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "job not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.getJob(w, r)
}

func (s *Server) disableBadge(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	id := j.ID
	if err := s.Store.ClearJobBadge(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "job not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.getJob(w, r)
}
