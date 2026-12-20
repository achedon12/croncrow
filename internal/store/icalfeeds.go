package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Limits of calendar subscriptions.
const (
	// MaxICalFeeds is the most feeds an account keeps.
	MaxICalFeeds = 10
	// ICalDefaultDays and ICalMaxDays: the days ahead a feed shows.
	ICalDefaultDays = 14
	ICalMaxDays     = 31
)

// ErrTooManyICalFeeds is a new feed past MaxICalFeeds.
var ErrTooManyICalFeeds = errors.New("too many calendar subscriptions")

// ICalFeed is an account's calendar subscription; its token is never
// stored, only its hash.
type ICalFeed struct {
	ID     int64
	UserID int64
	Name   string
	// Prefix: the token's first characters, to tell feeds apart.
	Prefix string
	// Filters: a team, a host, a tag (nil or "": none).
	TeamID *int64
	HostID *int64
	Tag    string
	// What the feed holds.
	Runs     bool
	Holidays bool
	Freezes  bool
	// Days: how far ahead it looks.
	Days          int
	CreatedAt     time.Time
	LastFetchedAt *time.Time
}

const icalFeedCols = `id, user_id, name, prefix, team_id, host_id, tag, runs, holidays, freezes, days, created_at, last_fetched_at`

func scanICalFeed(sc interface{ Scan(...any) error }) (*ICalFeed, error) {
	var f ICalFeed
	var team, host, fetched sql.NullInt64
	var created int64
	err := sc.Scan(&f.ID, &f.UserID, &f.Name, &f.Prefix, &team, &host, &f.Tag, &f.Runs, &f.Holidays, &f.Freezes, &f.Days, &created, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f.TeamID, f.HostID, f.LastFetchedAt = int64Ptr(team), int64Ptr(host), timePtr(fetched)
	f.CreatedAt = time.Unix(created, 0).UTC()
	return &f, nil
}

// CreateICalFeed stores a feed of f.UserID with its token's hash, unless
// the account already has MaxICalFeeds (ErrTooManyICalFeeds).
func (s *Store) CreateICalFeed(ctx context.Context, f ICalFeed, hash string) (*ICalFeed, error) {
	f.CreatedAt = time.Now().UTC().Truncate(time.Second)
	if f.Days == 0 {
		f.Days = ICalDefaultDays
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO ical_feeds (user_id, name, prefix, token_hash, team_id, host_id, tag, runs, holidays, freezes, days, created_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM ical_feeds WHERE user_id = ?) < ?`,
		f.UserID, f.Name, f.Prefix, hash, nullInt64(f.TeamID), nullInt64(f.HostID), f.Tag, f.Runs, f.Holidays, f.Freezes, f.Days, f.CreatedAt.Unix(),
		f.UserID, MaxICalFeeds)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTooManyICalFeeds
	}
	f.ID, _ = res.LastInsertId()
	f.LastFetchedAt = nil
	return &f, nil
}

// ICalFeeds lists an account's feeds, newest first.
func (s *Store) ICalFeeds(ctx context.Context, userID int64) ([]ICalFeed, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+icalFeedCols+` FROM ical_feeds WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ICalFeed{}
	for rows.Next() {
		f, err := scanICalFeed(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// ICalFeedByHash finds a feed by its token's hash, and records the fetch
// (at most once a minute, to keep fetches cheap).
func (s *Store) ICalFeedByHash(ctx context.Context, hash string, now time.Time) (*ICalFeed, error) {
	f, err := scanICalFeed(s.DB.QueryRowContext(ctx, `SELECT `+icalFeedCols+` FROM ical_feeds WHERE token_hash = ?`, hash))
	if err != nil {
		return nil, err
	}
	if f.LastFetchedAt == nil || now.Unix()-f.LastFetchedAt.Unix() >= 60 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE ical_feeds SET last_fetched_at = ? WHERE id = ?`, now.Unix(), f.ID); err != nil {
			return nil, err
		}
		t := now.UTC().Truncate(time.Second)
		f.LastFetchedAt = &t
	}
	return f, nil
}

// DeleteICalFeed revokes a feed of an account (ErrNotFound when the
// account has no such feed).
func (s *Store) DeleteICalFeed(ctx context.Context, userID, id int64) (*ICalFeed, error) {
	f, err := scanICalFeed(s.DB.QueryRowContext(ctx, `DELETE FROM ical_feeds WHERE id = ? AND user_id = ? RETURNING `+icalFeedCols, id, userID))
	if err != nil {
		return nil, err
	}
	return f, nil
}
