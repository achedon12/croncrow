// Package protocol defines the JSON messages exchanged between
// croncrow-agent and the server on /api/agent/v1.
package protocol

import "time"

// APIPrefix is the base path of the agent API.
const APIPrefix = "/api/agent/v1"

// Job types.
const (
	JobCron     = "cron"      // a crontab line (/etc/crontab, cron.d, user crontabs)
	JobAnacron  = "anacron"   // an /etc/anacrontab entry
	JobRunParts = "run-parts" // a script in /etc/cron.{hourly,daily,weekly,monthly}
	JobTimer    = "timer"     // a systemd timer and the service it activates
	// Since 0.3.0. An older server leaves jobs of these types out of the
	// inventory and ignores their runs.
	JobK8sCronJob = "k8s-cronjob" // a Kubernetes CronJob (agent in cluster mode)
	JobOfelia     = "ofelia"      // a job defined by Ofelia labels on a Docker container
	// Since 0.5.0. An older server leaves these jobs out of the inventory.
	JobSchTask = "schtask" // a task of the Windows Task Scheduler
	// Since 0.6.0. An older server leaves these jobs out of the inventory.
	JobLaunchd = "launchd" // a macOS launchd job with a calendar or an interval
	// Since 0.9.0. An older server leaves these jobs out of the inventory
	// and ignores their runs.
	JobNomad = "nomad" // a periodic job of a Nomad cluster
)

// Run sources.
const (
	SourceWrapper = "wrapper"  // croncrow-agent run (full tracking)
	SourceJournal = "journal"  // systemd unit lifecycle from journald
	SourceCronLog = "cron-log" // cron daemon start lines (journal or syslog)
	// Since 0.3.0.
	SourceKubernetes = "kubernetes" // Jobs of a CronJob, from the Kubernetes API
	SourceOfelia     = "ofelia"     // Ofelia's log lines, from the Docker API
	// Since 0.5.0.
	SourceTaskScheduler = "task-scheduler" // the Task Scheduler's history (Windows event log)
	// Since 0.6.0.
	SourceLaunchd = "launchd" // launchd's messages in the macOS unified log
	// Since 0.9.0.
	SourceNomad = "nomad" // the child jobs of a periodic job, from the Nomad API
)

// Instruction types.
const (
	InstructionFullTracking = "full_tracking"
	// Since 0.4.0: start a job at once, outside its schedule. Only sent
	// to agents that report allow_run_now; older agents answer that the
	// instruction is unknown.
	InstructionRunNow = "run_now"
	// Since 0.5.0: update the agent to Instruction.Version. Only sent to
	// agents that report self_update.
	InstructionSelfUpdate = "self_update"
)

// Self-update states, as the agent reports them in its heartbeats.
// "pending" is the server's own: requested, not taken by the agent yet.
const (
	UpdatePending     = "pending"
	UpdateDownloading = "downloading"
	UpdateVerifying   = "verifying"
	UpdateInstalling  = "installing"
	UpdateRestarting  = "restarting"
	UpdateDone        = "done"
	UpdateFailed      = "failed"
)

// MaxOutputBytes is the default cap for captured output per run.
const MaxOutputBytes = 256 * 1024

// RegisterRequest is sent once with an enrollment token.
type RegisterRequest struct {
	Token    string   `json:"token"`
	Hostname string   `json:"hostname"`
	Host     HostInfo `json:"host"`
}

// RegisterResponse carries the agent's own API key (shown only once).
type RegisterResponse struct {
	AgentID           int64  `json:"agent_id"`
	APIKey            string `json:"api_key"`
	HeartbeatInterval int    `json:"heartbeat_interval"`
}

// HostInfo describes the machine the agent runs on.
type HostInfo struct {
	Hostname          string `json:"hostname"`
	OS                string `json:"os"`
	Kernel            string `json:"kernel"`
	Arch              string `json:"arch"`
	Timezone          string `json:"timezone"`
	AgentVersion      string `json:"agent_version"`
	LogSource         string `json:"log_source"`
	AllowCrontabEdits bool   `json:"allow_crontab_edits"`
	// AllowRunNow (0.4.0) is true when the agent's configuration lets the
	// server start jobs at once (allow_run_now). Left out when false, so
	// an older server sees what earlier agents sent.
	AllowRunNow bool `json:"allow_run_now,omitempty"`
	// SelfUpdate (0.5.0) is true when the agent's configuration lets
	// admins update it from the interface (self_update). Left out when
	// false.
	SelfUpdate bool `json:"self_update,omitempty"`
}

// HeartbeatRequest is sent every interval.
type HeartbeatRequest struct {
	Host HostInfo `json:"host"`
	// SpoolSize is the number of events waiting on disk.
	SpoolSize int `json:"spool_size"`
	// Update (0.5.0) is the progress of the latest self-update, until the
	// server has been told how it ended.
	Update *UpdateStatus `json:"update,omitempty"`
	// Health (0.8.0) is the host's disk space, memory and load, as far as
	// the platform reports them. Older servers ignore it; older agents
	// never send it.
	Health *HostHealth `json:"health,omitempty"`
}

