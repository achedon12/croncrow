package notify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// Incident management services: PagerDuty (Events API v2) and Opsgenie.
// They do not get every message like a chat: an incident of a job opens an
// alert there, and the alert is resolved when the incident closes, with a
// key made from the incident id so that later messages about the same
// incident never open a second one.
const (
	TypePagerDuty = "pagerduty"
	TypeOpsgenie  = "opsgenie"
)

// IncidentService reports whether a channel type is an incident
// management service.
func IncidentService(typ string) bool { return typ == TypePagerDuty || typ == TypeOpsgenie }

// Config keys of the incident services.
const (
	KeyRoutingKey = "routing_key" // PagerDuty: the integration's routing key
	KeyAPIKey     = "api_key"     // Opsgenie: the API integration's key
	KeyRegion     = "region"      // "us" (default) or "eu"
	KeySeverity   = "severity"    // PagerDuty: a fixed severity (empty: by event)
	KeyPriority   = "priority"    // Opsgenie: a fixed priority (empty: by event)
)

// Regions of the services.
const (
	RegionUS = "us"
	RegionEU = "eu"
)

// Addresses of the services, by region.
const (
	PagerDutyAPI   = "https://events.pagerduty.com"
	PagerDutyEUAPI = "https://events.eu.pagerduty.com"
	OpsgenieAPI    = "https://api.opsgenie.com"
	OpsgenieEUAPI  = "https://api.eu.opsgenie.com"
)

// PagerDutyBase is the Events API address of a region.
func PagerDutyBase(region string) string {
	if region == RegionEU {
		return PagerDutyEUAPI
	}
	return PagerDutyAPI
}

// OpsgenieBase is the Alert API address of a region.
func OpsgenieBase(region string) string {
	if region == RegionEU {
		return OpsgenieEUAPI
	}
	return OpsgenieAPI
}

var (
	pagerDutyKey = regexp.MustCompile(`^[A-Za-z0-9]{20,64}$`)
	opsgenieKey  = regexp.MustCompile(`^[A-Za-z0-9-]{20,64}$`)
	pdSeverities = map[string]bool{"critical": true, "error": true, "warning": true, "info": true}
	ogPriorities = map[string]bool{"P1": true, "P2": true, "P3": true, "P4": true, "P5": true}
)

func validateIncidentService(c *store.Channel) error {
	switch r := c.Config[KeyRegion]; r {
	case "", RegionUS, RegionEU:
	default:
		return errors.New("region must be us or eu")
	}
	if c.Type == TypePagerDuty {
		if !pagerDutyKey.MatchString(c.Config[KeyRoutingKey]) {
			return errors.New("routing_key must be the integration key of a PagerDuty service (Events API v2, 32 characters)")
		}
		if s := c.Config[KeySeverity]; s != "" && !pdSeverities[s] {
			return errors.New("severity must be critical, error, warning or info")
		}
		return nil
	}
	if !opsgenieKey.MatchString(c.Config[KeyAPIKey]) {
		return errors.New("api_key must be the key of an Opsgenie API integration")
	}
	if p := c.Config[KeyPriority]; p != "" && !ogPriorities[p] {
		return errors.New("priority must be one of P1, P2, P3, P4, P5")
	}
	return nil
}

// Incident actions.
const (
	ActionTrigger = "trigger"
	ActionResolve = "resolve"
)

// IncidentKey is the key a Croncrow incident has in the services
// (PagerDuty's dedup_key, Opsgenie's alias).
func IncidentKey(id int64) string { return "croncrow-incident-" + strconv.FormatInt(id, 10) }

// hostKey is the key of a host's offline alert.
func hostKey(id int64) string { return "croncrow-host-" + strconv.FormatInt(id, 10) }

// diskKey is the key of a host's disk space alert.
func diskKey(id int64) string { return "croncrow-disk-" + strconv.FormatInt(id, 10) }

// diskForecastKey is the key of the forecast alert of a host's file
// system (a hash of its mount point, which can be long).
func diskForecastKey(id int64, mount string) string {
	sum := sha256.Sum256([]byte(mount))
	return "croncrow-disk-forecast-" + strconv.FormatInt(id, 10) + "-" + hex.EncodeToString(sum[:6])
}

