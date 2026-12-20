package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Alert severities, for personal notification preferences.
const (
	SeverityCritical = "critical" // failures, missed runs, hosts offline
	SeverityWarning  = "warning"  // runs too long, unusually slow or short, disks filling up, objectives at risk, runs during a freeze
	SeverityInfo     = "info"     // recoveries
)

// Severities lists them, most serious first.
var Severities = []string{SeverityCritical, SeverityWarning, SeverityInfo}

// SeverityOf is the severity of an alert type ("" for anything else, such
// as the weekly digest).
func SeverityOf(alertType string) string {
	switch alertType {
	case AlertFailure, AlertMissed, AlertOffline, AlertChain:
		return SeverityCritical
	case AlertDuration, AlertDiskSpace, AlertDurationAnomaly, AlertSLO, AlertFreeze:
		return SeverityWarning
	case AlertRecovered:
		return SeverityInfo
	}
	return ""
}

// NotifyPrefs are an account's personal notification preferences.
type NotifyPrefs struct {
	UserID int64 `json:"-"`
	// Email: alerts are also sent to the account's own email address.
	Email bool `json:"email"`
	// Tags: only alerts about jobs or hosts with one of these tags (empty:
	// all).
	Tags []string `json:"tags"`
	// Severities wanted, among Severities.
	Severities []string `json:"severities"`
	// Quiet hours, "HH:MM" in QuietTimezone (an IANA zone, UTC when
	// empty); none when start and end are equal. QuietCritical lets
	// critical alerts through them.
	QuietStart    string `json:"quiet_start"`
	QuietEnd      string `json:"quiet_end"`
	QuietTimezone string `json:"quiet_timezone"`
	QuietCritical bool   `json:"quiet_critical"`
	// Set: the account saved preferences (otherwise these are the
	// defaults).
	Set bool `json:"set"`
	// The account's email, for the personal route.
	Address string `json:"-"`
	// Verified: the address in the account is the one confirmed by a link
	// sent to it; personal email goes nowhere else.
	Verified bool `json:"email_verified"`
	// OwnerChannels: the channels that also get the alerts of the jobs the
	// account owns (on call), whatever their own filters.
	OwnerChannels []int64 `json:"owner_channels"`
}

// MaxOwnerChannels bounds NotifyPrefs.OwnerChannels.
const MaxOwnerChannels = 10

// SendsEmail reports whether personal email may go to p.Address: turned
// on and confirmed for that very address.
func (p NotifyPrefs) SendsEmail() bool {
	return p.Email && p.Verified && p.Address != ""
}

// DefaultNotifyPrefs are the preferences of an account that saved none.
func DefaultNotifyPrefs(userID int64) NotifyPrefs {
	return NotifyPrefs{UserID: userID, Tags: []string{}, Severities: append([]string(nil), Severities...), QuietCritical: true, OwnerChannels: []int64{}}
}

func scanPrefs(row interface{ Scan(...any) error }) (NotifyPrefs, error) {
	var p NotifyPrefs
	var tags, sev, verified, owner string
	err := row.Scan(&p.UserID, &p.Email, &verified, &tags, &sev, &p.QuietStart, &p.QuietEnd, &p.QuietTimezone, &p.QuietCritical, &p.Address, &owner)
	p.Tags, p.Severities, p.Set = splitNonEmpty(tags), splitNonEmpty(sev), true
	p.OwnerChannels = []int64{}
	for _, v := range splitNonEmpty(owner) {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			p.OwnerChannels = append(p.OwnerChannels, id)
		}
	}
	p.Verified = verified != "" && verified == strings.ToLower(p.Address)
	return p, err
}

