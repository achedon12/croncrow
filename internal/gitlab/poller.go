package gitlab

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of the poller.
const (
	// MaxProjects is the most projects a server polls.
	MaxProjects = 100
	// Workers is how many projects are polled at the same time.
	Workers = 2
	// MinInterval, DefaultInterval and MaxInterval bound a project's poll
	// interval, in seconds.
	MinInterval     = 120
	DefaultInterval = 300
	MaxInterval     = 3600
	// MaxBackoff caps the wait after polls that failed in a row.
	MaxBackoff = 6 * time.Hour
	// PollTimeout bounds one poll.
	PollTimeout = 2 * time.Minute
	tick        = 10 * time.Second
)

// SealPurpose binds sealed tokens to their use: neither a sealed SSH key
// nor a GitHub token can be passed off as a GitLab token.
const SealPurpose = "croncrow gitlab token"

// ErrBusy: the project is being polled or tested already.
var ErrBusy = errors.New("this project is being polled: try again in a moment")

// Sink stores what polls find.
type Sink interface {
	// Apply stores the jobs and runs a poll read.
	Apply(ctx context.Context, p *store.GitLabProject, res *Result) error
}

// SealToken seals a token together with the address of the GitLab it was
// given for: OpenToken refuses to give it for any other address.
func SealToken(sealer *sshpoll.Sealer, baseURL, token string) ([]byte, error) {
	return sealer.Seal([]byte(baseURL + "\n" + token))
}

// OpenToken opens a project's sealed token, if it was given for the
// project's GitLab.
func OpenToken(sealer *sshpoll.Sealer, p *store.GitLabProject) (string, error) {
	b, err := sealer.Open(p.Token)
	if errors.Is(err, sshpoll.ErrWrongKey) {
		return "", errors.New("the token was sealed with another CRONCROW_SECRET_KEY: enter it again")
	}
	if err != nil {
		return "", errors.New("the stored token is damaged: enter it again")
	}
	base, token, ok := strings.Cut(string(b), "\n")
	if !ok || token == "" {
		return "", errors.New("the stored token is damaged: enter it again")
	}
	if !netguard.SameTarget(base, p.BaseURL) {
		return "", errors.New("the token was given for another GitLab: enter it again")
	}
	return token, nil
}

// Poller polls the projects, each when its next poll is due, a few at a
// time, never one twice at once.
type Poller struct {
	Store  *store.Store
	Sealer *sshpoll.Sealer
	Client *Client
	Sink   Sink
	Log    *slog.Logger

	mu     sync.Mutex
	busy   map[int64]bool
	caches map[int64]*projectCache
	kick   chan struct{}
	once   sync.Once
}

// projectCache is a project's cache of answers, for the address, path and
// token it was filled with.
type projectCache struct {
	key   [32]byte
	cache *Cache
}

func (p *Poller) init() {
	p.once.Do(func() {
		p.busy = map[int64]bool{}
		p.caches = map[int64]*projectCache{}
		p.kick = make(chan struct{}, 1)
	})
}

// Kick makes the poller look for due projects now.
func (p *Poller) Kick() {
	p.init()
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// Run polls until ctx is done, then waits for the polls under way.
func (p *Poller) Run(ctx context.Context) {
	p.init()
	queue := make(chan int64, MaxProjects)
	var wg sync.WaitGroup
	for range Workers {
		wg.Go(func() {
			for id := range queue {
				p.Poll(ctx, id)
				p.release(id)
			}
		})
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		p.enqueue(ctx, queue)
		select {
		case <-ctx.Done():
			close(queue)
			wg.Wait()
			return
		case <-t.C:
		case <-p.kick:
		}
	}
}

// Due reports whether a project should be polled at now.
func Due(g *store.GitLabProject, now time.Time) bool {
	return g.NextPollAt == nil || !now.Before(*g.NextPollAt)
}

func (p *Poller) enqueue(ctx context.Context, queue chan<- int64) {
	projects, err := p.Store.GitLabProjects(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Error("gitlab projects", "err", err)
		}
		return
	}
	now := time.Now()
	live := map[int64]bool{}
	for i := range projects {
		g := &projects[i]
		live[g.ID] = true
		if !Due(g, now) || !p.acquire(g.ID) {
			continue
		}
		select {
		case queue <- g.ID:
		default:
			p.release(g.ID)
		}
	}
	// Forget the caches of deleted projects.
	p.mu.Lock()
	for id := range p.caches {
		if !live[id] {
			delete(p.caches, id)
		}
	}
	p.mu.Unlock()
}

func (p *Poller) acquire(id int64) bool {
	p.init()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy[id] {
		return false
	}
	p.busy[id] = true
	return true
}

func (p *Poller) release(id int64) {
	p.mu.Lock()
	delete(p.busy, id)
	p.mu.Unlock()
}

