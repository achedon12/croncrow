// Package stats sends the anonymous usage statistics: on by default, with an
// off switch. Once a day, the server tells the project's maintainer that it
// exists, which version it runs on which system, and a few coarse usage
// indications, as ranges and yes/no values. Never a host name, a command, an
// address, an email or a URL.
//
// Four settings are stored:
//
//   - anonymous_stats: the random id and when the next ping is due, while
//     sharing is on. Turning it off deletes it; on again makes a new id.
//   - anonymous_stats_choice: what the owner chose, "on" or "off". Absent
//     means never decided, the only case the default (on) applies to: an
//     "off" outlives restarts and upgrades.
//   - anonymous_stats_notice: the interface's one-time notice was answered.
//   - anonymous_stats_last: the body last sent, and when, to show it.
//
// CRONCROW_ANONYMOUS_STATS wins over all of it.
package stats

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// Defaults and limits.
const (
	DefaultURL  = "https://stats.leoderoin.fr"
	PingPath    = "/v1/ping"
	Project     = "croncrow"
	PingTimeout = 5 * time.Second
	day         = 24 * time.Hour
	tick        = 10 * time.Minute

	keyState  = "anonymous_stats"
	keyChoice = "anonymous_stats_choice"
	keyNotice = "anonymous_stats_notice"
	keyLast   = "anonymous_stats_last"
	// noticeAnswered is the notice's answer for the body as it is now; any
	// other stored value shows it again.
	noticeAnswered = "answered:1"
)

// Env is the statistics' part of the configuration.
type Env struct {
	// FromEnv: CRONCROW_ANONYMOUS_STATS is set (false included), so the
	// interface's switch is read-only.
	FromEnv bool
	// Enabled is what CRONCROW_ANONYMOUS_STATS says (false when unset).
	Enabled bool
	// URL is the receiver's base address.
	URL string
}

var (
	trueWords  = []string{"true", "1", "yes", "on"}
	falseWords = []string{"false", "0", "no", "off"}
	hostname   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	segment    = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	uuidV4     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// ParseFlag reads true/false (or 1/0, yes/no, on/off): set reports whether
// there was a value, ok whether it was one of those.
func ParseFlag(raw string) (value, set, ok bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return false, false, true
	}
	for _, w := range trueWords {
		if v == w {
			return true, true, true
		}
	}
	for _, w := range falseWords {
		if v == w {
			return false, true, true
		}
	}
	return false, true, false
}

// ParseURL normalizes the receiver's base address: https only, a plain host
// name (and port), plain path segments, no user name, password, query or
// fragment.
func ParseURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	if !hostname.MatchString(strings.ToLower(u.Hostname())) {
		return "", false
	}
	if p := u.Port(); p != "" {
		if len(p) > 5 {
			return "", false
		}
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if path != "" && (!segment.MatchString(seg) || seg == "." || seg == "..") {
			return "", false
		}
	}
	return "https://" + strings.ToLower(u.Host) + path, true
}

// FromEnv reads CRONCROW_ANONYMOUS_STATS and CRONCROW_STATS_URL. An invalid
// value is an error, so the server refuses to start rather than share (or
// not) against what was meant.
func FromEnv(getenv func(string) string) (Env, error) {
	enabled, set, ok := ParseFlag(getenv("CRONCROW_ANONYMOUS_STATS"))
	if !ok {
		return Env{}, errors.New("CRONCROW_ANONYMOUS_STATS must be true or false")
	}
	e := Env{FromEnv: set, Enabled: enabled, URL: DefaultURL}
	if raw := strings.TrimSpace(getenv("CRONCROW_STATS_URL")); raw != "" {
		u, ok := ParseURL(raw)
		if !ok {
			return Env{}, errors.New("CRONCROW_STATS_URL must be an https:// address without user name, password, query string or fragment")
		}
		e.URL = u
	}
	return e, nil
}

// Body is the whole message: these keys, and nothing else. Counts are only
// ever ranges.
type Body struct {
	Project  string `json:"project"`
	Instance string `json:"instance"`
	Version  string `json:"version"`
	Arch     string `json:"arch"`
	OS       string `json:"os"`
	Deploy   string `json:"deploy"`
	Hosts    string `json:"hosts"`
	Jobs     string `json:"jobs"`
	Cron     string `json:"cron"`
	Timers   string `json:"timers"`
	Anacron  string `json:"anacron"`
	RunParts string `json:"run_parts"`
	Push     bool   `json:"push"`
	Mail     bool   `json:"mail"`
	Webhook  bool   `json:"webhook"`
	Discord  bool   `json:"discord"`
	Slack    bool   `json:"slack"`
	Ntfy     bool   `json:"ntfy"`
	Telegram bool   `json:"telegram"`
	Gotify   bool   `json:"gotify"`
	Matrix   bool   `json:"matrix"`
	Pushover bool   `json:"pushover"`
}

// Bucket is the range a count falls in.
func Bucket(n int) string {
	switch {
	case n <= 0:
		return "0"
	case n == 1:
		return "1"
	case n <= 5:
		return "2-5"
	case n <= 20:
		return "6-20"
	case n <= 100:
		return "21-100"
	}
	return "101+"
}

