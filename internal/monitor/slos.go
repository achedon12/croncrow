package monitor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// SLOInterval is how often the reliability objectives are checked.
const SLOInterval = 5 * time.Minute

// SLOBudgetHysteresis is how many points above its threshold the
// remaining budget must climb back before a raised budget alert recovers,
// and SLOBurnRecovery the share of its factor under which the burn rate
// over 24 hours must fall before a raised burn rate alert recovers: an
// objective hovering around a threshold does not alert at every check.
const (
	SLOBudgetHysteresis = 5.0
	SLOBurnRecovery     = 0.8
)

// Reasons of an objective's alert, in webhooks.
const (
	SLOReasonBudget   = "budget"
	SLOReasonBurnRate = "burn_rate"
)

// budgetLow reports whether an objective's budget alert should be raised:
// the least budget left among its objectives is at or below the
// threshold. It recovers when every one has more than SLOBudgetHysteresis
// points above the threshold left (or all of it). worst is the report
// with the least budget left.
func budgetLow(o *store.SLO) (low, recovered bool, worst *store.SLOReport) {
	if o.AlertBudgetPercent == nil {
		return false, true, nil
	}
	threshold := float64(*o.AlertBudgetPercent)
	recovered = true
	for _, r := range o.Reports() {
		if worst == nil || r.RemainingPercent < worst.RemainingPercent {
			worst = r
		}
		if r.RemainingPercent <= threshold {
			low = true
		}
		if r.RemainingPercent < 100 && r.RemainingPercent <= threshold+SLOBudgetHysteresis {
			recovered = false
		}
	}
	return low, recovered, worst
}

// burnHigh reports whether an objective's burn rate alert should be
// raised: one of its objectives burns its budget at least the factor
// times too fast over both the last hour and the last 24 hours. It
// recovers when every one burns less than SLOBurnRecovery times the
// factor over 24 hours.
func burnHigh(o *store.SLO) (high, recovered bool, worst *store.SLOReport) {
	if o.AlertBurnRate == nil {
		return false, true, nil
	}
	factor := *o.AlertBurnRate
	recovered = true
	for _, r := range o.Reports() {
		if worst == nil || r.BurnRate24h > worst.BurnRate24h {
			worst = r
		}
		if r.BurnRate1h >= factor && r.BurnRate24h >= factor {
			high = true
		}
		if r.BurnRate24h >= factor*SLOBurnRecovery {
			recovered = false
		}
	}
	return high, recovered, worst
}

// CheckSLOs works out where every reliability objective stands and raises
// its alerts: once when its budget runs low or burns too fast, once when
// it recovers. An objective on a job alerts like the job (its silences,
// owners and tags); one on a tag or a team, to that team's channels (a
// tag's: those whose filters take the tag).
func (m *Monitor) CheckSLOs(ctx context.Context) {
	list, err := m.Store.SLOs(ctx, store.AllTeams())
	if err != nil {
		m.log().Error("reliability objectives", "err", err)
		return
	}
	now := m.now()
	for i := range list {
		o := &list[i]
		if o.AlertBudgetPercent == nil && o.AlertBurnRate == nil && !o.BudgetAlerting && !o.BurnAlerting {
			continue
		}
		if err := m.Store.SLOReports(ctx, list[i:i+1], now); err != nil {
			m.log().Error("reliability objectives", "slo", o.ID, "err", err)
			continue
		}
		m.checkSLO(ctx, o)
	}
}

