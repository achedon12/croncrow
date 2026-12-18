package agent

import (
	"log/slog"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Windows has no inbox: jobs are never wrapped by the agent there, their
// runs come from the Task Scheduler's event log.

// Own is not supported on Windows.
func (s *Spool) Own() (*Spool, error) { return nil, errNotOnWindows }

type inboxSource struct {
	uid    uint32
	legacy bool
	files  []SpoolFile
}

func (*inboxSource) read(SpoolFile) (protocol.EventsRequest, uint32, error) {
	return protocol.EventsRequest{}, 0, errNotOnWindows
}

func (*inboxSource) remove(SpoolFile) {}

func (*inboxSource) hardLinked(SpoolFile) bool { return false }

func closeSources([]inboxSource) {}

func (a *Agent) inboxSources(*slog.Logger, time.Time) []inboxSource { return nil }
