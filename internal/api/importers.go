package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/importer"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// Importing push checks from Healthchecks.io and Cronitor (docs/importers.md).
const (
	defaultHealthchecksURL = "https://healthchecks.io"
	maxImportKeyLen        = 128
	maxImportURLLen        = 512
)

// importItem is one check of the source in a preview: what becomes of it.
type importItem struct {
	SourceID   string `json:"source_id"`
	SourceName string `json:"source_name"`
	// Action: create, skip (Reason says why) or exists (a push check of
	// the team has that name).
	Action string          `json:"action"`
	Reason *importer.Note  `json:"reason,omitempty"`
	Notes  []importer.Note `json:"notes"`
	// Check is the push check created (or to create).
	Check *importCheck `json:"check,omitempty"`
	// ID and PingURL of the created check, once applied (the ping URL as
	// GET /api/checks shows it).
	ID      int64  `json:"id,omitempty"`
	PingURL string `json:"ping_url,omitempty"`
}

type importCheck struct {
	Name          string   `json:"name"`
	PeriodSeconds *int     `json:"period_seconds"`
	Schedule      string   `json:"schedule"`
	Timezone      string   `json:"timezone"`
	GraceMinutes  int      `json:"grace_minutes"`
	Tags          []string `json:"tags"`
}

type importResult struct {
	Source string       `json:"source"`
	TeamID int64        `json:"team_id"`
	DryRun bool         `json:"dry_run"`
	Items  []importItem `json:"items"`
	// Counts of the items by action, and of the checks created.
	Create  int `json:"create"`
	Skip    int `json:"skip"`
	Exists  int `json:"exists"`
	Created int `json:"created"`
}

// importHTTP is the client that reads Healthchecks.io: the notification
// channels' guarded client, with their address policy.
func (s *Server) importHTTP() *http.Client {
	s.importOnce.Do(func() { s.importClient = notify.GuardedClient(s.Config.Notify) })
	return s.importClient
}

// importAllowed applies the per-account limit of imports that call
// another service; it answers 429 and returns false past it.
func (s *Server) importAllowed(w http.ResponseWriter, r *http.Request) bool {
	key := ""
	if id, _ := actor(r); id != nil {
		key = strconv.FormatInt(*id, 10)
	}
	if ok, wait := s.importLimiter.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many imports, try again in a moment")
		return false
	}
	return true
}

// validImportKey: a Healthchecks.io API key is printable ASCII, without
// spaces (it goes in a header).
func validImportKey(k string) bool {
	if k == "" || len(k) > maxImportKeyLen {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] <= ' ' || k[i] > '~' {
			return false
		}
	}
	return true
}

var errImportURL = errors.New("base_url must be the address of a Healthchecks instance, like https://healthchecks.example.com")

// healthchecksBase checks the address of a Healthchecks instance: https,
// or plain http to an address on this machine or the local network that
// the channels' address policy allows. The connection itself is checked
// again by the guarded client.
func (s *Server) healthchecksBase(ctx context.Context, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultHealthchecksURL, nil
	}
	if len(raw) > maxImportURLLen {
		return "", errImportURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" ||
		(u.Scheme != "https" && u.Scheme != "http") {
		return "", errImportURL
	}
	if u.Scheme == "http" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ips, err := lookupHost(ctx, u.Hostname())
		if err != nil {
			return "", errors.New("base_url: cannot resolve " + u.Hostname())
		}
		for _, ip := range ips {
			std := net.IP(ip.AsSlice())
			if !(ip.IsLoopback() || ip.IsPrivate() || cgnat.Contains(ip)) || s.Config.Notify.CheckIP(std) != nil {
				return "", errors.New("base_url: plain http is only for an instance on this machine or the local network, as the channels' address policy allows: use https")
			}
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// lookupHost returns the addresses of a host name or IP address.
func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	return ips, nil
}

// importHealthchecks previews or makes an import of the checks of a
// Healthchecks.io project. The API key is used for this one request:
// never stored, logged or returned.
func (s *Server) importHealthchecks(w http.ResponseWriter, r *http.Request) {
	var b struct {
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
		TeamID  *int64 `json:"team_id"`
		DryRun  *bool  `json:"dry_run"`
	}
	if !readJSON(w, r, 4096, &b) {
		return
	}
	dryRun := b.DryRun == nil || *b.DryRun
	if dryRun {
		auditSkip(r)
	}
	key := strings.TrimSpace(b.APIKey)
	if !validImportKey(key) {
		writeError(w, http.StatusBadRequest, "api_key is required: an API key of the Healthchecks.io project (a read-only one is enough)")
		return
	}
	base, err := s.healthchecksBase(r.Context(), b.BaseURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamEditor)
	if !ok || !s.importAllowed(w, r) {
		return
	}
	// The guarded client gives the whole request 10 seconds.
	data, err := importer.FetchHealthchecks(r.Context(), s.importHTTP(), base, key)
	if err != nil {
		s.healthchecksError(w, r, base, err)
		return
	}
	list, err := importer.ParseHealthchecks(data)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Healthchecks.io: "+err.Error())
		return
	}
	s.importChecks(w, r, "healthchecks", team, dryRun, list)
}

