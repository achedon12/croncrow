package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/achedon12/croncrow/internal/version"
)

// MaxResponse bounds the answer of Healthchecks.io that is read.
const MaxResponse = 2 << 20

// FetchError is a Healthchecks.io answer that is not the list of checks.
// It never holds the API key, nor what the service answered.
type FetchError struct {
	// Kind: "refused" (401, 403), "rate_limited" (429), "redirect" (3xx,
	// never followed), "status" (any other), "too_large".
	Kind   string
	Status int
}

func (e *FetchError) Error() string {
	switch e.Kind {
	case "refused":
		return fmt.Sprintf("the API key was refused (%d)", e.Status)
	case "rate_limited":
		return "too many requests (429)"
	case "redirect":
		return fmt.Sprintf("redirected (%d)", e.Status)
	case "too_large":
		return "the answer is larger than 2 MB"
	}
	return fmt.Sprintf("unexpected answer (%d)", e.Status)
}

// FetchHealthchecks reads the checks of a Healthchecks.io project
// through its Management API v3: GET {base}/api/v3/checks/ with the key
// in the X-Api-Key header (a read-only key works). The key is only sent
// in that header. client must not follow redirects.
func FetchHealthchecks(ctx context.Context, client *http.Client, base, key string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v3/checks/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, &FetchError{Kind: "refused", Status: res.StatusCode}
	case res.StatusCode == http.StatusTooManyRequests:
		return nil, &FetchError{Kind: "rate_limited", Status: res.StatusCode}
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, &FetchError{Kind: "redirect", Status: res.StatusCode}
	case res.StatusCode != http.StatusOK:
		return nil, &FetchError{Kind: "status", Status: res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxResponse {
		return nil, &FetchError{Kind: "too_large", Status: res.StatusCode}
	}
	return data, nil
}

// hcCheck is a check as the Management API v3 lists it. A read-write key
// gives uuid and ping_url; a read-only one gives unique_key instead.
type hcCheck struct {
	Name      string   `json:"name"`
	Slug      string   `json:"slug"`
	Tags      string   `json:"tags"`
	Desc      string   `json:"desc"`
	Timeout   *float64 `json:"timeout"`
	Schedule  *string  `json:"schedule"`
	TZ        string   `json:"tz"`
	Grace     *float64 `json:"grace"`
	Status    string   `json:"status"`
	UUID      string   `json:"uuid"`
	UniqueKey string   `json:"unique_key"`
}

// ErrNotHealthchecks is an answer that is not a list of checks.
var ErrNotHealthchecks = errors.New("the answer is not a Healthchecks.io list of checks")

// ErrTooManyChecks is a project of more than MaxChecks checks.
var ErrTooManyChecks = fmt.Errorf("more than %d checks: import them in several projects", MaxChecks)

// ParseHealthchecks maps the answer of GET /api/v3/checks/: simple checks
// (a timeout) get a period, cron checks their schedule and time zone;
// OnCalendar schedules are skipped.
func ParseHealthchecks(data []byte) ([]Candidate, error) {
	var body struct {
		Checks *[]hcCheck `json:"checks"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Checks == nil {
		return nil, ErrNotHealthchecks
	}
	if len(*body.Checks) > MaxChecks {
		return nil, ErrTooManyChecks
	}
	out := make([]Candidate, 0, len(*body.Checks))
	for _, hc := range *body.Checks {
		out = append(out, mapHealthcheck(&hc))
	}
	return out, nil
}

func mapHealthcheck(hc *hcCheck) Candidate {
	c := Candidate{SourceName: clip(hc.Name)}
	for _, id := range []string{hc.UUID, hc.UniqueKey, hc.Slug} {
		if c.SourceID = clip(id); c.SourceID != "" {
			break
		}
	}
	// Healthchecks.io allows checks without a name.
	for _, name := range []string{hc.Name, hc.Slug, firstLine(hc.Desc), c.SourceID} {
		if c.Name = clip(name); c.Name != "" {
			break
		}
	}
	switch {
	case hc.Schedule != nil && strings.TrimSpace(*hc.Schedule) != "":
		c.setSchedule(clip(*hc.Schedule), clip(hc.TZ))
	case hc.Timeout != nil:
		c.setPeriod(*hc.Timeout)
	default:
		c.skip(note(CodeNoSchedule, "", "neither a period nor a schedule"))
	}
	if hc.Grace != nil {
		c.setGrace(*hc.Grace)
	}
	c.setTags(strings.Fields(hc.Tags))
	if hc.Status == "paused" {
		c.Notes = append(c.Notes, note(CodePaused, "", "paused at the source: Croncrow watches it from its first ping"))
	}
	return c
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
