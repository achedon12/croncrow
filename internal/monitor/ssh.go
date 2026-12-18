package monitor

import (
	"context"
	"fmt"

	"github.com/achedon12/croncrow/internal/store"
)

// OnHostKeyChanged reports an SSH host that presented another host key
// than the confirmed one: polling stops until an admin confirms the new
// key, so the host is flagged offline at once (and reported back online
// by the first poll after that). Polling stops at the first mismatch, so
// this is reported once per change.
func (m *Monitor) OnHostKeyChanged(ctx context.Context, h *store.Host, fingerprint string) {
	if !h.Offline {
		if err := m.Store.SetHostOffline(ctx, h.ID); err != nil {
			m.log().Error("host offline", "err", err)
		}
	}
	m.raise(ctx, &store.Alert{
		Type: store.AlertOffline, HostID: ptr(h.ID), Hostname: h.Hostname,
		Title: fmt.Sprintf("%s: SSH host key changed", h.Hostname),
		Message: fmt.Sprintf("%s presented another SSH host key (%s) than the one confirmed. Polling is stopped until an admin checks it and confirms it in Croncrow: the machine may have been reinstalled, or the connection intercepted.",
			h.Hostname, fingerprint),
	}, true, fmt.Sprintf("/hosts/%d", h.ID))
}