// healthchecksError answers a failed request to Healthchecks.io. The
// message names the host at most: never the key, never what the service
// answered.
func (s *Server) healthchecksError(w http.ResponseWriter, r *http.Request, base string, err error) {
	host := base
	if u, perr := url.Parse(base); perr == nil {
		host = u.Host
	}
	var fe *importer.FetchError
	switch {
	case errors.As(err, &fe) && fe.Kind == "refused":
		writeError(w, http.StatusBadRequest, "Healthchecks.io refused the API key ("+strconv.Itoa(fe.Status)+"): copy it again from the project's settings")
	case errors.As(err, &fe) && fe.Kind == "rate_limited":
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusBadGateway, "Healthchecks.io asks to slow down (429): try again in a minute")
	case errors.As(err, &fe) && fe.Kind == "redirect":
		writeError(w, http.StatusBadGateway, "Healthchecks.io answered with a redirect, which is not followed: give the exact address of the instance")
	case errors.As(err, &fe):
		writeError(w, http.StatusBadGateway, "Healthchecks.io: "+fe.Error())
	case errors.Is(err, notify.ErrBlockedAddress):
		writeError(w, http.StatusBadRequest, "base_url: this address is refused (link-local, metadata, or by CRONCROW_NOTIFY_ALLOW_LOOPBACK / CRONCROW_NOTIFY_BLOCK_PRIVATE)")
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		// The caller went away: nothing to answer, nothing done.
		auditSkip(r)
	default:
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		s.Log.Warn("healthchecks import failed", "host", logsafe.String(host), "err", logsafe.Err(err))
		writeError(w, http.StatusBadGateway, "cannot reach "+host)
	}
}

// importCronitor previews or makes an import of a Cronitor export.
func (s *Server) importCronitor(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Content string `json:"content"`
		TeamID  *int64 `json:"team_id"`
		DryRun  *bool  `json:"dry_run"`
	}
	// The file, escaped in JSON, may take more room than its size.
	if !readJSON(w, r, 2*importer.MaxCronitorFile+4096, &b) {
		return
	}
	dryRun := b.DryRun == nil || *b.DryRun
	if dryRun {
		auditSkip(r)
	}
	if strings.TrimSpace(b.Content) == "" {
		writeError(w, http.StatusBadRequest, "content is required: the Cronitor export (JSON or cronitor.yaml)")
		return
	}
	if len(b.Content) > importer.MaxCronitorFile {
		writeError(w, http.StatusRequestEntityTooLarge, "the file is too large (1 MB at most)")
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamEditor)
	if !ok {
		return
	}
	list, err := importer.ParseCronitor([]byte(b.Content))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.importChecks(w, r, "cronitor", team, dryRun, list)
}