// Arch names the processor as Docker does: amd64, arm64, or other.
func Arch(goarch string) string {
	if goarch == "amd64" || goarch == "arm64" {
		return goarch
	}
	return "other"
}

// OS names the server's system: linux, or other.
func OS(goos string) string {
	if goos == "linux" {
		return goos
	}
	return "other"
}

// state is what is stored while sharing is on.
type state struct {
	Instance   string `json:"instance"`
	NextPingAt int64  `json:"next_ping_at"`
}

// LastSent is the body last sent, and when.
type LastSent struct {
	At   time.Time       `json:"at"`
	OK   bool            `json:"ok"`
	Body json.RawMessage `json:"body"`
}

// Reporter decides, builds and sends the statistics.
type Reporter struct {
	Store *store.Store
	Env   Env
	Log   *slog.Logger
	// HTTP sends the ping; nil: a client with a short timeout that never
	// follows redirects.
	HTTP *http.Client
	// Now and Random replace the clock and randomness (tests).
	Now    func() time.Time
	Random func() float64
	// ByDefault: sharing is on until the owner decides. Off for development
	// builds (version "dev"), so tests and local runs send nothing unless
	// told to.
	ByDefault bool
}

// New returns a reporter, on by default in release builds.
func New(st *store.Store, env Env, log *slog.Logger) *Reporter {
	return &Reporter{Store: st, Env: env, Log: log, ByDefault: version.Version != "dev"}
}

func (r *Reporter) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Reporter) random() float64 {
	if r.Random != nil {
		return min(max(r.Random(), 0), 0.999999)
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return 0.5
	}
	return float64(n.Int64()) / 1_000_000
}

func (r *Reporter) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// FirstPingAt is when the first ping is due once sharing is on: a random
// moment within the first day.
func FirstPingAt(now time.Time, random float64) time.Time {
	return now.Add(time.Duration(random * float64(day)))
}

// NextPingAfter is when the next ping is due after one sent (or tried) at
// now: a random moment of the next UTC day, so instances don't all call at
// midnight, and nothing is retried the same day.
func NextPingAfter(now time.Time, random float64) time.Time {
	next := now.UTC().Truncate(day).Add(day)
	return next.Add(time.Duration(random * float64(day)))
}

// Due reports whether a ping is due. A due time more than two days away
// (a clock set wrong, a value edited by hand) is due at once.
func Due(next, now time.Time) bool {
	return !next.After(now) || next.After(now.Add(2*day))
}

// Source tells where the setting comes from: env, owner or default.
func (r *Reporter) Source(ctx context.Context) string {
	if r.Env.FromEnv {
		return "env"
	}
	if r.Store.Setting(ctx, keyChoice, "") != "" {
		return "owner"
	}
	return "default"
}

func (r *Reporter) wanted(ctx context.Context) bool {
	if r.Env.FromEnv {
		return r.Env.Enabled
	}
	switch r.Store.Setting(ctx, keyChoice, "") {
	case "":
		return r.ByDefault
	case "on":
		return true
	}
	// Anything else (edited by hand) counts as off: when in doubt, nothing
	// is sent.
	return false
}

func (r *Reporter) stored(ctx context.Context) (state, bool) {
	raw := r.Store.Setting(ctx, keyState, "")
	if raw == "" {
		return state{}, false
	}
	var st state
	if err := json.Unmarshal([]byte(raw), &st); err != nil || !uuidV4.MatchString(st.Instance) || st.NextPingAt <= 0 {
		_ = r.Store.DeleteSetting(ctx, keyState)
		return state{}, false
	}
	return st, true
}

func (r *Reporter) write(ctx context.Context, st state) error {
	b, _ := json.Marshal(st)
	return r.Store.SetSetting(ctx, keyState, string(b))
}

// Reconcile brings the stored state in line with the setting and returns
// it (ok false: nothing is sent). On, the id is made when there is none;
// off, the id and the last body are deleted.
func (r *Reporter) Reconcile(ctx context.Context) (state, bool, error) {
	st, ok := r.stored(ctx)
	if !r.wanted(ctx) {
		if ok {
			if err := r.Store.DeleteSetting(ctx, keyState); err != nil {
				return state{}, false, err
			}
		}
		return state{}, false, r.Store.DeleteSetting(ctx, keyLast)
	}
	if ok {
		return st, true, nil
	}
	st = state{Instance: store.NewUUID(), NextPingAt: FirstPingAt(r.now(), r.random()).Unix()}
	return st, true, r.write(ctx, st)
}

// ErrFromEnv: the environment decides, the switch is read-only.
var ErrFromEnv = errors.New("set by CRONCROW_ANONYMOUS_STATS")

// SetSharing stores the owner's choice for good, and answers the notice.
func (r *Reporter) SetSharing(ctx context.Context, on bool) error {
	if r.Env.FromEnv {
		return ErrFromEnv
	}
	choice := "off"
	if on {
		choice = "on"
	}
	if err := r.Store.SetSetting(ctx, keyChoice, choice); err != nil {
		return err
	}
	if err := r.DismissNotice(ctx); err != nil {
		return err
	}
	_, _, err := r.Reconcile(ctx)
	return err
}