// sloKey is the key of a reliability objective's alert of a reason
// (budget or burn_rate).
func sloKey(id int64, reason string) string {
	return "croncrow-slo-" + strconv.FormatInt(id, 10) + "-" + reason
}

// hostOfLink reads the host id of a /hosts/<id> link.
func hostOfLink(link string) (int64, bool) {
	rest, ok := strings.CutPrefix(link, "/hosts/")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

// IncidentAction says what a message does in an incident service, and
// under which key: a failure or a missed run of an incident opens (or
// adds to) the incident's alert, an offline host opens the host's alert
// and its return resolves it, a host's disk space alert opens an alert of
// its own and the disks' recovery resolves it (one per file system for
// the disk forecast), so do a reliability
// objective's alerts (one per reason) and their recoveries, and a message
// with Resolve resolves the incident's alert. Everything else (recoveries
// of incidents, which are resolved when the incident closes, durations,
// chains, the digest) is left out: action is empty.
func IncidentAction(m Message) (action, key string) {
	switch {
	case m.Resolve && m.IncidentID != 0:
		return ActionResolve, IncidentKey(m.IncidentID)
	case m.IncidentID != 0 && (m.Type == store.AlertFailure || m.Type == store.AlertMissed):
		return ActionTrigger, IncidentKey(m.IncidentID)
	case m.Type == store.AlertSLO && m.SLO != nil:
		if m.Resolve {
			return ActionResolve, sloKey(m.SLO.ID, m.SLO.Reason)
		}
		return ActionTrigger, sloKey(m.SLO.ID, m.SLO.Reason)
	}
	if id, ok := hostOfLink(m.Link); ok {
		switch m.Type {
		case store.AlertOffline:
			return ActionTrigger, hostKey(id)
		case store.AlertRecovered:
			return ActionResolve, hostKey(id)
		case store.AlertDiskSpace:
			if m.DiskForecast != nil {
				if m.Resolve {
					return ActionResolve, diskForecastKey(id, m.DiskForecast.Mount)
				}
				return ActionTrigger, diskForecastKey(id, m.DiskForecast.Mount)
			}
			if m.Resolve {
				return ActionResolve, diskKey(id)
			}
			return ActionTrigger, diskKey(id)
		}
	}
	return "", ""
}

// WantsHostRecovery reports whether a channel takes a host's return
// although it is not subscribed to recoveries: an incident service that
// opened the host's offline alert resolves it then.
func WantsHostRecovery(c *store.Channel, m Message) bool {
	_, host := hostOfLink(m.Link)
	return IncidentService(c.Type) && host && m.Type == store.AlertRecovered && c.Wants(store.AlertOffline)
}

// defaultIncidentClient reaches public addresses only: the services are on
// the internet, whatever the CRONCROW_NOTIFY_* settings say.
var defaultIncidentClient = netguard.Client(netguard.Policy{}, 10*time.Second, nil)

func (s *Sender) incidentClient() *http.Client {
	if s.IncidentHTTP != nil {
		return s.IncidentHTTP
	}
	return defaultIncidentClient
}

// sendIncident delivers a message to PagerDuty or Opsgenie. A test
// message opens an alert and resolves it at once.
func (s *Sender) sendIncident(ctx context.Context, c *store.Channel, m Message) error {
	if m.Type == "test" {
		key := fmt.Sprintf("croncrow-test-%d-%d", c.ID, m.Time.Unix())
		if err := s.incidentRequest(ctx, c, m, ActionTrigger, key); err != nil {
			return err
		}
		return s.incidentRequest(ctx, c, m, ActionResolve, key)
	}
	action, key := IncidentAction(m)
	if action == "" {
		return nil
	}
	return s.incidentRequest(ctx, c, m, action, key)
}

func (s *Sender) incidentRequest(ctx context.Context, c *store.Channel, m Message, action, key string) error {
	req, err := s.IncidentRequest(ctx, c.Type, c.Config, m, action, key)
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid configuration)", Detail: err}
	}
	return s.doWith(s.incidentClient(), req, c.Type)
}