// importChecks validates the mapped checks like POST /api/checks, finds
// the names the team already has, and creates the rest unless it is a
// dry run: all of them in one transaction, or none.
func (s *Server) importChecks(w http.ResponseWriter, r *http.Request, source string, team int64, dryRun bool, list []importer.Candidate) {
	ctx := r.Context()
	jobs, err := s.Store.Jobs(ctx, store.JobFilter{Type: store.JobPush, Scope: store.OnlyTeams(team)})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	taken := map[string]bool{}
	for i := range jobs {
		taken[strings.ToLower(jobs[i].Label())] = true
	}
	grace := int(s.Monitor.Settings(ctx).DefaultGrace.Seconds())
	res := importResult{Source: source, TeamID: team, DryRun: dryRun, Items: make([]importItem, 0, len(list))}
	var create []store.ImportedCheck
	var at []int
	planned := map[string]bool{}
	for _, c := range list {
		item, check := planImport(c, team, grace, taken, planned)
		switch item.Action {
		case "create":
			res.Create++
			create = append(create, check)
			at = append(at, len(res.Items))
		case "exists":
			res.Exists++
		default:
			res.Skip++
		}
		res.Items = append(res.Items, item)
	}
	if dryRun || len(create) == 0 {
		auditSkip(r)
		writeJSON(w, http.StatusOK, res)
		return
	}
	_, total, err := s.Store.JobsPage(ctx, store.JobFilter{Type: store.JobPush, Limit: 1})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if total+len(create) > maxChecks {
		writeError(w, http.StatusConflict, "too many push checks (at most 1000): the import would pass the limit")
		return
	}
	created, err := s.Store.CreatePushChecks(ctx, create)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i, j := range created {
		item := &res.Items[at[i]]
		item.ID = j.ID
		item.PingURL = s.pingURL(r, j)
	}
	res.Created = len(created)
	auditTarget(r, "check", 0, source)
	auditDetail(r, "team %d; created: %d, skipped: %d, already there: %d", team, res.Created, res.Skip, res.Exists)
	for i, c := range create {
		if i == 40 {
			auditDetail(r, "and %d more", len(create)-i)
			break
		}
		auditDetail(r, "created %s", c.Name)
	}
	writeJSON(w, http.StatusOK, res)
}

// planImport decides what becomes of one mapped check. taken holds the
// names (lowercase) of the team's checks, planned those of the checks
// the import creates before this one.
func planImport(c importer.Candidate, team int64, grace int, taken, planned map[string]bool) (importItem, store.ImportedCheck) {
	item := importItem{SourceID: cleanText(c.SourceID, 200), SourceName: cleanText(c.SourceName, maxCheckNameLen), Notes: c.Notes}
	if item.Notes == nil {
		item.Notes = []importer.Note{}
	}
	if c.Skip != nil {
		item.Action, item.Reason = "skip", c.Skip
		return item, store.ImportedCheck{}
	}
	name := cleanText(c.Name, 1024)
	if len(name) > maxCheckNameLen {
		name = cleanText(name, maxCheckNameLen)
		item.Notes = append(item.Notes, importer.Note{Code: "name_shortened", Message: "name shortened to 100 characters"})
	}
	b := checkBody{Name: &name}
	if c.PeriodSeconds > 0 {
		b.PeriodSeconds = []byte(strconv.Itoa(c.PeriodSeconds))
	} else {
		b.Schedule, b.Timezone = &c.Schedule, &c.Timezone
	}
	if c.GraceMinutes > 0 {
		b.GraceMinutes = &c.GraceMinutes
	}
	pc := store.PushCheck{GraceSeconds: max(grace, 60), TeamID: team}
	if err := b.apply(&pc); err != nil {
		item.Action, item.Reason = "skip", &importer.Note{Code: "invalid", Detail: err.Error(), Message: err.Error()}
		return item, store.ImportedCheck{}
	}
	key := strings.ToLower(pc.Name)
	if taken[key] {
		item.Action, item.Reason = "exists", &importer.Note{Code: "exists", Message: "a push check of the team already has this name"}
		return item, store.ImportedCheck{}
	}
	if planned[key] {
		item.Action, item.Reason = "skip", &importer.Note{Code: "duplicate", Message: "another check of the import has this name"}
		return item, store.ImportedCheck{}
	}
	planned[key] = true
	item.Action = "create"
	item.Check = &importCheck{Name: pc.Name, Schedule: pc.Schedule, Timezone: pc.Timezone, GraceMinutes: pc.GraceSeconds / 60, Tags: c.Tags}
	if pc.PeriodSeconds > 0 {
		p := pc.PeriodSeconds
		item.Check.PeriodSeconds = &p
	}
	return item, store.ImportedCheck{PushCheck: pc, Tags: c.Tags}
}
