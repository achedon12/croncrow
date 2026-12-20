package store

import (
	"strconv"
	"testing"
	"time"
)

// TestAckLinkBatches checks the links of a notification: one works, once,
// and spends the others; another notification's links stay usable; the
// links of an incident are bounded; expired ones do nothing.
func TestAckLinkBatches(t *testing.T) {
	s := newStore(t)
	_, job, _ := runbookJobs(t, s)
	now := time.Now().UTC().Truncate(time.Second)
	inc, _, err := s.RecordIncidentProblem(ctx, job, EventFailure, nil, "backup on db-1", now)
	if err != nil {
		t.Fatal(err)
	}
	set := func(prefix string) []AckLink {
		var out []AckLink
		for _, a := range LinkActions {
			out = append(out, AckLink{Hash: prefix + a, Action: a})
		}
		return out
	}
	channel := int64(7)
	if err := s.CreateAckLinks(ctx, inc.ID, &channel, "Ops", "b1", set("a-"), now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAckLinks(ctx, inc.ID, nil, "Mail", "b2", set("b-"), now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	tok, err := s.UseAckToken(ctx, "a-"+LinkSnooze4h, now)
	if err != nil || tok.Action != LinkSnooze4h || tok.ChannelID == nil || *tok.ChannelID != 7 || tok.IncidentID != inc.ID {
		t.Fatalf("used = %+v %v", tok, err)
	}
	if _, err := s.UseAckToken(ctx, "a-"+LinkSnooze4h, now); err != ErrNotFound {
		t.Fatalf("used twice: %v", err)
	}
	for _, a := range []string{LinkAck, LinkSnooze1h, LinkSnooze24h} {
		if _, err := s.UseAckToken(ctx, "a-"+a, now); err != ErrNotFound {
			t.Fatalf("sibling %s used: %v", a, err)
		}
		if tok, err := s.AckTokenByHash(ctx, "a-"+a, now); err != nil || !tok.Used || !tok.SiblingUsed {
			t.Fatalf("sibling %s = %+v %v", a, tok, err)
		}
	}
	if tok, err := s.AckTokenByHash(ctx, "a-"+LinkSnooze4h, now); err != nil || !tok.Used || tok.SiblingUsed {
		t.Fatalf("used link = %+v %v", tok, err)
	}
	// The other notification's links are untouched.
	if tok, err := s.UseAckToken(ctx, "b-"+LinkAck, now); err != nil || tok.ChannelID != nil || tok.ChannelName != "Mail" {
		t.Fatalf("other notification = %+v %v", tok, err)
	}
	// Expired: nothing.
	if _, err := s.UseAckToken(ctx, "b-"+LinkSnooze1h, now.Add(2*time.Hour)); err != ErrNotFound {
		t.Fatalf("expired link used: %v", err)
	}
	// Bounded per incident: a whole notification or nothing.
	for i := 2; i < maxAckTokensPerIncident/len(LinkActions); i++ {
		if err := s.CreateAckLinks(ctx, inc.ID, nil, "Mail", "n"+strconv.Itoa(i), set(strconv.Itoa(i)+"-"), now, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateAckLinks(ctx, inc.ID, nil, "Mail", "full", set("full-"), now, now.Add(time.Hour)); err != ErrConflict {
		t.Fatalf("past the bound: %v", err)
	}
	if _, err := s.AckTokenByHash(ctx, "full-"+LinkAck, now); err != ErrNotFound {
		t.Fatalf("a link past the bound was stored: %v", err)
	}
}

// TestSnoozeIncident checks a snooze makes one silence of the incident's
// job, noted in its timeline, and a resolved incident is not snoozed.
func TestSnoozeIncident(t *testing.T) {
	s := newStore(t)
	_, job, other := runbookJobs(t, s)
	now := time.Now().UTC().Truncate(time.Second)
	inc, _, err := s.RecordIncidentProblem(ctx, job, EventFailure, nil, "backup on db-1", now)
	if err != nil {
		t.Fatal(err)
	}
	si, err := s.SnoozeIncident(ctx, inc.ID, 4*time.Hour, "link:Ops", "snoozed for 4h", 200, now)
	if err != nil || si.JobID == nil || *si.JobID != job.ID || !si.EndsAt.Equal(now.Add(4*time.Hour)) {
		t.Fatalf("snooze = %+v %v", si, err)
	}
	if on, err := s.Silenced(ctx, &job.HostID, &job.ID, now.Add(time.Hour)); err != nil || !on {
		t.Fatalf("job not silenced: %v %v", on, err)
	}
	if on, err := s.Silenced(ctx, &other.HostID, &other.ID, now.Add(time.Hour)); err != nil || on {
		t.Fatalf("another job silenced: %v %v", on, err)
	}
	events, err := s.IncidentEvents(ctx, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Kind != EventSnoozed || last.Actor != "link:Ops" || last.Text != "until "+now.Add(4*time.Hour).Format(time.RFC3339) {
		t.Fatalf("timeline = %+v", events)
	}
	if got, err := s.IncidentByID(ctx, inc.ID); err != nil || got.Status != IncidentOpen {
		t.Fatalf("incident = %+v %v", got, err)
	}
	// The bound of silences.
	if _, err := s.SnoozeIncident(ctx, inc.ID, time.Hour, "link:Ops", "x", 1, now); err != ErrTooManySilences {
		t.Fatalf("past the bound: %v", err)
	}
	if _, err := s.SnoozeIncident(ctx, 999, time.Hour, "link:Ops", "x", 200, now); err != ErrNotFound {
		t.Fatalf("no incident: %v", err)
	}
	if err := s.ResolveIncident(ctx, inc.ID, nil, "ops", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SnoozeIncident(ctx, inc.ID, time.Hour, "link:Ops", "x", 200, now); err != ErrConflict {
		t.Fatalf("resolved incident snoozed: %v", err)
	}
}
