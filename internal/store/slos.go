package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// Reliability objectives (0.9.0), or SLOs: a success-rate and/or a
// punctuality objective for a job, the jobs carrying a tag or the jobs of
// a team, over a rolling window.
//
// Success rate: the finished scheduled runs (succeeded or failed) and the
// missed ones are the events, the successful ones the good events, as in
// the reliability reports. Punctuality: the runs
// expected are the events (every scheduled run that started, and every
// missed run), those that started on time the good ones: a run that does
// not start within its grace period is recorded as missed, and stays so
// even when it starts later. Manual runs, runs still going or whose
// outcome is unknown (for the success rate) and the runs of removed jobs
// are left out. Silences do not change what happened: their runs count,
// as in the reports.
const (
	SLOTargetJob  = "job"
	SLOTargetTag  = "tag"
	SLOTargetTeam = "team"
)

// SLO statuses, from the remaining error budget.
const (
	SLOHealthy   = "healthy"
	SLOAtRisk    = "at_risk"   // less than SLOAtRiskPercent of the budget left, or an alert raised
	SLOExhausted = "exhausted" // no budget left
)

// Limits and constants of the objectives.
const (
	MaxSLOs           = 500
	MaxSLONameLen     = 100
	MaxSLODescLen     = 1000
	SLOObjectiveMin   = 50.0
	SLOObjectiveMax   = 100.0
	SLOBurnRateMin    = 1.0
	SLOBurnRateMax    = 1000.0
	SLOBudgetAlertMax = 99
	// SLOAtRiskPercent: an objective with less of its budget left is at
	// risk.
	SLOAtRiskPercent = 25.0
	// SLOMaxRatio caps the consumed budget (percent) and the burn rates,
	// which are infinite for a 100 % objective that saw a bad event.
	SLOMaxRatio = 1000.0
	// The windows of the burn rates: the fast one tells the budget is
	// burning now, the slow one that it is not a blip. An alert needs
	// both over the factor.
	SLOFastWindow = time.Hour
	SLOSlowWindow = 24 * time.Hour
)

// SLOWindows are the windows an objective may have, in days.
var SLOWindows = []int{7, 30, 90}

// ValidSLOWindow reports whether days is one of SLOWindows.
func ValidSLOWindow(days int) bool {
	for _, d := range SLOWindows {
		if d == days {
			return true
		}
	}
	return false
}

// SLOJob is the job of an objective on a job, for display.
type SLOJob struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Hostname string `json:"hostname"`
	HostID   int64  `json:"host_id"`
}

// SLOReport is where one objective stands over the window.
type SLOReport struct {
	// Objective: the percentage of good events aimed at (99.5).
	Objective float64 `json:"objective"`
	Good      int     `json:"good"`
	Total     int     `json:"total"`
	Bad       int     `json:"bad"`
	// SLI: the percentage of good events (nil without events).
	SLI *float64 `json:"sli"`
	// AllowedFailures is the error budget: (1 - objective) × total.
	AllowedFailures float64 `json:"allowed_failures"`
	// ConsumedPercent: bad events over the budget (at most SLOMaxRatio);
	// RemainingPercent: what is left of it, 0 to 100.
	ConsumedPercent  float64 `json:"consumed_percent"`
	RemainingPercent float64 `json:"remaining_percent"`
	// Burn rates: the share of bad events over the last hour and the last
	// 24 hours, over the share the objective allows. 1 spends the budget
	// exactly over the window; 0 without events in it.
	BurnRate1h  float64 `json:"burn_rate_1h"`
	BurnRate24h float64 `json:"burn_rate_24h"`
	Status      string  `json:"status"`
}

// SLOCounts are good and total events.
type SLOCounts struct {
	Good, Total int
}

// round rounds to some decimals, to keep the JSON readable.
func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// BurnRate is the share of bad events over the share an objective
// (percent) allows; 0 without events, at most SLOMaxRatio.
func BurnRate(objective float64, c SLOCounts) float64 {
	if c.Total <= 0 {
		return 0
	}
	bad := float64(c.Total - c.Good)
	if bad <= 0 {
		return 0
	}
	allowed := (100 - objective) / 100
	if allowed <= 0 {
		return SLOMaxRatio
	}
	return round(math.Min(bad/float64(c.Total)/allowed, SLOMaxRatio), 2)
}