// pdSeverity is the PagerDuty severity of a message.
func pdSeverity(cfg map[string]string, m Message) string {
	if s := cfg[KeySeverity]; s != "" {
		return s
	}
	switch m.Type {
	case store.AlertFailure, store.AlertOffline:
		return "error"
	case "test":
		return "info"
	}
	return "warning"
}

// ogPriority is the Opsgenie priority of a message.
func ogPriority(cfg map[string]string, m Message) string {
	if p := cfg[KeyPriority]; p != "" {
		return p
	}
	switch m.Type {
	case store.AlertFailure, store.AlertOffline:
		return "P2"
	case "test":
		return "P5"
	}
	return "P3"
}

// incidentDetails are the custom details of an alert: what the message
// says of the job and the run, never the command or the output.
func incidentDetails(m Message) map[string]any {
	d := map[string]any{"event": m.Type, "message": truncate(m.Text, 4000)}
	add := func(k string, v any) {
		if v != "" && v != nil {
			d[k] = v
		}
	}
	add("host", m.Hostname)
	add("job", m.Job)
	add("job_type", m.JobType)
	add("schedule", m.Schedule)
	add("status", m.Status)
	if m.ExitCode != nil {
		d["exit_code"] = *m.ExitCode
	}
	add("url", m.URL)
	add("incident_url", m.IncidentURL)
	add("runbook_url", m.RunbookURL)
	return d
}

// IncidentRequest builds the request that takes action (trigger or
// resolve) on the alert of key in PagerDuty or Opsgenie.
func (s *Sender) IncidentRequest(ctx context.Context, typ string, cfg map[string]string, m Message, action, key string) (*http.Request, error) {
	var (
		target string
		body   []byte
		err    error
	)
	headers := map[string]string{}
	switch typ {
	case TypePagerDuty:
		base := s.PagerDutyAPI
		if base == "" {
			base = PagerDutyBase(cfg[KeyRegion])
		}
		target = base + "/v2/enqueue"
		ev := map[string]any{"routing_key": cfg[KeyRoutingKey], "event_action": action, "dedup_key": key}
		if action == ActionTrigger {
			source := m.Hostname
			if source == "" {
				source = "Croncrow"
			}
			payload := map[string]any{
				"summary": truncate(m.Title, 1024), "source": source, "severity": pdSeverity(cfg, m),
				"timestamp": m.Time.UTC().Format(time.RFC3339), "class": m.Type, "custom_details": incidentDetails(m),
			}
			if m.Job != "" {
				payload["component"] = m.Job
			}
			ev["payload"] = payload
			ev["client"] = "Croncrow"
			if link := firstOf(m.IncidentURL, m.URL); link != "" {
				ev["client_url"] = link
				ev["links"] = []map[string]string{{"href": link, "text": "Open in Croncrow"}}
			}
		}
		body, err = json.Marshal(ev)
	case TypeOpsgenie:
		base := s.OpsgenieAPI
		if base == "" {
			base = OpsgenieBase(cfg[KeyRegion])
		}
		headers["Authorization"] = "GenieKey " + cfg[KeyAPIKey]
		if action == ActionResolve {
			target = base + "/v2/alerts/" + url.PathEscape(key) + "/close?identifierType=alias"
			body, err = json.Marshal(map[string]string{"source": "Croncrow", "note": "Resolved in Croncrow"})
			break
		}
		target = base + "/v2/alerts"
		alert := map[string]any{
			"message": truncate(m.Title, 130), "alias": key, "description": truncate(m.Text, 15000),
			"priority": ogPriority(cfg, m), "source": "Croncrow", "tags": []string{"croncrow", m.Type}, "details": stringDetails(incidentDetails(m)),
		}
		if m.Hostname != "" {
			alert["entity"] = truncate(m.Hostname, 512)
		}
		body, err = json.Marshal(alert)
	default:
		return nil, fmt.Errorf("not an incident service: %q", typ)
	}
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Croncrow")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

// stringDetails turns details into the string map Opsgenie takes.
func stringDetails(d map[string]any) map[string]string {
	out := make(map[string]string, len(d))
	for k, v := range d {
		out[k] = truncate(fmt.Sprint(v), 1000)
	}
	return out
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