// DismissNotice answers the notice ("OK").
func (r *Reporter) DismissNotice(ctx context.Context) error {
	return r.Store.SetSetting(ctx, keyNotice, noticeAnswered)
}

// NoticeDue reports whether the interface shows the one-time notice: while
// sharing is on, unless the environment decided or it was answered.
func (r *Reporter) NoticeDue(ctx context.Context) bool {
	if r.Env.FromEnv || r.Store.Setting(ctx, keyNotice, "") == noticeAnswered {
		return false
	}
	_, on, err := r.Reconcile(ctx)
	return err == nil && on
}

// Body builds the exact body for an instance id.
func (r *Reporter) Body(ctx context.Context, instance string) Body {
	b := Body{Project: Project, Instance: instance, Version: version.Version, Arch: Arch(runtime.GOARCH), OS: OS(runtime.GOOS), Deploy: "other",
		Hosts: "0", Jobs: "0", Cron: "0", Timers: "0", Anacron: "0", RunParts: "0"}
	if os.Getenv("CRONCROW_DEPLOY") == "docker" {
		b.Deploy = "docker"
	}
	hosts, jobs, channels, err := r.Store.Usage(ctx)
	if err != nil {
		r.log().Debug("anonymous statistics: usage unreadable", "err", err)
		return b
	}
	total := 0
	for _, n := range jobs {
		total += n
	}
	b.Hosts, b.Jobs = Bucket(hosts), Bucket(total-jobs[store.JobPush])
	b.Cron, b.Timers, b.Anacron, b.RunParts = Bucket(jobs[protocol.JobCron]), Bucket(jobs[protocol.JobTimer]), Bucket(jobs[protocol.JobAnacron]), Bucket(jobs[protocol.JobRunParts])
	b.Push = jobs[store.JobPush] > 0
	has := func(t string) bool { return channels[t] > 0 }
	b.Mail, b.Webhook, b.Discord, b.Slack, b.Ntfy = has(notify.TypeEmail), has(notify.TypeWebhook), has(notify.TypeDiscord), has(notify.TypeSlack), has(notify.TypeNtfy)
	b.Telegram, b.Gotify, b.Matrix, b.Pushover = has(notify.TypeTelegram), has(notify.TypeGotify), has(notify.TypeMatrix), has(notify.TypePushover)
	return b
}

// PingURL is the receiver's full address.
func (r *Reporter) PingURL() string { return r.Env.URL + PingPath }

// UserAgent is the only header sent besides the content type.
func UserAgent() string { return "croncrow/" + version.Version }

func (r *Reporter) client() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return &http.Client{Timeout: PingTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Tick sends a ping when sharing is on and one is due. The next due time is
// stored before sending, so a restart or a slow receiver never sends twice,
// and a failure waits for the next day. Errors are only logged, at debug
// level.
func (r *Reporter) Tick(ctx context.Context) (sent bool) {
	st, on, err := r.Reconcile(ctx)
	if err != nil {
		r.log().Debug("anonymous statistics: state unreadable", "err", err)
		return false
	}
	now := r.now()
	if !on || !Due(time.Unix(st.NextPingAt, 0), now) {
		return false
	}
	st.NextPingAt = NextPingAfter(now, r.random()).Unix()
	if err := r.write(ctx, st); err != nil {
		r.log().Debug("anonymous statistics: state not saved", "err", err)
		return false
	}
	body, _ := json.Marshal(r.Body(ctx, st.Instance))
	ok := r.send(ctx, body)
	last, _ := json.Marshal(LastSent{At: now.UTC(), OK: ok, Body: body})
	if err := r.Store.SetSetting(ctx, keyLast, string(last)); err != nil {
		r.log().Debug("anonymous statistics: last body not saved", "err", err)
	}
	return ok
}

func (r *Reporter) send(ctx context.Context, body []byte) bool {
	ctx, cancel := context.WithTimeout(ctx, PingTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.PingURL(), bytes.NewReader(body))
	if err != nil {
		r.log().Debug("anonymous statistics: ping not sent", "err", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UserAgent())
	res, err := r.client().Do(req)
	if err != nil {
		r.log().Debug("anonymous statistics: ping failed", "err", err)
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode/100 != 2 {
		r.log().Debug("anonymous statistics: ping answered", "status", res.StatusCode)
		return false
	}
	return true
}

// Last returns the body last sent, if any.
func (r *Reporter) Last(ctx context.Context) *LastSent {
	raw := r.Store.Setting(ctx, keyLast, "")
	if raw == "" {
		return nil
	}
	var l LastSent
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// Announce reconciles at startup and says in the log when sharing is on.
func (r *Reporter) Announce(ctx context.Context) {
	if _, on, err := r.Reconcile(ctx); err == nil && on {
		r.log().Info("anonymous statistics are on (once a day: version, system, random id, coarse usage); set CRONCROW_ANONYMOUS_STATS=false to turn them off, or turn them off in Settings")
	}
}

// Run ticks until ctx ends. It never blocks startup: call it in a goroutine.
func (r *Reporter) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