// ComputeSLOReport works out where an objective (percent) stands from the
// events of its window and of the burn rate windows.
func ComputeSLOReport(objective float64, window, fast, slow SLOCounts) SLOReport {
	r := SLOReport{Objective: objective, Good: window.Good, Total: window.Total, Bad: window.Total - window.Good}
	if r.Total > 0 {
		sli := round(float64(r.Good)/float64(r.Total)*100, 3)
		r.SLI = &sli
	}
	r.AllowedFailures = round((100-objective)/100*float64(r.Total), 3)
	switch {
	case r.Bad <= 0:
		r.ConsumedPercent = 0
	case r.AllowedFailures <= 0:
		r.ConsumedPercent = SLOMaxRatio
	default:
		r.ConsumedPercent = round(math.Min(float64(r.Bad)/((100-objective)/100*float64(r.Total))*100, SLOMaxRatio), 1)
	}
	r.RemainingPercent = round(math.Max(0, 100-r.ConsumedPercent), 1)
	r.BurnRate1h, r.BurnRate24h = BurnRate(objective, fast), BurnRate(objective, slow)
	r.Status = reportStatus(r, false)
	return r
}

func reportStatus(r SLOReport, alerting bool) string {
	switch {
	case r.Bad > 0 && r.RemainingPercent <= 0:
		return SLOExhausted
	case r.RemainingPercent < SLOAtRiskPercent || alerting:
		return SLOAtRisk
	}
	return SLOHealthy
}

func statusRank(s string) int {
	switch s {
	case SLOAtRisk:
		return 1
	case SLOExhausted:
		return 2
	}
	return 0
}

// SLO is a reliability objective, and where it stands (set by
// SLOReports).
type SLO struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Target      string `json:"target"`
	JobID       *int64 `json:"job_id"`
	Tag         string `json:"tag"`
	// TeamID: the team the objective belongs to (a job's objective, its
	// job's), and the team whose jobs it covers.
	TeamID               int64     `json:"team_id"`
	Job                  *SLOJob   `json:"job"`
	WindowDays           int       `json:"window_days"`
	SuccessObjective     *float64  `json:"success_objective"`
	PunctualityObjective *float64  `json:"punctuality_objective"`
	AlertBudgetPercent   *int      `json:"alert_budget_percent"`
	AlertBurnRate        *float64  `json:"alert_burn_rate"`
	BudgetAlerting       bool      `json:"budget_alerting"`
	BurnAlerting         bool      `json:"burn_alerting"`
	CreatedBy            string    `json:"created_by"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
	// Jobs: how many jobs (not removed) it covers.
	Jobs        int        `json:"jobs"`
	Success     *SLOReport `json:"success"`
	Punctuality *SLOReport `json:"punctuality"`
	Status      string     `json:"status"`
}

// Reports returns the objective's reports that are set.
func (o *SLO) Reports() []*SLOReport {
	var out []*SLOReport
	for _, r := range []*SLOReport{o.Success, o.Punctuality} {
		if r != nil {
			out = append(out, r)
		}
	}
	return out
}

// sloTeam is the SQL expression of an objective's team (slos s LEFT JOIN
// jobs j LEFT JOIN hosts h).
const sloTeam = `COALESCE(s.team_id, j.team_id, h.team_id)`

const sloCols = `s.id, s.name, s.description, s.target, s.job_id, s.tag, COALESCE(` + sloTeam + `, 0),
	COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''), COALESCE(h.hostname, ''), COALESCE(j.host_id, 0),
	s.window_days, s.success_objective, s.punctuality_objective, s.alert_budget_percent, s.alert_burn_rate,
	s.budget_alerting, s.burn_alerting, COALESCE(u.email, ''), s.created_at, s.updated_at`

const sloFrom = ` FROM slos s LEFT JOIN jobs j ON j.id = s.job_id LEFT JOIN hosts h ON h.id = j.host_id LEFT JOIN users u ON u.id = s.created_by`

func scanSLO(sc interface{ Scan(...any) error }) (*SLO, error) {
	var o SLO
	var job, budget sql.NullInt64
	var success, punctual, burn sql.NullFloat64
	var j Job
	var hostID int64
	var created, updated int64
	if err := sc.Scan(&o.ID, &o.Name, &o.Description, &o.Target, &job, &o.Tag, &o.TeamID,
		&j.Type, &j.Command, &j.Unit, &j.Description, &j.Hostname, &hostID,
		&o.WindowDays, &success, &punctual, &budget, &burn,
		&o.BudgetAlerting, &o.BurnAlerting, &o.CreatedBy, &created, &updated); err != nil {
		return nil, err
	}
	o.JobID = int64Ptr(job)
	if o.JobID != nil {
		o.Job = &SLOJob{ID: *o.JobID, Label: j.Label(), Hostname: j.Hostname, HostID: hostID}
	}
	o.SuccessObjective, o.PunctualityObjective, o.AlertBurnRate = floatPtr(success), floatPtr(punctual), floatPtr(burn)
	if budget.Valid {
		v := int(budget.Int64)
		o.AlertBudgetPercent = &v
	}
	o.CreatedAt, o.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	o.Status = SLOHealthy
	return &o, nil
}

func floatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func (s *Store) querySLOs(ctx context.Context, q string, args ...any) ([]SLO, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SLO{}
	for rows.Next() {
		o, err := scanSLO(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// SLOs lists the objectives of the teams a scope sees, by name.
func (s *Store) SLOs(ctx context.Context, sc Scope) ([]SLO, error) {
	cond, args := sc.where(sloTeam)
	return s.querySLOs(ctx, `SELECT `+sloCols+sloFrom+` WHERE 1 = 1`+cond+` ORDER BY s.name COLLATE NOCASE, s.id`, args...)
}

// SLOsForJob lists the objectives, among those a scope sees, that cover a
// job: on the job itself, on one of its tags (or its host's) in its team,
// or on its team.
func (s *Store) SLOsForJob(ctx context.Context, job *Job, sc Scope) ([]SLO, error) {
	cond, args := sc.where(sloTeam)
	q := `SELECT ` + sloCols + sloFrom + ` WHERE (s.job_id = ? OR s.target = 'team' AND s.team_id = ?
		OR s.target = 'tag' AND s.team_id = ? AND (EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = ? AND t.tag = s.tag)
			OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = ? AND t.tag = s.tag)))` + cond + ` ORDER BY s.name COLLATE NOCASE, s.id`
	return s.querySLOs(ctx, q, append([]any{job.ID, job.TeamID, job.TeamID, job.ID, job.HostID}, args...)...)
}

// SLOByID returns an objective.
func (s *Store) SLOByID(ctx context.Context, id int64) (*SLO, error) {
	o, err := scanSLO(s.DB.QueryRowContext(ctx, `SELECT `+sloCols+sloFrom+` WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return o, err
}

