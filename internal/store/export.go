package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Export destinations (1.0.0): a Grafana Loki or a syslog collector that
// gets the finished runs, the incidents' events and the audit log (see
// internal/export). Only server administrators manage them.

// Export destination types.
const (
	ExportLoki   = "loki"
	ExportSyslog = "syslog"
)

// MaxExportDestinations bounds the destinations of a server.
const MaxExportDestinations = 20

// ErrExportNameTaken: another destination has this name.
var ErrExportNameTaken = errors.New("another export destination has this name")

// ErrTooManyExportDestinations: the server has MaxExportDestinations.
var ErrTooManyExportDestinations = errors.New("too many export destinations")

// ExportDestination is where events are sent, what is sent there, and how
// the delivery goes.
type ExportDestination struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	// Loki: the base or push URL, the tenant (X-Scope-OrgID), the
	// authentication ("", basic or bearer), its user name, and the sealed
	// password or token (bound to URL).
	URL      string `json:"url"`
	Tenant   string `json:"tenant"`
	Auth     string `json:"auth"`
	Username string `json:"username"`
	Secret   []byte `json:"-"`
	// Syslog: host:port, tcp, tls or udp, the collector's CA (PEM, empty:
	// the system's) and the name its certificate must hold (empty: the
	// host), and the facility (0 to 23).
	Address    string `json:"address"`
	Transport  string `json:"transport"`
	CAPEM      string `json:"ca_pem"`
	ServerName string `json:"server_name"`
	Facility   int    `json:"facility"`
	// Filters: event kinds, run statuses and tags (empty: all), and the
	// teams when TeamFilter is set.
	Kinds         []string `json:"kinds"`
	Statuses      []string `json:"statuses"`
	Tags          []string `json:"tags"`
	TeamFilter    bool     `json:"team_filter"`
	Teams         []int64  `json:"teams"`
	IncludeOutput bool     `json:"include_output"`
	// Delivery.
	Sent          int64      `json:"sent"`
	Dropped       int64      `json:"dropped"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastErrorAt   *time.Time `json:"last_error_at"`
	LastError     string     `json:"last_error"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

const exportCols = `id, name, type, enabled, url, tenant, auth, username, secret, address, transport, ca_pem, server_name, facility,
	kinds, statuses, tags, team_filter, include_output, sent, dropped, last_success_at, last_error_at, last_error, created_at, updated_at`

func splitList(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, ",") {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func scanExportDestination(sc interface{ Scan(...any) error }) (*ExportDestination, error) {
	var d ExportDestination
	var kinds, statuses, tags string
	var success, failure sql.NullInt64
	var created, updated int64
	if err := sc.Scan(&d.ID, &d.Name, &d.Type, &d.Enabled, &d.URL, &d.Tenant, &d.Auth, &d.Username, &d.Secret, &d.Address, &d.Transport,
		&d.CAPEM, &d.ServerName, &d.Facility, &kinds, &statuses, &tags, &d.TeamFilter, &d.IncludeOutput, &d.Sent, &d.Dropped,
		&success, &failure, &d.LastError, &created, &updated); err != nil {
		return nil, err
	}
	d.Kinds, d.Statuses, d.Tags = splitList(kinds), splitList(statuses), splitList(tags)
	d.LastSuccessAt, d.LastErrorAt = timePtr(success), timePtr(failure)
	d.CreatedAt, d.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	d.Teams = []int64{}
	return &d, nil
}

func (s *Store) exportTeams(ctx context.Context, list []*ExportDestination) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT destination_id, team_id FROM export_destination_teams ORDER BY team_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[int64]*ExportDestination{}
	for _, d := range list {
		byID[d.ID] = d
	}
	for rows.Next() {
		var id, team int64
		if err := rows.Scan(&id, &team); err != nil {
			return err
		}
		if d := byID[id]; d != nil {
			d.Teams = append(d.Teams, team)
		}
	}
	return rows.Err()
}

// ExportDestinations lists the destinations, by name.
func (s *Store) ExportDestinations(ctx context.Context) ([]ExportDestination, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+exportCols+` FROM export_destinations ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var list []*ExportDestination
	for rows.Next() {
		d, err := scanExportDestination(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.exportTeams(ctx, list); err != nil {
		return nil, err
	}
	out := make([]ExportDestination, 0, len(list))
	for _, d := range list {
		out = append(out, *d)
	}
	return out, nil
}

// ExportDestinationByID returns a destination.
func (s *Store) ExportDestinationByID(ctx context.Context, id int64) (*ExportDestination, error) {
	d, err := scanExportDestination(s.DB.QueryRowContext(ctx, `SELECT `+exportCols+` FROM export_destinations WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT team_id FROM export_destination_teams WHERE destination_id = ? ORDER BY team_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var team int64
		if err := rows.Scan(&team); err != nil {
			return nil, err
		}
		d.Teams = append(d.Teams, team)
	}
	return d, rows.Err()
}