// Limits of a health report: the agent sends at most MaxHealthDisks
// file systems, and mount points of at most MaxMountPath bytes.
const (
	MaxHealthDisks = 32
	MaxMountPath   = 256
)

// HostHealth is what the agent measures of its host at a heartbeat. Each
// field is left out when the platform does not report it.
type HostHealth struct {
	// Disks: the space of the host's real file systems (not tmpfs, proc,
	// overlay and other virtual ones).
	Disks []DiskUsage `json:"disks,omitempty"`
	// Memory: physical memory, and what is available to start new
	// programs without swapping (MemAvailable on Linux).
	MemoryTotalBytes     *int64 `json:"memory_total_bytes,omitempty"`
	MemoryAvailableBytes *int64 `json:"memory_available_bytes,omitempty"`
	SwapTotalBytes       *int64 `json:"swap_total_bytes,omitempty"`
	SwapFreeBytes        *int64 `json:"swap_free_bytes,omitempty"`
	// Load1, Load5 and Load15: the load averages over 1, 5 and 15
	// minutes; CPUs: the number of logical CPUs, to read them against.
	Load1  *float64 `json:"load1,omitempty"`
	Load5  *float64 `json:"load5,omitempty"`
	Load15 *float64 `json:"load15,omitempty"`
	CPUs   int      `json:"cpus,omitempty"`
}

// DiskUsage is the space of one mounted file system, as df shows it: used
// and available do not add up to the total when blocks are reserved for
// root.
type DiskUsage struct {
	Mount          string `json:"mount"`
	FSType         string `json:"fs_type,omitempty"`
	TotalBytes     int64  `json:"total_bytes"`
	UsedBytes      int64  `json:"used_bytes"`
	AvailableBytes int64  `json:"available_bytes"`
}

// UsedPercent is the share of the space a user can have that is used, as
// df computes it (0 for an empty file system).
func (d DiskUsage) UsedPercent() float64 {
	if d.UsedBytes+d.AvailableBytes <= 0 {
		return 0
	}
	return float64(d.UsedBytes) * 100 / float64(d.UsedBytes+d.AvailableBytes)
}

// UpdateStatus is where a self-update stands.
type UpdateStatus struct {
	// Version is the version the agent is updating to.
	Version string `json:"version"`
	// State is one of the Update* states.
	State string `json:"state"`
	// Message says what failed, or what was done; never a secret.
	Message string `json:"message,omitempty"`
}

// HeartbeatResponse returns pending instructions.
type HeartbeatResponse struct {
	HeartbeatInterval int           `json:"heartbeat_interval"`
	Instructions      []Instruction `json:"instructions"`
}

// MaxInstructions is the most instructions a heartbeat response carries,
// and the most an agent carries out per heartbeat.
const MaxInstructions = 20

// Instruction is an action the server asks the agent to perform.
type Instruction struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	JobKey  string `json:"job_key"`
	Enabled bool   `json:"enabled"`
	// Version (0.5.0): the version a self_update instruction asks for.
	Version string `json:"version,omitempty"`
}

// InstructionResult reports the outcome of an instruction.
type InstructionResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Inventory is the full list of jobs found on the host.
type Inventory struct {
	Host HostInfo `json:"host"`
	Jobs []Job    `json:"jobs"`
}

// Job is one scheduled job discovered on a host.
type Job struct {
	// Key is stable for a given job on a host (hash of its definition, or
	// the id carried by the full-tracking wrapper).
	Key  string `json:"key"`
	Type string `json:"type"`
	// Source is the file (crontab, cron.d file, anacrontab, folder) or the
	// timer unit the job comes from.
	Source string `json:"source"`
	Line   int    `json:"line,omitempty"`
	User   string `json:"user,omitempty"`
	// Schedule: cron expression or @macro for cron jobs; anacron period;
	// OnCalendar / monotonic specs joined by "; " for timers; for a
	// Windows task, a cron expression (or "@every <interval>") when its
	// triggers follow a calendar exactly, else a description in words;
	// for a launchd job, a cron expression or "@every <interval>", or
	// several cron expressions joined by "; " when its calendar intervals
	// do not make one; for a Nomad periodic job, its cron spec as Nomad
	// reads it (5 fields, 6 with a year, 7 with seconds and a year, or a
	// macro), several joined by "; ".
	Schedule string `json:"schedule"`
	// Timezone set by CRON_TZ / TZ in the crontab, empty for the host zone.
	Timezone    string     `json:"timezone,omitempty"`
	Command     string     `json:"command"`
	Unit        string     `json:"unit,omitempty"`    // timer unit
	Service     string     `json:"service,omitempty"` // activated service
	Description string     `json:"description,omitempty"`
	NextRunAt   *time.Time `json:"next_run_at,omitempty"`
	LastRunAt   *time.Time `json:"last_run_at,omitempty"`
	// FullTracking is true when the line is wrapped by croncrow-agent run.
	FullTracking bool `json:"full_tracking"`
	// Trackable is true when full tracking can be switched on (cron lines).
	Trackable bool `json:"trackable"`
	// Since 0.3.0, all optional (left out when empty, so an agent that
	// finds no such job sends what older agents sent).
	// Suspended: a Kubernetes CronJob with spec.suspend, or (0.5.0) a
	// disabled Windows task, or (0.6.0) a disabled launchd job, or (0.9.0)
	// a stopped Nomad job or one whose periodic launches are disabled; no
	// run is expected while it is set.
	Suspended bool `json:"suspended,omitempty"`
	// Container: for an Ofelia job, the container it runs in (job-exec),
	// or that it starts (job-run with a container).
	Container string `json:"container,omitempty"`
	// Image: the container image (Kubernetes CronJobs, Ofelia job-run and
	// job-service-run).
	Image string `json:"image,omitempty"`
	// ProhibitOverlap (0.9.0): a Nomad periodic job that does not start
	// while its previous run is still going. Older servers ignore it.
	ProhibitOverlap bool `json:"prohibit_overlap,omitempty"`
	// CronEnv (0.9.0): the environment the crontab sets for a cron line,
	// for the crontab hygiene checks. Sent for every cron line, empty or
	// not; nil from older agents (the checks that need it are skipped).
	// Older servers ignore it.
	CronEnv *CronEnv `json:"cron_env,omitempty"`
}