// SLOInput is a new objective, or the new values of one. TeamID is the
// team of a tag or team objective (ignored for a job's).
type SLOInput struct {
	Name                 string
	Description          string
	Target               string
	JobID                int64
	Tag                  string
	TeamID               int64
	WindowDays           int
	SuccessObjective     *float64
	PunctualityObjective *float64
	AlertBudgetPercent   *int
	AlertBurnRate        *float64
	CreatedBy            *int64
}

// columns returns job_id, tag and team_id of the input's target.
func (in *SLOInput) columns() (any, string, any) {
	switch in.Target {
	case SLOTargetJob:
		return in.JobID, "", nil
	case SLOTargetTag:
		return nil, in.Tag, in.TeamID
	}
	return nil, "", in.TeamID
}

func nullFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// CreateSLO adds an objective (ErrTooMany past MaxSLOs).
func (s *Store) CreateSLO(ctx context.Context, in SLOInput) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM slos`).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxSLOs {
		return 0, ErrTooMany
	}
	job, tag, team := in.columns()
	now := time.Now().Unix()
	res, err := tx.ExecContext(ctx, `INSERT INTO slos (name, description, target, job_id, tag, team_id, window_days, success_objective, punctuality_objective,
		alert_budget_percent, alert_burn_rate, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.Description, in.Target, job, tag, team, in.WindowDays, nullFloat(in.SuccessObjective), nullFloat(in.PunctualityObjective),
		nullInt(in.AlertBudgetPercent), nullFloat(in.AlertBurnRate), in.CreatedBy, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, tx.Commit()
}