func setExportTeams(ctx context.Context, tx *sql.Tx, d *ExportDestination) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM export_destination_teams WHERE destination_id = ?`, d.ID); err != nil {
		return err
	}
	if !d.TeamFilter {
		return nil
	}
	for _, team := range d.Teams {
		// A team deleted meanwhile is left out.
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO export_destination_teams (destination_id, team_id)
			SELECT ?, id FROM teams WHERE id = ?`, d.ID, team); err != nil {
			return err
		}
	}
	return nil
}

func exportArgs(d *ExportDestination) []any {
	return []any{d.Name, d.Type, d.Enabled, d.URL, d.Tenant, d.Auth, d.Username, d.Secret, d.Address, d.Transport, d.CAPEM, d.ServerName,
		d.Facility, strings.Join(d.Kinds, ","), strings.Join(d.Statuses, ","), strings.Join(d.Tags, ","), d.TeamFilter, d.IncludeOutput}
}

// CreateExportDestination saves a new destination (its ID is set).
func (s *Store) CreateExportDestination(ctx context.Context, d *ExportDestination, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM export_destinations`).Scan(&n); err != nil {
		return err
	}
	if n >= MaxExportDestinations {
		return ErrTooManyExportDestinations
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO export_destinations (name, type, enabled, url, tenant, auth, username, secret, address,
		transport, ca_pem, server_name, facility, kinds, statuses, tags, team_filter, include_output, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(exportArgs(d), now.Unix(), now.Unix())...)
	if nameTaken(err) {
		return ErrExportNameTaken
	}
	if err != nil {
		return err
	}
	d.ID, _ = res.LastInsertId()
	if err := setExportTeams(ctx, tx, d); err != nil {
		return err
	}
	d.CreatedAt, d.UpdatedAt = now.UTC().Truncate(time.Second), now.UTC().Truncate(time.Second)
	return tx.Commit()
}

// UpdateExportDestination saves a destination's settings (not its
// delivery counters).
func (s *Store) UpdateExportDestination(ctx context.Context, d *ExportDestination, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE export_destinations SET name = ?, type = ?, enabled = ?, url = ?, tenant = ?, auth = ?,
		username = ?, secret = ?, address = ?, transport = ?, ca_pem = ?, server_name = ?, facility = ?, kinds = ?, statuses = ?, tags = ?,
		team_filter = ?, include_output = ?, updated_at = ? WHERE id = ?`, append(exportArgs(d), now.Unix(), d.ID)...)
	if nameTaken(err) {
		return ErrExportNameTaken
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := setExportTeams(ctx, tx, d); err != nil {
		return err
	}
	d.UpdatedAt = now.UTC().Truncate(time.Second)
	return tx.Commit()
}

// DeleteExportDestination deletes a destination and its backlog.
func (s *Store) DeleteExportDestination(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM export_destinations WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RecordExportDelivery records how a delivery to a destination went:
// sent events (on success), or the error.
func (s *Store) RecordExportDelivery(ctx context.Context, id int64, sent int, deliveryErr string, now time.Time) error {
	if deliveryErr == "" {
		_, err := s.DB.ExecContext(ctx, `UPDATE export_destinations SET sent = sent + ?, last_success_at = ? WHERE id = ?`, sent, now.Unix(), id)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE export_destinations SET last_error = ?, last_error_at = ? WHERE id = ?`, cut(deliveryErr, 500), now.Unix(), id)
	return err
}

// AddExportDropped counts events of a destination dropped.
func (s *Store) AddExportDropped(ctx context.Context, id int64, n int) error {
	if n <= 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE export_destinations SET dropped = dropped + ? WHERE id = ?`, n, id)
	return err
}

// BacklogEvent is an event waiting in a destination's backlog.
type BacklogEvent struct {
	ID    int64
	Event []byte
}

// AppendExportBacklog adds events to a destination's backlog, then drops
// its oldest events past max; it returns how many were dropped (also
// added to the destination's counter).
func (s *Store) AppendExportBacklog(ctx context.Context, id int64, events [][]byte, max int) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, e := range events {
		if _, err := tx.ExecContext(ctx, `INSERT INTO export_backlog (destination_id, event) SELECT id, ? FROM export_destinations WHERE id = ?`,
			string(e), id); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM export_backlog WHERE destination_id = ? AND id NOT IN
		(SELECT id FROM export_backlog WHERE destination_id = ? ORDER BY id DESC LIMIT ?)`, id, id, max)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE export_destinations SET dropped = dropped + ? WHERE id = ?`, n, id); err != nil {
			return 0, err
		}
	}
	return int(n), tx.Commit()
}