// CronEnv is what a crontab sets before a line. Only PATH and SHELL are
// sent with their values: the others can hold secrets, so only their
// names are.
type CronEnv struct {
	// Path is the PATH in effect for the line, empty when the crontab
	// sets none (cron then uses /usr/bin:/bin).
	Path string `json:"path,omitempty"`
	// Shell is the SHELL in effect, empty for cron's /bin/sh.
	Shell string `json:"shell,omitempty"`
	// Names are the names of the variables set, in order (MAILTO,
	// CRON_TZ…), at most MaxCronEnvNames.
	Names []string `json:"names,omitempty"`
}

// MaxCronEnvNames bounds the variable names of a CronEnv.
const MaxCronEnvNames = 64

// EventsRequest carries a batch of run updates.
type EventsRequest struct {
	Runs []RunEvent `json:"runs"`
	// InboxUser is set when the runs come from the inbox of a non-root
	// local user: the name of the owner the agent verified with fstat. The
	// server only accepts runs of that user's own jobs in such a batch, and
	// charges them to the inbox's part of the host's daily budget, so a
	// local user cannot use up the part kept for the host's system jobs.
	InboxUser string `json:"inbox_user,omitempty"`
}

// EventsResponse reports how many runs were accepted.
type EventsResponse struct {
	Accepted int `json:"accepted"`
	Ignored  int `json:"ignored"`
}

// RunEvent creates or updates a run. Fields left empty are not changed;
// Output is appended to what was already received for the same RunID.
type RunEvent struct {
	RunID           string     `json:"run_id"`
	JobKey          string     `json:"job_key"`
	Source          string     `json:"source"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	Output          string     `json:"output,omitempty"`
	OutputTruncated bool       `json:"output_truncated,omitempty"`
	// Manual (0.4.0) marks a run started by "Run now" rather than by its
	// schedule. Older servers ignore it.
	Manual bool `json:"manual,omitempty"`
	// Usage (0.7.0) is what the command used, sent with the final event of
	// a fully tracked run where the platform reports it. Older servers
	// ignore it; older agents never send it.
	Usage *ResourceUsage `json:"usage,omitempty"`
}

// ResourceUsage is what a fully tracked run used: the command and the
// children it waited for. Each field is left out when the platform does
// not report it.
type ResourceUsage struct {
	// CPUUserMs and CPUSystemMs: CPU time spent in user mode and in the
	// kernel, in milliseconds.
	CPUUserMs   *int64 `json:"cpu_user_ms,omitempty"`
	CPUSystemMs *int64 `json:"cpu_system_ms,omitempty"`
	// MaxRSSBytes: the largest resident set size of a single process of
	// the run (the largest one, not a sum).
	MaxRSSBytes *int64 `json:"max_rss_bytes,omitempty"`
	// IOReadBytes and IOWriteBytes: bytes read from and written to
	// storage (Linux only; reads served from the page cache are not
	// counted).
	IOReadBytes  *int64 `json:"io_read_bytes,omitempty"`
	IOWriteBytes *int64 `json:"io_write_bytes,omitempty"`
}

// OutputChunk (0.7.0) is a piece of a running fully tracked run's output,
// sent to POST /runs/{run_id}/output while the command runs, for the live
// view. It is never stored: the final event carries the output as before.
// An older server answers 404 or 405, and the agent stops streaming.
type OutputChunk struct {
	// Offset is where Data starts in the command's output, counted in
	// bytes the command wrote (bytes the agent had to drop included, so a
	// gap tells the server how much was skipped).
	Offset int64 `json:"offset"`
	// Size is the number of bytes of output Data stands for (Data is
	// valid UTF-8, so it may differ when the output is not).
	Size int64  `json:"size"`
	Data string `json:"data"`
}

// MaxChunkBytes is the most output bytes one OutputChunk carries.
const MaxChunkBytes = 32 * 1024

// ErrorResponse is returned with any non-2xx status.
type ErrorResponse struct {
	Error string `json:"error"`
}
