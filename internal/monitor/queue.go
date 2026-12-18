package monitor

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// delivery is one message for one channel.
type delivery struct {
	channel store.Channel
	msg     notify.Message
	hostID  *int64
}

func (d delivery) hostKey() string {
	if d.hostID != nil {
		return strconv.FormatInt(*d.hostID, 10)
	}
	return "host:" + d.msg.Hostname
}

// dropped counts the notifications of one host that did not fit in the
// queue, until a summary replaces them.
type dropped struct {
	hostname string
	hostID   *int64
	n        int
	kind     string                  // kind of the last dropped message
	channels map[int64]store.Channel // channels that missed something
}

// fairQueue holds pending notifications per host and hands them out in
// turn, so that a flood of alerts from one host cannot delay or crowd out
// those of the others. Each host may queue perHost messages and the
// queue size messages in all. What does not fit is counted, logged, and
// replaced by one summary per host and channel once there is room again:
// nothing is dropped silently.
type fairQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	size    int
	perHost int
	pending map[string][]delivery
	order   []string // hosts with pending messages, served in turn
	total   int
	dropped map[string]*dropped
}

func newFairQueue(size, perHost int) *fairQueue {
	if perHost > size {
		perHost = size
	}
	q := &fairQueue{size: size, perHost: perHost, pending: map[string][]delivery{}, dropped: map[string]*dropped{}}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// push queues d, or counts it as dropped and returns false.
func (q *fairQueue) push(d delivery) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	k := d.hostKey()
	if q.total >= q.size || len(q.pending[k]) >= q.perHost {
		dr := q.dropped[k]
		if dr == nil {
			dr = &dropped{hostname: d.msg.Hostname, hostID: d.hostID, channels: map[int64]store.Channel{}}
			q.dropped[k] = dr
		}
		dr.n++
		dr.kind = d.msg.Type
		dr.channels[d.channel.ID] = d.channel
		return false
	}
	q.add(k, d)
	return true
}

// add queues d without limits; the caller holds q.mu.
func (q *fairQueue) add(k string, d delivery) {
	if len(q.pending[k]) == 0 {
		q.order = append(q.order, k)
	}
	q.pending[k] = append(q.pending[k], d)
	q.total++
	q.cond.Signal()
}

// pop waits for a message, taking hosts in turn. It also returns the
// summaries due: hosts that lost messages and now have room again.
func (q *fairQueue) pop() (delivery, []*dropped) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.total == 0 {
		q.cond.Wait()
	}
	k := q.order[0]
	q.order = q.order[1:]
	d := q.pending[k][0]
	q.pending[k] = q.pending[k][1:]
	q.total--
	if len(q.pending[k]) > 0 {
		q.order = append(q.order, k) // back of the line
	} else {
		delete(q.pending, k)
	}
	var due []*dropped
	if q.total <= q.size/2 {
		for hk, dr := range q.dropped {
			if len(q.pending[hk]) <= q.perHost/2 {
				due = append(due, dr)
				delete(q.dropped, hk)
			}
		}
	}
	return d, due
}

// summarize records and queues one alert per host that lost
// notifications, for each channel that missed some. Summaries bypass the
// limits: there is at most one per host and channel.
func (m *Monitor) summarize(due []*dropped) {
	for _, dr := range due {
		host := dr.hostname
		if host == "" {
			host = "the server"
		}
		a := &store.Alert{
			Type: dr.kind, HostID: dr.hostID, Hostname: dr.hostname,
			Title:   fmt.Sprintf("%d notifications suppressed for %s", dr.n, host),
			Message: fmt.Sprintf("Too many alerts for %s at once: %d notifications were not sent. See the alerts list for what happened.", host, dr.n),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := m.Store.CreateAlert(ctx, a); err != nil {
			m.log().Error("alert not recorded", "err", err)
		}
		cancel()
		base := m.Settings(context.Background()).PublicURL
		msg := notify.Message{Type: a.Type, Title: a.Title, Text: a.Message, Hostname: dr.hostname, Time: a.CreatedAt, ServerURL: base, Link: "/alerts"}
		if base != "" {
			msg.URL = base + "/alerts"
		}
		m.queue.mu.Lock()
		for _, c := range dr.channels {
			d := delivery{channel: c, msg: msg, hostID: dr.hostID}
			m.wg.Add(1)
			m.queue.add(d.hostKey(), d)
		}
		m.queue.mu.Unlock()
	}
}