// UpdateSLO changes an objective. An alert turned off, or whose target or
// objectives changed, is no longer raised: the next check starts afresh.
// Its open alerts are resolved when none stays raised.
func (s *Store) UpdateSLO(ctx context.Context, id int64, in SLOInput) error {
	job, tag, team := in.columns()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE slos SET
		budget_alerting = budget_alerting AND ? IS NOT NULL AND target = ? AND job_id IS ? AND tag = ? AND team_id IS ?
			AND success_objective IS ? AND punctuality_objective IS ? AND window_days = ?,
		burn_alerting = burn_alerting AND ? IS NOT NULL AND target = ? AND job_id IS ? AND tag = ? AND team_id IS ?
			AND success_objective IS ? AND punctuality_objective IS ? AND window_days = ?,
		name = ?, description = ?, target = ?, job_id = ?, tag = ?, team_id = ?, window_days = ?, success_objective = ?,
		punctuality_objective = ?, alert_budget_percent = ?, alert_burn_rate = ?, updated_at = ? WHERE id = ?`,
		nullInt(in.AlertBudgetPercent), in.Target, job, tag, team, nullFloat(in.SuccessObjective), nullFloat(in.PunctualityObjective), in.WindowDays,
		nullFloat(in.AlertBurnRate), in.Target, job, tag, team, nullFloat(in.SuccessObjective), nullFloat(in.PunctualityObjective), in.WindowDays,
		in.Name, in.Description, in.Target, job, tag, team, in.WindowDays, nullFloat(in.SuccessObjective),
		nullFloat(in.PunctualityObjective), nullInt(in.AlertBudgetPercent), nullFloat(in.AlertBurnRate), time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE slo_id = ? AND resolved_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM slos WHERE id = ? AND (budget_alerting OR burn_alerting))`, time.Now().Unix(), id, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteSLO deletes an objective; its open alerts are resolved.
func (s *Store) DeleteSLO(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE slo_id = ? AND resolved_at IS NULL`, time.Now().Unix(), id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM slos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SetSLOAlerting records whether an objective's budget and burn rate
// alerts are raised. When neither is, its open alerts are resolved.
func (s *Store) SetSLOAlerting(ctx context.Context, id int64, budget, burn bool) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE slos SET budget_alerting = ?, burn_alerting = ? WHERE id = ?`, b2i(budget), b2i(burn), id); err != nil {
		return err
	}
	if budget || burn {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE slo_id = ? AND resolved_at IS NULL`, time.Now().Unix(), id)
	return err
}

// sloJobs returns the SQL condition, on jobs j JOIN hosts h, of the jobs
// (not removed) an objective covers, and its arguments.
func sloJobs(o *SLO) (string, []any) {
	switch o.Target {
	case SLOTargetJob:
		var id int64
		if o.JobID != nil {
			id = *o.JobID
		}
		return `j.removed_at IS NULL AND j.id = ?`, []any{id}
	case SLOTargetTag:
		return `j.removed_at IS NULL AND ` + jobTeam + ` = ?` + taggedJob, []any{o.TeamID, o.Tag, o.Tag}
	}
	return `j.removed_at IS NULL AND ` + jobTeam + ` = ?`, []any{o.TeamID}
}

// sloSums are, for runs r, the good and total events of the success rate
// and of the punctuality, among the runs started at or after the
// argument (one per sum).
const sloSums = `COALESCE(SUM(r.status = 'success' AND r.started_at >= ?), 0),
	COALESCE(SUM(r.status IN ('success', 'failed', 'missed') AND r.started_at >= ?), 0),
	COALESCE(SUM(r.status != 'missed' AND r.started_at >= ?), 0),
	COALESCE(SUM(r.started_at >= ?), 0)`

// SLOReports works out where each objective stands at now: one query per
// objective over the runs of its window, through the index of runs by
// job and start.
func (s *Store) SLOReports(ctx context.Context, list []SLO, now time.Time) error {
	for i := range list {
		if err := s.sloReport(ctx, &list[i], now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sloReport(ctx context.Context, o *SLO, now time.Time) error {
	cond, args := sloJobs(o)
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE `+cond, args...).Scan(&o.Jobs); err != nil {
		return err
	}
	from := now.Add(-time.Duration(o.WindowDays) * 24 * time.Hour).Unix()
	fast, slow := now.Add(-SLOFastWindow).Unix(), now.Add(-SLOSlowWindow).Unix()
	q := `SELECT ` + sloSums + `, ` + sloSums + `, ` + sloSums + ` FROM runs r
		WHERE r.manual = 0 AND r.started_at >= ? AND r.started_at <= ?
		AND r.job_id IN (SELECT j.id FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE ` + cond + `)`
	qargs := []any{from, from, from, from, slow, slow, slow, slow, fast, fast, fast, fast, from, now.Unix()}
	var w, sl, f [4]int
	if err := s.DB.QueryRowContext(ctx, q, append(qargs, args...)...).Scan(&w[0], &w[1], &w[2], &w[3], &sl[0], &sl[1], &sl[2], &sl[3], &f[0], &f[1], &f[2], &f[3]); err != nil {
		return err
	}
	o.Success, o.Punctuality = nil, nil
	if o.SuccessObjective != nil {
		r := ComputeSLOReport(*o.SuccessObjective, SLOCounts{w[0], w[1]}, SLOCounts{f[0], f[1]}, SLOCounts{sl[0], sl[1]})
		o.Success = &r
	}
	if o.PunctualityObjective != nil {
		r := ComputeSLOReport(*o.PunctualityObjective, SLOCounts{w[2], w[3]}, SLOCounts{f[2], f[3]}, SLOCounts{sl[2], sl[3]})
		o.Punctuality = &r
	}
	alerting := o.BudgetAlerting || o.BurnAlerting
	o.Status = SLOHealthy
	for _, r := range o.Reports() {
		r.Status = reportStatus(*r, alerting)
		if statusRank(r.Status) > statusRank(o.Status) {
			o.Status = r.Status
		}
	}
	return nil
}

