package monitor

import (
	"context"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// digestCatchUp: a digest whose time passed while the server was stopped
// is still sent if the server comes back within this delay.
const digestCatchUp = 24 * time.Hour

// digestPeriod is what a digest covers, up to its sending time.
const digestPeriod = 7 * 24 * time.Hour

// DigestZone returns the time zone of the digest schedule.
func (s Settings) DigestZone() *time.Location {
	if s.DigestTimezone != "" {
		if loc, err := time.LoadLocation(s.DigestTimezone); err == nil {
			return loc
		}
	}
	return time.UTC
}

// DigestSlot returns the latest digest time at or before now.
func (s Settings) DigestSlot(now time.Time) time.Time {
	loc := s.DigestZone()
	n := now.In(loc)
	back := (int(n.Weekday()) - s.DigestWeekday + 7) % 7
	slot := time.Date(n.Year(), n.Month(), n.Day()-back, s.DigestHour, 0, 0, 0, loc)
	if slot.After(now) {
		slot = time.Date(n.Year(), n.Month(), n.Day()-back-7, s.DigestHour, 0, 0, 0, loc)
	}
	return slot
}

// NextDigest returns the next digest time after now.
func (s Settings) NextDigest(now time.Time) time.Time {
	slot := s.DigestSlot(now)
	return time.Date(slot.Year(), slot.Month(), slot.Day()+7, s.DigestHour, 0, 0, 0, slot.Location())
}

// LastDigest returns when the last digest was due and sent (zero: never).
func (m *Monitor) LastDigest(ctx context.Context) time.Time {
	n, err := strconv.ParseInt(m.Store.Setting(ctx, KeyDigestLastSent, ""), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// DigestChannels returns the enabled channels subscribed to the digest.
func (m *Monitor) DigestChannels(ctx context.Context) ([]store.Channel, error) {
	all, err := m.Store.Channels(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.Channel
	for _, c := range all {
		if c.Enabled && c.Wants(notify.EventDigest) {
			out = append(out, c)
		}
	}
	return out, nil
}

// Digest builds the digest of the 7 days before end.
func (m *Monitor) Digest(ctx context.Context, end time.Time) (notify.Message, error) {
	g, err := m.Store.WeekDigest(ctx, end.Add(-digestPeriod), end)
	if err != nil {
		return notify.Message{}, err
	}
	base := m.Settings(ctx).PublicURL
	link := ""
	if base != "" {
		link = base + "/"
	}
	return notify.DigestMessage(g, link, base), nil
}

// CheckDigest sends the weekly digest once its time has come, at most once
// per ISO week of the digest's time zone (even when its day changes): the
// slot is recorded before sending, so a restart never sends it twice.
// Nothing is recorded while no channel wants it.
func (m *Monitor) CheckDigest(ctx context.Context) {
	now := m.now()
	st := m.Settings(ctx)
	slot := st.DigestSlot(now)
	if now.Sub(slot) > digestCatchUp || sameWeek(m.LastDigest(ctx), slot, st.DigestZone()) {
		return
	}
	channels, err := m.DigestChannels(ctx)
	if err != nil || len(channels) == 0 {
		return
	}
	if err := m.Store.SetSetting(ctx, KeyDigestLastSent, strconv.FormatInt(slot.Unix(), 10)); err != nil {
		m.log().Error("digest", "err", err)
		return
	}
	msg, err := m.Digest(ctx, slot)
	if err != nil {
		m.log().Error("digest", "err", err)
		return
	}
	m.log().Info("weekly digest", "channels", len(channels))
	m.dispatch(ctx, msg, nil, nil)
}

// sameWeek reports whether a and b fall in the same ISO week in loc.
func sameWeek(a, b time.Time, loc *time.Location) bool {
	if a.IsZero() {
		return false
	}
	ay, aw := a.In(loc).ISOWeek()
	by, bw := b.In(loc).ISOWeek()
	return ay == by && aw == bw
}