// cache returns the project's cache, emptied when its address, path or
// token changed since it was filled.
func (p *Poller) cache(g *store.GitLabProject) *Cache {
	p.init()
	h := sha256.New()
	h.Write([]byte(strings.ToLower(g.BaseURL+"\x00"+g.Path) + "\x00"))
	h.Write(g.Token)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.caches[g.ID]
	if c == nil || c.key != sum {
		c = &projectCache{key: sum, cache: NewCache()}
		p.caches[g.ID] = c
	}
	return c.cache
}

// session opens a project's token and starts a session on its GitLab.
func (p *Poller) session(g *store.GitLabProject, cache *Cache) (*Session, error) {
	base, err := ParseBaseURL(g.BaseURL)
	if err != nil {
		return nil, err
	}
	token, err := OpenToken(p.Sealer, g)
	if err != nil {
		return nil, err
	}
	return p.Client.Session(base, token, cache, rate(g)), nil
}

// rate is the rate limit last recorded for a project.
func rate(g *store.GitLabProject) Rate {
	return Rate{Remaining: g.RateLimitRemaining, Reset: g.RateLimitResetAt}
}

// Poll polls one project now (the caller holds it, see acquire) and
// records the outcome.
func (p *Poller) Poll(ctx context.Context, id int64) {
	g, err := p.Store.GitLabProjectByID(ctx, id)
	if err != nil {
		return // deleted meanwhile
	}
	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	var res *Result
	sess, err := p.session(g, p.cache(g))
	if err == nil {
		res, err = Collect(pctx, sess, g, g.LastSuccessAt)
	}
	if err == nil {
		if err = p.Sink.Apply(pctx, g, res); err != nil {
			p.Log.Error("gitlab poll not stored", "project_id", id, "err", err)
			err = errors.New("the results could not be stored (see the server log)")
		}
	}
	out := store.GitLabPoll{At: start, Took: time.Since(start), Failures: g.Failures}
	if sess != nil {
		out.RateRemaining, out.RateReset = sess.Rate.Remaining, sess.Rate.Reset
	}
	var rl *RateLimitError
	switch {
	case errors.As(err, &rl):
		// Not the project's fault: no backoff.
		out.Err = sshpoll.Message(err)
	case err != nil:
		out.Err = sshpoll.Message(err)
		out.Failures++
	default:
		out.Failures = 0
		out.WebURL = res.WebURL
		if len(res.Warnings) > 0 {
			out.Warning = sshpoll.Message(errors.New(strings.Join(res.Warnings, "; ")))
		}
	}
	if err != nil {
		p.Log.Warn("gitlab poll failed", "project_id", id, "project", logsafe.String(g.Name()), "err", logsafe.String(out.Err))
	} else if sess != nil {
		p.Log.Debug("gitlab poll", "project_id", id, "requests", sess.Requests, "not_modified", sess.NotModified, "jobs", len(res.Jobs), "runs", len(res.Runs))
	}
	out.Next = NextPoll(time.Now(), time.Duration(g.IntervalSeconds)*time.Second, out.Failures, err, Rate{Remaining: out.RateRemaining, Reset: out.RateReset})
	// Recorded even when the server is stopping.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer rcancel()
	if err := p.Store.RecordGitLabPoll(rctx, id, out); err != nil {
		p.Log.Error("gitlab poll not recorded", "project_id", id, "err", err)
	}
}

// NextPoll is when the next poll of a project is due: an interval after
// now; after failures in a row, an interval doubled with each (up to
// MaxBackoff); never before GitLab's rate limit allows it.
func NextPoll(now time.Time, interval time.Duration, failures int, err error, r Rate) time.Time {
	wait := interval
	for i := 0; i < failures && wait < MaxBackoff; i++ {
		wait *= 2
	}
	if wait > MaxBackoff {
		wait = MaxBackoff
	}
	next := now.Add(wait)
	var rl *RateLimitError
	if errors.As(err, &rl) && rl.Until.After(next) {
		next = rl.Until
	}
	if r.Low(now) && r.Reset.After(next) {
		next = *r.Reset
	}
	if limit := now.Add(MaxRateWait); next.After(limit) {
		next = limit
	}
	return next
}

// Test checks a project can be polled: the token opens, and reads the
// project, its schedules and its pipelines. It fails with ErrBusy while
// the project is being polled.
func (p *Poller) Test(ctx context.Context, g *store.GitLabProject) error {
	if !p.acquire(g.ID) {
		return ErrBusy
	}
	defer p.release(g.ID)
	sess, err := p.session(g, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	return CheckAccess(ctx, sess, g.Path)
}

// ProjectURL is the web address of a project on its GitLab, from the
// GitLab's address and the project's path (when GitLab did not give one).
func ProjectURL(baseURL, path string) string {
	u, err := ParseBaseURL(baseURL)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.String(), "/") + "/" + (&url.URL{Path: path}).EscapedPath()
}
