package monitor

import (
	"context"

	"github.com/achedon12/croncrow/internal/store"
)

// audience is who an alert may reach. The zero value is everyone, for
// messages about nothing in particular.
type audience struct {
	// team: the alert's team (nil: none).
	team *int64
	// see: the accounts that may see the team's jobs (nil: everyone).
	see map[int64]bool
	// owners: the accounts that answer for the alert's job, among see.
	owners map[int64]bool
	// fallback: who takes the owners' place when none of them can be
	// reached: the team's admins, else the server's.
	fallback map[int64]bool
}

func sameTeam(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// audienceOf works out the audience of an alert about a job, a host or
// a team.
func (m *Monitor) audienceOf(ctx context.Context, a *store.Alert) audience {
	team, err := m.Store.TeamOf(ctx, a.HostID, a.JobID)
	if err != nil {
		m.log().Error("team of an alert", "err", err)
	}
	if team == nil && a.HostID == nil && a.JobID == nil {
		// An alert about a team's objective.
		team = a.TeamID
	}
	if team == nil {
		return audience{}
	}
	aud := audience{team: team}
	if aud.see, err = m.Store.UsersWhoSee(ctx, *team); err != nil {
		m.log().Error("team members", "err", err)
		// Nobody but the channels rather than everyone.
		aud.see = map[int64]bool{}
		return aud
	}
	if a.JobID == nil {
		return aud
	}
	j, err := m.Store.JobByID(ctx, *a.JobID)
	if err != nil {
		return aud
	}
	owner, err := m.Store.OwnerOf(ctx, j)
	if err != nil || owner.IsZero() {
		return aud
	}
	ids, err := m.Store.OwnerUsers(ctx, owner)
	if err != nil {
		m.log().Error("owners", "err", err)
		return aud
	}
	aud.owners = map[int64]bool{}
	for _, id := range ids {
		if aud.see[id] {
			aud.owners[id] = true
		}
	}
	admins, err := m.Store.TeamAdmins(ctx, *team)
	if err != nil {
		m.log().Error("team admins", "err", err)
	}
	aud.fallback = map[int64]bool{}
	for _, id := range admins {
		aud.fallback[id] = true
	}
	if len(aud.fallback) == 0 {
		if all, err := m.Store.Users(ctx); err == nil {
			for _, u := range all {
				if u.IsAdmin() {
					aud.fallback[u.ID] = true
				}
			}
		}
	}
	return aud
}