func splitNonEmpty(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

const prefsCols = `p.user_id, p.email, p.email_verified, p.tags, p.severities, p.quiet_start, p.quiet_end, p.quiet_timezone, p.quiet_critical, u.email, p.owner_channels`

// NotifyPrefsOf returns an account's preferences, or the defaults.
func (s *Store) NotifyPrefsOf(ctx context.Context, userID int64) (NotifyPrefs, error) {
	p, err := scanPrefs(s.DB.QueryRowContext(ctx, `SELECT `+prefsCols+` FROM notification_prefs p JOIN users u ON u.id = p.user_id WHERE p.user_id = ?`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		p = DefaultNotifyPrefs(userID)
		err = s.DB.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, userID).Scan(&p.Address)
		if errors.Is(err, sql.ErrNoRows) {
			return p, ErrNotFound
		}
	}
	return p, err
}

// Confirmation links of personal email addresses, and their limits. The
// links sent stay counted for two days, whatever happens to the account's
// email meanwhile.
const (
	EmailVerificationTTL = 24 * time.Hour
	// Links sent to an account: at most 3 an hour and 10 a day.
	MaxEmailVerificationsPerHour = 3
	MaxEmailVerificationsPerDay  = 10
	// Links sent to one address, whatever the account: 3 a day.
	MaxEmailVerificationsPerAddress = 3
	// Email changes of an account: 5 a day.
	MaxEmailChangesPerDay = 5
)

// ErrTooMany: too many confirmation links or email changes lately.
var ErrTooMany = errors.New("too many requests")

// CreateEmailVerification records a confirmation link for an account's
// address (ErrTooMany past the limits above).
func (s *Store) CreateEmailVerification(ctx context.Context, hash string, userID int64, address string, now time.Time) error {
	address = strings.ToLower(address)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var hour, day, toAddress int
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(user_id = ? AND created_at > ?), 0),
		COALESCE(SUM(user_id = ?), 0),
		COALESCE(SUM(address = ?), 0)
		FROM email_verifications WHERE created_at > ? AND (user_id = ? OR address = ?)`,
		userID, now.Add(-time.Hour).Unix(), userID, address, now.Add(-24*time.Hour).Unix(), userID, address).Scan(&hour, &day, &toAddress); err != nil {
		return err
	}
	if hour >= MaxEmailVerificationsPerHour || day >= MaxEmailVerificationsPerDay || toAddress >= MaxEmailVerificationsPerAddress {
		return ErrTooMany
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM email_verifications WHERE created_at < ?`, now.Add(-48*time.Hour).Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO email_verifications (token_hash, user_id, address, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hash, userID, address, now.Unix(), now.Add(EmailVerificationTTL).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmEmailVerification spends a confirmation link, once and before it
// expires, and marks its address confirmed if it is still the account's
// email. It returns the account (ErrNotFound: unknown, used, expired, or
// the account's email changed since).
func (s *Store) ConfirmEmailVerification(ctx context.Context, hash string, now time.Time) (int64, string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = tx.Rollback() }()
	var userID int64
	var address string
	err = tx.QueryRowContext(ctx, `UPDATE email_verifications SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		RETURNING user_id, address`, now.Unix(), hash, now.Unix()).Scan(&userID, &address)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNotFound
	}
	if err != nil {
		return 0, "", err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO notification_prefs (user_id, email_verified, updated_at)
		SELECT id, ?, ? FROM users WHERE id = ? AND lower(email) = ?
		ON CONFLICT (user_id) DO UPDATE SET email_verified = excluded.email_verified, updated_at = excluded.updated_at`,
		address, now.Unix(), userID, address)
	if err != nil {
		return 0, "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// The link was spent: the account's email is another one now.
		if err := tx.Commit(); err != nil {
			return 0, "", err
		}
		return 0, "", ErrNotFound
	}
	return userID, address, tx.Commit()
}

// AllNotifyPrefs returns the saved preferences of every account that is
// not disabled: a disabled account is sent nothing.
func (s *Store) AllNotifyPrefs(ctx context.Context) ([]NotifyPrefs, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+prefsCols+` FROM notification_prefs p JOIN users u ON u.id = p.user_id
		WHERE u.disabled_at IS NULL ORDER BY p.user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotifyPrefs
	for rows.Next() {
		p, err := scanPrefs(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetNotifyPrefs saves an account's preferences (validated by the
// caller). The confirmed address is kept: only ConfirmEmailVerification
// sets it.
func (s *Store) SetNotifyPrefs(ctx context.Context, p NotifyPrefs) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO notification_prefs
		(user_id, email, tags, severities, quiet_start, quiet_end, quiet_timezone, quiet_critical, updated_at, owner_channels)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET email = excluded.email, tags = excluded.tags, severities = excluded.severities,
		quiet_start = excluded.quiet_start, quiet_end = excluded.quiet_end, quiet_timezone = excluded.quiet_timezone,
		quiet_critical = excluded.quiet_critical, updated_at = excluded.updated_at, owner_channels = excluded.owner_channels`,
		p.UserID, p.Email, strings.Join(p.Tags, ","), strings.Join(p.Severities, ","), p.QuietStart, p.QuietEnd, p.QuietTimezone,
		p.QuietCritical, time.Now().Unix(), joinIDs(p.OwnerChannels))
	return err
}

// Wants reports whether an alert of type typ about something with tags
// reaches this account at now.
func (p NotifyPrefs) Wants(typ string, tags []string, now time.Time) bool {
	return p.wants(typ, tags, now, false)
}

// WantsOwned is Wants for an alert about a job the account owns: its tag
// filter does not apply, its severities and quiet hours do.
func (p NotifyPrefs) WantsOwned(typ string, now time.Time) bool {
	return p.wants(typ, nil, now, true)
}

func (p NotifyPrefs) wants(typ string, tags []string, now time.Time, owned bool) bool {
	sev := SeverityOf(typ)
	if sev == "" || !contains(p.Severities, sev) {
		return false
	}
	if len(p.Tags) > 0 && !owned {
		match := false
		for _, t := range tags {
			if contains(p.Tags, t) {
				match = true
				break
			}
		}
		if !match {
			return false
		}
	}
	if p.Quiet(now) && !(p.QuietCritical && sev == SeverityCritical) {
		return false
	}
	return true
}

// Quiet reports whether now falls in the quiet hours.
func (p NotifyPrefs) Quiet(now time.Time) bool {
	start, ok1 := minuteOfDay(p.QuietStart)
	end, ok2 := minuteOfDay(p.QuietEnd)
	if !ok1 || !ok2 || start == end {
		return false
	}
	loc := time.UTC
	if p.QuietTimezone != "" {
		if l, err := time.LoadLocation(p.QuietTimezone); err == nil {
			loc = l
		}
	}
	t := now.In(loc)
	m := t.Hour()*60 + t.Minute()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end // over midnight
}

// minuteOfDay reads "HH:MM".
func minuteOfDay(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// ValidQuietTime reports whether s is "" or "HH:MM".
func ValidQuietTime(s string) bool {
	if s == "" {
		return true
	}
	_, ok := minuteOfDay(s)
	return ok
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}