// SLOHistoryPoint is one UTC day of an objective's window: its events,
// and the budget left (percent) counting the events from the start of
// the window to the end of that day (nil: no such objective).
type SLOHistoryPoint struct {
	Day                         time.Time `json:"day"`
	SuccessGood                 int       `json:"success_good"`
	SuccessTotal                int       `json:"success_total"`
	PunctualGood                int       `json:"punctual_good"`
	PunctualTotal               int       `json:"punctual_total"`
	SuccessRemainingPercent     *float64  `json:"success_remaining_percent"`
	PunctualityRemainingPercent *float64  `json:"punctuality_remaining_percent"`
}

// SLOHistory returns the days of an objective's window, ending today
// (UTC), oldest first: at most 90 rows, whatever the number of runs.
func (s *Store) SLOHistory(ctx context.Context, o *SLO, now time.Time) ([]SLOHistoryPoint, error) {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from := today.AddDate(0, 0, -(o.WindowDays - 1))
	out := make([]SLOHistoryPoint, o.WindowDays)
	for i := range out {
		out[i].Day = from.AddDate(0, 0, i)
	}
	cond, args := sloJobs(o)
	rows, err := s.DB.QueryContext(ctx, `SELECT (r.started_at - ?) / 86400,
		COALESCE(SUM(r.status = 'success'), 0), COALESCE(SUM(r.status IN ('success', 'failed', 'missed')), 0),
		COALESCE(SUM(r.status != 'missed'), 0), COUNT(*)
		FROM runs r WHERE r.manual = 0 AND r.started_at >= ? AND r.started_at <= ?
		AND r.job_id IN (SELECT j.id FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE `+cond+`) GROUP BY 1`,
		append([]any{from.Unix(), from.Unix(), now.Unix()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d int
		var p SLOHistoryPoint
		if err := rows.Scan(&d, &p.SuccessGood, &p.SuccessTotal, &p.PunctualGood, &p.PunctualTotal); err != nil {
			return nil, err
		}
		if d < 0 || d >= len(out) {
			continue
		}
		out[d].SuccessGood, out[d].SuccessTotal, out[d].PunctualGood, out[d].PunctualTotal = p.SuccessGood, p.SuccessTotal, p.PunctualGood, p.PunctualTotal
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var success, punctual SLOCounts
	for i := range out {
		success.Good += out[i].SuccessGood
		success.Total += out[i].SuccessTotal
		punctual.Good += out[i].PunctualGood
		punctual.Total += out[i].PunctualTotal
		if o.SuccessObjective != nil {
			v := ComputeSLOReport(*o.SuccessObjective, success, SLOCounts{}, SLOCounts{}).RemainingPercent
			out[i].SuccessRemainingPercent = &v
		}
		if o.PunctualityObjective != nil {
			v := ComputeSLOReport(*o.PunctualityObjective, punctual, SLOCounts{}, SLOCounts{}).RemainingPercent
			out[i].PunctualityRemainingPercent = &v
		}
	}
	return out, nil
}