// ExportBacklog returns the oldest events of a destination's backlog.
func (s *Store) ExportBacklog(ctx context.Context, id int64, limit int) ([]BacklogEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, event FROM export_backlog WHERE destination_id = ? ORDER BY id LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BacklogEvent
	for rows.Next() {
		var e BacklogEvent
		var body string
		if err := rows.Scan(&e.ID, &body); err != nil {
			return nil, err
		}
		e.Event = []byte(body)
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteExportBacklog removes the events of a destination's backlog up to
// id (included).
func (s *Store) DeleteExportBacklog(ctx context.Context, destinationID, upTo int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM export_backlog WHERE destination_id = ? AND id <= ?`, destinationID, upTo)
	return err
}

// ExportBacklogCount counts the events of a destination's backlog.
func (s *Store) ExportBacklogCount(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM export_backlog WHERE destination_id = ?`, id).Scan(&n)
	return n, err
}

// --- readers of the log tables ----------------------------------------------

// EventCursor returns where the reader name is in its log table; ok is
// false when it never read it.
func (s *Store) EventCursor(ctx context.Context, name string) (id int64, ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT last_id FROM event_cursors WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// SetEventCursor records where the reader name is.
func (s *Store) SetEventCursor(ctx context.Context, name string, id int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO event_cursors (name, last_id) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET last_id = excluded.last_id`, name, id)
	return err
}

// MaxAuditID is the id of the newest audit entry (0: none).
func (s *Store) MaxAuditID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM audit_log`).Scan(&id)
	return id, err
}

// AuditAfter returns the audit entries after id, oldest first, at most
// limit: with EventCursor and SetEventCursor, a reader follows the audit
// log from where it stopped.
func (s *Store) AuditAfter(ctx context.Context, after int64, limit int) ([]AuditEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, user_id, actor, action, target_type, target_id, target, details, ip, api_token
		FROM audit_log WHERE id > ? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		var user, target sql.NullInt64
		if err := rows.Scan(&e.ID, &at, &user, &e.Actor, &e.Action, &e.TargetType, &target, &e.Target, &e.Details, &e.IP, &e.APIToken); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.UserID, e.TargetID = int64Ptr(user), int64Ptr(target)
		out = append(out, e)
	}
	return out, rows.Err()
}

// MaxIncidentEventID is the id of the newest incident event (0: none).
func (s *Store) MaxIncidentEventID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM incident_events`).Scan(&id)
	return id, err
}

// IncidentTimelineEvent is an incident event with its incident (team and
// tags as they are now).
type IncidentTimelineEvent struct {
	Event    IncidentEvent
	Incident Incident
}

// IncidentEventsAfter returns the incident events after id, oldest first,
// at most limit.
func (s *Store) IncidentEventsAfter(ctx context.Context, after int64, limit int) ([]IncidentTimelineEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.incident_id, e.at, e.kind, e.run_id, e.user_id, e.actor, e.text, `+incidentCols+
		incidentFrom+` JOIN incident_events e ON e.incident_id = i.id WHERE e.id > ? ORDER BY e.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IncidentTimelineEvent
	for rows.Next() {
		var ev IncidentEvent
		var at int64
		var run, user sql.NullInt64
		inc, err := scanIncident(prefixScanner{rows, []any{&ev.ID, &ev.IncidentID, &at, &ev.Kind, &run, &user, &ev.Actor, &ev.Text}})
		if err != nil {
			return nil, err
		}
		ev.At = time.Unix(at, 0).UTC()
		ev.RunID, ev.UserID = int64Ptr(run), int64Ptr(user)
		out = append(out, IncidentTimelineEvent{Event: ev, Incident: *inc})
	}
	return out, rows.Err()
}

// prefixScanner scans columns into prefix before those its caller asks
// for.
type prefixScanner struct {
	sc     interface{ Scan(...any) error }
	prefix []any
}

func (p prefixScanner) Scan(dest ...any) error {
	return p.sc.Scan(append(append([]any{}, p.prefix...), dest...)...)
}
