package agent

import (
	"errors"
	"sync"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/selfupdate"
)

// ErrRestart is returned by Run once a self-update has put the new binary
// in place: the caller starts it.
var ErrRestart = errors.New("restarting to run the updated binary")

// restartSignal is closed when a restart is requested.
type restartSignal struct {
	once sync.Once
	ch   chan struct{}
}

func (r *restartSignal) channel() chan struct{} {
	r.once.Do(func() { r.ch = make(chan struct{}) })
	return r.ch
}

// RequestRestart makes Run return ErrRestart after the current cycle.
func (a *Agent) RequestRestart() {
	ch := a.restart.channel()
	select {
	case <-ch:
	default:
		close(ch)
	}
}

// selfUpdate handles a self_update instruction: the update runs in the
// background, its progress goes out with the next heartbeats.
func (a *Agent) selfUpdate(in protocol.Instruction) protocol.InstructionResult {
	if !a.Config.SelfUpdate {
		return protocol.InstructionResult{Error: "self-update is disabled in the agent configuration (self_update: false)"}
	}
	if a.Updater == nil {
		return protocol.InstructionResult{Error: "self-update is not available on this agent"}
	}
	if !selfupdate.ValidVersion(in.Version) {
		return protocol.InstructionResult{Error: "invalid version"}
	}
	if err := a.Updater.Start(in.Version); err != nil {
		return protocol.InstructionResult{Error: err.Error()}
	}
	return protocol.InstructionResult{OK: true}
}
