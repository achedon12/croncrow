package gitea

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

// SealPurpose binds sealed tokens to their use: neither a sealed SSH key
// nor a GitHub or GitLab token can be passed off as a Gitea token.
const SealPurpose = "croncrow gitea token"

// ErrBusy: the repository is being polled or tested already.
var ErrBusy = errors.New("this repository is being polled: try again in a moment")

// Sink stores what polls find.
type Sink interface {
	// Apply stores the jobs and runs a poll read.
	Apply(ctx context.Context, g *store.GiteaRepo, res *Result) error
}

// SealToken seals a token together with the address of the forge it was
// given for: OpenToken refuses to give it for any other address.
func SealToken(sealer *sshpoll.Sealer, baseURL, token string) ([]byte, error) {
	return sealer.Seal([]byte(baseURL + "\n" + token))
}

// OpenToken opens a repository's sealed token, if it was given for the
// repository's forge.
func OpenToken(sealer *sshpoll.Sealer, g *store.GiteaRepo) (string, error) {
	b, err := sealer.Open(g.Token)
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
	if !netguard.SameTarget(base, g.BaseURL) {
		return "", errors.New("the token was given for another forge: enter it again")
	}
	return token, nil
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

// repoCache is a repository's cache of answers, for the address,
// repository and token it was filled with.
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
func Due(g *store.GiteaRepo, now time.Time) bool {
	return g.NextPollAt == nil || !now.Before(*g.NextPollAt)
}

func (p *Poller) enqueue(ctx context.Context, queue chan<- int64) {
	repos, err := p.Store.GiteaRepos(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Error("gitea repositories", "err", err)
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

// cache returns the repository's cache, emptied when its address,
// flavour, repository or token changed since it was filled.
func (p *Poller) cache(g *store.GiteaRepo) *Cache {
	p.init()
	h := sha256.New()
	h.Write([]byte(strings.ToLower(g.BaseURL+"\x00"+g.Flavour+"\x00"+g.Owner+"\x00"+g.Name) + "\x00"))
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

// session opens a repository's token and starts a session on its forge.
func (p *Poller) session(g *store.GiteaRepo, cache *Cache) (*Session, error) {
	base, err := ParseBaseURL(g.BaseURL)
	if err != nil {
		return nil, err
	}
	token, err := OpenToken(p.Sealer, g)
	if err != nil {
		return nil, err
	}
	return p.Client.Session(base, token, cache), nil
}

// Poll polls one repository now (the caller holds it, see acquire) and
// records the outcome.
func (p *Poller) Poll(ctx context.Context, id int64) {
	g, err := p.Store.GiteaRepoByID(ctx, id)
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
			p.Log.Error("gitea poll not stored", "repo_id", id, "err", err)
			err = errors.New("the results could not be stored (see the server log)")
		}
	}
	out := store.GiteaPoll{At: start, Took: time.Since(start), Failures: g.Failures}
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
		out.DefaultBranch, out.WebURL = res.DefaultBranch, res.WebURL
		if len(res.Warnings) > 0 {
			out.Warning = sshpoll.Message(errors.New(strings.Join(res.Warnings, "; ")))
		}
	}
	if err != nil {
		p.Log.Warn("gitea poll failed", "repo_id", id, "repo", logsafe.String(g.Label()), "err", logsafe.String(out.Err))
	} else if sess != nil {
		p.Log.Debug("gitea poll", "repo_id", id, "requests", sess.Requests, "not_modified", sess.NotModified, "jobs", len(res.Jobs), "runs", len(res.Runs))
	}
	out.Next = NextPoll(time.Now(), time.Duration(g.IntervalSeconds)*time.Second, out.Failures, err)
	// Recorded even when the server is stopping.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer rcancel()
	if err := p.Store.RecordGiteaPoll(rctx, id, out); err != nil {
		p.Log.Error("gitea poll not recorded", "repo_id", id, "err", err)
	}
}

// NextPoll is when the next poll of a repository is due: an interval
// after now; after failures in a row, an interval doubled with each (up
// to MaxBackoff); never before a 429's Retry-After.
func NextPoll(now time.Time, interval time.Duration, failures int, err error) time.Time {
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
	if limit := now.Add(MaxRateWait); next.After(limit) {
		next = limit
	}
	return next
}

// Test checks a repository can be polled: the token opens, and reads the
// repository, its workflow folder and its runs. It fails with ErrBusy
// while the repository is being polled.
func (p *Poller) Test(ctx context.Context, g *store.GiteaRepo) error {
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
	return CheckAccess(ctx, sess, g)
}

// RepoURL is the web address of a repository on its forge (when the forge
// did not give one).
func RepoURL(baseURL, owner, name string) string {
	u, err := ParseBaseURL(baseURL)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.String(), "/") + "/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}