func (m *Monitor) checkSLO(ctx context.Context, o *store.SLO) {
	budget, burn := o.BudgetAlerting, o.BurnAlerting
	low, budgetBack, budgetWorst := budgetLow(o)
	high, burnBack, burnWorst := burnHigh(o)
	var raise, recover []string
	switch {
	case !budget && low:
		budget = true
		raise = append(raise, SLOReasonBudget)
	case budget && budgetBack:
		budget = false
		if o.AlertBudgetPercent != nil {
			recover = append(recover, SLOReasonBudget)
		}
	}
	switch {
	case !burn && high:
		burn = true
		raise = append(raise, SLOReasonBurnRate)
	case burn && burnBack:
		burn = false
		if o.AlertBurnRate != nil {
			recover = append(recover, SLOReasonBurnRate)
		}
	}
	if budget == o.BudgetAlerting && burn == o.BurnAlerting {
		return
	}
	// Recorded first: an alert is sent once, even if the store fails
	// afterwards.
	if err := m.Store.SetSLOAlerting(ctx, o.ID, budget, burn); err != nil {
		m.log().Error("reliability objectives", "slo", o.ID, "err", err)
		return
	}
	o.BudgetAlerting, o.BurnAlerting = budget, burn
	for _, reason := range raise {
		worst := budgetWorst
		if reason == SLOReasonBurnRate {
			worst = burnWorst
		}
		m.sloAlert(ctx, o, reason, worst, false)
	}
	for _, reason := range recover {
		worst := budgetWorst
		if reason == SLOReasonBurnRate {
			worst = burnWorst
		}
		m.sloAlert(ctx, o, reason, worst, true)
	}
}

// sloObjective names which of an objective's reports r is.
func sloObjective(o *store.SLO, r *store.SLOReport) string {
	if r != nil && r == o.Punctuality {
		return "punctuality"
	}
	return "success"
}

// sloAlert raises (or, resolved, records the recovery of) an objective's
// alert of a reason.
func (m *Monitor) sloAlert(ctx context.Context, o *store.SLO, reason string, worst *store.SLOReport, resolved bool) {
	if worst == nil {
		return
	}
	var title string
	switch {
	case reason == SLOReasonBudget && !resolved:
		title = fmt.Sprintf("Objective %q has %.0f%% of its error budget left", o.Name, worst.RemainingPercent)
	case reason == SLOReasonBudget:
		title = fmt.Sprintf("Objective %q: error budget back above %d%%", o.Name, *o.AlertBudgetPercent)
	case !resolved:
		title = fmt.Sprintf("Objective %q burns its error budget %s times too fast", o.Name, burnText(worst.BurnRate1h))
	default:
		title = fmt.Sprintf("Objective %q: burn rate back to normal", o.Name)
	}
	a := &store.Alert{Type: store.AlertSLO, Title: title, Message: sloText(o), SLOID: &o.ID, TeamID: &o.TeamID}
	if o.JobID != nil {
		a.JobID = o.JobID
		if o.Job != nil {
			a.Hostname = o.Job.Hostname
		}
	}
	if o.Target == store.SLOTargetTag {
		a.RouteTags = []string{o.Tag}
	}
	if resolved {
		now := m.now().UTC()
		a.ResolvedAt = &now
	}
	info := &notify.SLOInfo{ID: o.ID, Name: o.Name, Target: o.Target, Tag: o.Tag, TeamID: o.TeamID, WindowDays: o.WindowDays,
		Reason: reason, Objective: sloObjective(o, worst), ObjectivePercent: worst.Objective, SLI: worst.SLI,
		RemainingPercent: worst.RemainingPercent, BurnRate1h: worst.BurnRate1h, BurnRate24h: worst.BurnRate24h, Resolved: resolved}
	if reason == SLOReasonBudget {
		info.Threshold = float64(*o.AlertBudgetPercent)
	} else {
		info.Threshold = *o.AlertBurnRate
	}
	m.raiseWith(ctx, a, true, fmt.Sprintf("/slos/%d", o.ID), func(msg *notify.Message) { msg.SLO = info })
}

func burnText(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
}

// sloText describes where each objective stands, one line each.
func sloText(o *store.SLO) string {
	var lines []string
	for _, r := range o.Reports() {
		name := "Success rate"
		if r == o.Punctuality {
			name = "Punctuality"
		}
		sli := "no runs"
		if r.SLI != nil {
			sli = fmt.Sprintf("%.2f%%", *r.SLI)
		}
		lines = append(lines, fmt.Sprintf("%s: %s over %d days (objective %g%%), %.0f%% of the error budget left; burn rate %s× over the last hour, %s× over 24 hours.",
			name, sli, o.WindowDays, r.Objective, r.RemainingPercent, burnText(r.BurnRate1h), burnText(r.BurnRate24h)))
	}
	return strings.Join(lines, "\n")
}
