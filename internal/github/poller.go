package github

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of the poller.
const (
	// MaxRepos is the most repositories a server polls.
	MaxRepos = 100
	// Workers is how many repositories are polled at the same time.
	Workers = 2
	// MinInterval, DefaultInterval and MaxInterval bound a repository's
	// poll interval, in seconds.
	MinInterval     = 120
	DefaultInterval = 300
	MaxInterval     = 3600
	// MaxBackoff caps the wait after polls that failed in a row.
	MaxBackoff = 6 * time.Hour
	// PollTimeout bounds one poll.
	PollTimeout = 2 * time.Minute
	tick        = 10 * time.Second
)

// SealPurpose binds sealed tokens to their use: a sealed SSH private key
// cannot be passed off as a token, nor the other way round.
const SealPurpose = "croncrow github token"

// ErrBusy: the repository is being polled or tested already.
var ErrBusy = errors.New("this repository is being polled: try again in a moment")

// Sink stores what polls find.
type Sink interface {
	// Apply stores the jobs and runs a poll read.
	Apply(ctx context.Context, g *store.GitHubRepo, res *Result) error
}

// Poller polls the repositories, each when its next poll is due, a few at
// a time, never one twice at once.
type Poller struct {
	Store  *store.Store
	Sealer *sshpoll.Sealer
	Client *Client
	Sink   Sink
	Log    *slog.Logger

	mu     sync.Mutex
	busy   map[int64]bool
	caches map[int64]*repoCache
	kick   chan struct{}
	once   sync.Once
}

// repoCache is a repository's cache of answers, for the token and name it
// was filled with.
type repoCache struct {
	key   [32]byte
	cache *Cache
}

func (p *Poller) init() {
	p.once.Do(func() {
		p.busy = map[int64]bool{}
		p.caches = map[int64]*repoCache{}
		p.kick = make(chan struct{}, 1)
	})
}

// Kick makes the poller look for due repositories now.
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
	queue := make(chan int64, MaxRepos)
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

// Due reports whether a repository should be polled at now.
func Due(g *store.GitHubRepo, now time.Time) bool {
	return g.NextPollAt == nil || !now.Before(*g.NextPollAt)
}

func (p *Poller) enqueue(ctx context.Context, queue chan<- int64) {
	repos, err := p.Store.GitHubRepos(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Error("github repositories", "err", err)
		}
		return
	}
	now := time.Now()
	live := map[int64]bool{}
	for i := range repos {
		g := &repos[i]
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
	// Forget the caches of deleted repositories.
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

// cache returns the repository's cache, emptied when its name or token
// changed since it was filled.
func (p *Poller) cache(g *store.GitHubRepo) *Cache {
	p.init()
	h := sha256.New()
	h.Write([]byte(strings.ToLower(g.FullName()) + "\x00"))
	h.Write(g.Token)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.caches[g.ID]
	if c == nil || c.key != sum {
		c = &repoCache{key: sum, cache: NewCache()}
		p.caches[g.ID] = c
	}
	return c.cache
}

// OpenToken opens a repository's sealed token.
func (p *Poller) OpenToken(g *store.GitHubRepo) (string, error) {
	b, err := p.Sealer.Open(g.Token)
	if errors.Is(err, sshpoll.ErrWrongKey) {
		return "", errors.New("the token was sealed with another CRONCROW_SECRET_KEY: enter it again")
	}
	if err != nil {
		return "", errors.New("the stored token is damaged: enter it again")
	}
	return string(b), nil
}

// rate is the rate limit last recorded for a repository.
func rate(g *store.GitHubRepo) Rate {
	return Rate{Remaining: g.RateLimitRemaining, Reset: g.RateLimitResetAt}
}

// Poll polls one repository now (the caller holds it, see acquire) and
// records the outcome.
func (p *Poller) Poll(ctx context.Context, id int64) {
	g, err := p.Store.GitHubRepoByID(ctx, id)
	if err != nil {
		return // deleted meanwhile
	}
	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	var sess *Session
	var res *Result
	token, err := p.OpenToken(g)
	if err == nil {
		sess = p.Client.Session(token, p.cache(g), rate(g))
		res, err = Collect(pctx, sess, g, g.LastSuccessAt)
	}
	if err == nil {
		if err = p.Sink.Apply(pctx, g, res); err != nil {
			p.Log.Error("github poll not stored", "repo_id", id, "err", err)
			err = errors.New("the results could not be stored (see the server log)")
		}
	}
	out := store.GitHubPoll{At: start, Took: time.Since(start), Failures: g.Failures}
	if sess != nil {
		out.RateRemaining, out.RateReset = sess.Rate.Remaining, sess.Rate.Reset
	}
	var rl *RateLimitError
	switch {
	case errors.As(err, &rl):
		// Not the repository's fault: no backoff.
		out.Err = sshpoll.Message(err)
	case err != nil:
		out.Err = sshpoll.Message(err)
		out.Failures++
	default:
		out.Failures = 0
		out.DefaultBranch = res.DefaultBranch
		if len(res.Warnings) > 0 {
			out.Warning = sshpoll.Message(errors.New(strings.Join(res.Warnings, "; ")))
		}
	}
	if err != nil {
		p.Log.Warn("github poll failed", "repo_id", id, "repo", logsafe.String(g.FullName()), "err", logsafe.String(out.Err))
	} else if sess != nil {
		p.Log.Debug("github poll", "repo_id", id, "requests", sess.Requests, "not_modified", sess.NotModified, "jobs", len(res.Jobs), "runs", len(res.Runs))
	}
	out.Next = NextPoll(time.Now(), time.Duration(g.IntervalSeconds)*time.Second, out.Failures, err, Rate{Remaining: out.RateRemaining, Reset: out.RateReset})
	// Recorded even when the server is stopping.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer rcancel()
	if err := p.Store.RecordGitHubPoll(rctx, id, out); err != nil {
		p.Log.Error("github poll not recorded", "repo_id", id, "err", err)
	}
}

// NextPoll is when the next poll of a repository is due: an interval
// after now; after failures in a row, an interval doubled with each
// (up to MaxBackoff); never before GitHub's rate limit allows it.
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

// Test checks a repository can be polled: the token opens, and reads the
// repository, its workflows and their files. It fails with ErrBusy while
// the repository is being polled.
func (p *Poller) Test(ctx context.Context, g *store.GitHubRepo) error {
	if !p.acquire(g.ID) {
		return ErrBusy
	}
	defer p.release(g.ID)
	token, err := p.OpenToken(g)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	return CheckAccess(ctx, p.Client.Session(token, nil, rate(g)), g.Owner, g.Name)
}
