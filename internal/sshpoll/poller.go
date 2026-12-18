package sshpoll

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/achedon12/croncrow/internal/store"
	"golang.org/x/crypto/ssh"
)

// Limits of the poller.
const (
	// MaxHosts is the most SSH hosts a server polls.
	MaxHosts = 200
	// Workers is how many hosts are polled at the same time.
	Workers = 4
	// MinInterval and MaxInterval bound a host's poll interval: the
	// journal window (2 hours) must cover two polls.
	MinInterval = 60
	MaxInterval = 3600
	// catchupAfter: past this without a successful poll, the next one
	// reads 24 hours of journal.
	catchupAfter = 90 * time.Minute
	tick         = 10 * time.Second
	maxMessage   = 500
)

// ErrBusy: the host is being polled or tested already.
var ErrBusy = errors.New("this host is being polled: try again in a moment")

// Sink stores what polls find.
type Sink interface {
	// Apply stores a poll's result like an agent's heartbeat, inventory
	// and events.
	Apply(ctx context.Context, h *store.SSHHost, res *Result) error
	// HostKeyChanged reports a host that presented another host key than
	// the confirmed one.
	HostKeyChanged(ctx context.Context, h *store.SSHHost, fingerprint string)
}

// Poller polls the SSH hosts, each every its interval, a few at a time,
// never one host twice at once.
type Poller struct {
	Store  *store.Store
	Sealer *Sealer
	Sink   Sink
	Log    *slog.Logger
	// CheckIP applies the server's outbound address policy.
	CheckIP func(net.IP) error

	mu   sync.Mutex
	busy map[int64]bool
	kick chan struct{}
	once sync.Once
}

func (p *Poller) init() {
	p.once.Do(func() {
		p.busy = map[int64]bool{}
		p.kick = make(chan struct{}, 1)
	})
}

// Kick makes the poller look for due hosts now (after a host key was
// confirmed, a host added...).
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
	queue := make(chan int64, MaxHosts)
	var wg sync.WaitGroup
	for range Workers {
		wg.Go(func() {
			for id := range queue {
				p.poll(ctx, id)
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

// Due reports whether a host should be polled at now: its interval is
// over, and its host key is confirmed or was never seen (the first
// connection only records it, for an admin to confirm).
func Due(h *store.SSHHost, now time.Time) bool {
	if h.HostKeyChanged || (h.HostKey == "" && h.PendingHostKey != "") {
		return false
	}
	return h.LastPollAt == nil || !now.Before(h.LastPollAt.Add(time.Duration(h.IntervalSeconds)*time.Second))
}

func (p *Poller) enqueue(ctx context.Context, queue chan<- int64) {
	hosts, err := p.Store.SSHHosts(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.Log.Error("ssh hosts", "err", err)
		}
		return
	}
	now := time.Now()
	for i := range hosts {
		h := &hosts[i]
		if !Due(h, now) || !p.acquire(h.ID) {
			continue
		}
		select {
		case queue <- h.ID:
		default:
			p.release(h.ID)
		}
	}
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

// poll polls one host and records the outcome.
func (p *Poller) poll(ctx context.Context, id int64) {
	h, err := p.Store.SSHHostByID(ctx, id)
	if err != nil {
		return // deleted meanwhile
	}
	start := time.Now()
	pctx, cancel := context.WithTimeout(ctx, PollTimeout)
	defer cancel()
	res, err := p.collect(pctx, h)
	if err == nil {
		if err = p.Sink.Apply(pctx, h, res); err != nil {
			p.Log.Error("ssh poll not stored", "host_id", id, "err", err)
			err = errors.New("the results could not be stored (see the server log)")
		}
	}
	msg, warning := "", ""
	if err != nil {
		msg = Message(err)
		p.Log.Warn("ssh poll failed", "host_id", id, "address", h.Address, "err", msg)
	} else if len(res.Warnings) > 0 {
		warning = Message(errors.New(strings.Join(res.Warnings, "; ")))
	}
	// Recorded even when the server is stopping.
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer rcancel()
	if err := p.Store.RecordSSHPoll(rctx, id, start, time.Since(start), msg, warning); err != nil {
		p.Log.Error("ssh poll not recorded", "host_id", id, "err", err)
	}
}

func (p *Poller) collect(ctx context.Context, h *store.SSHHost) (*Result, error) {
	c, err := p.connect(ctx, h)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	catchup := h.LastSuccessAt == nil || time.Since(*h.LastSuccessAt) > catchupAfter
	return Collect(ctx, ClientRunner(c), h.Username, catchup)
}

// connect opens the key and connects, recording a host key that is not
// the confirmed one.
func (p *Poller) connect(ctx context.Context, h *store.SSHHost) (*ssh.Client, error) {
	pemBytes, err := p.Sealer.Open(h.PrivateKey)
	if err != nil {
		return nil, err
	}
	signer, err := Signer(pemBytes)
	if err != nil {
		return nil, errors.New("the stored private key cannot be read: enter it again")
	}
	c, err := Dial(ctx, Target{Address: h.Address, Port: h.Port, Username: h.Username, Signer: signer, HostKey: h.HostKey, CheckIP: p.CheckIP})
	var hk *HostKeyError
	if errors.As(err, &hk) {
		rctx := context.WithoutCancel(ctx)
		if serr := p.Store.SetSSHPendingHostKey(rctx, h.ID, hk.Fingerprint, hk.Changed); serr != nil {
			p.Log.Error("ssh host key not recorded", "host_id", h.ID, "err", serr)
		}
		if hk.Changed && !h.HostKeyChanged {
			p.Log.Warn("ssh host key changed: polling stopped", "host_id", h.ID, "address", h.Address, "fingerprint", hk.Fingerprint)
			p.Sink.HostKeyChanged(rctx, h, hk.Fingerprint)
		}
	}
	return c, err
}

// Test connects to a host and runs CmdTest, under the same host key rules
// as polls. It fails with ErrBusy while the host is being polled.
func (p *Poller) Test(ctx context.Context, h *store.SSHHost) error {
	if !p.acquire(h.ID) {
		return ErrBusy
	}
	defer p.release(h.ID)
	ctx, cancel := context.WithTimeout(ctx, DialTimeout+CommandTimeout)
	defer cancel()
	c, err := p.connect(ctx, h)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	out, err := Run(ctx, c, CmdTest)
	if err != nil {
		return err
	}
	if out.Exit != 0 {
		return errors.New("the test command failed: " + failure(out))
	}
	return nil
}

// Message is an error as stored and shown: one line of plain text, at
// most 500 bytes.
func Message(err error) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(err.Error(), "?"))
	s = strings.TrimSpace(s)
	if len(s) > maxMessage {
		s = strings.ToValidUTF8(s[:maxMessage], "")
	}
	return s
}
