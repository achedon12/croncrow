package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"time"

	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// SSH hosts: hosts the server polls over SSH, without an agent. Their
// private keys are sealed with CRONCROW_SECRET_KEY and never leave the
// server: responses, logs and the audit log only ever show the public key
// and its fingerprint. Without the secret key, every route answers 409.

const sshOff = "SSH hosts are turned off: set CRONCROW_SECRET_KEY to 32 random bytes (openssl rand -base64 32) and restart the server"

type sshHostDTO struct {
	ID              int64      `json:"id"`
	Hostname        string     `json:"hostname"`
	Address         string     `json:"address"`
	Port            int        `json:"port"`
	Username        string     `json:"username"`
	PublicKey       string     `json:"public_key"`
	KeyFingerprint  string     `json:"key_fingerprint"`
	KeyType         string     `json:"key_type"`
	IntervalSeconds int        `json:"interval_seconds"`
	HostKey         string     `json:"host_key"`
	PendingHostKey  string     `json:"pending_host_key"`
	Status          string     `json:"status"`
	LastPollAt      *time.Time `json:"last_poll_at"`
	LastSuccessAt   *time.Time `json:"last_success_at"`
	LastError       string     `json:"last_error"`
	LastWarning     string     `json:"last_warning"`
	LastDurationMs  *int64     `json:"last_duration_ms"`
	CreatedAt       time.Time  `json:"created_at"`
	TeamID          int64      `json:"team_id"`
}

// sshStatus sums up where a host stands: new (never reached),
// host_key_pending (its key waits for an admin), host_key_changed,
// waiting (confirmed, not polled since), error or ok.
func sshStatus(h *store.SSHHost) string {
	switch {
	case h.HostKeyChanged:
		return "host_key_changed"
	case h.HostKey == "" && h.PendingHostKey != "":
		return "host_key_pending"
	case h.HostKey == "" && h.LastError == "":
		return "new"
	case h.LastError != "":
		return "error"
	case h.LastSuccessAt != nil:
		return "ok"
	}
	return "waiting"
}

func toSSHHost(h *store.SSHHost) sshHostDTO {
	return sshHostDTO{
		ID: h.ID, Hostname: h.Hostname, Address: h.Address, Port: h.Port, Username: h.Username,
		PublicKey: h.PublicKey, KeyFingerprint: h.KeyFingerprint, KeyType: h.KeyType, IntervalSeconds: h.IntervalSeconds,
		HostKey: h.HostKey, PendingHostKey: h.PendingHostKey, Status: sshStatus(h),
		LastPollAt: h.LastPollAt, LastSuccessAt: h.LastSuccessAt, LastError: h.LastError, LastWarning: h.LastWarning,
		LastDurationMs: h.LastDurationMs, CreatedAt: h.CreatedAt, TeamID: h.TeamID,
	}
}

// sshPoller returns the poller, nil when CRONCROW_SECRET_KEY is not set.
func (s *Server) sshPoller() *sshpoll.Poller {
	s.sshOnce.Do(func() {
		if s.Config.SecretKey == nil {
			return
		}
		sealer, err := sshpoll.NewSealer(s.Config.SecretKey)
		if err != nil {
			s.Log.Error("ssh hosts turned off", "err", err)
			return
		}
		s.ssh = &sshpoll.Poller{Store: s.Store, Sealer: sealer, Sink: sshSink{s}, Log: s.Log, CheckIP: s.Config.Notify.CheckIP}
	})
	return s.ssh
}

// RunSSH polls the SSH hosts until ctx is done; it returns at once when
// they are turned off.
func (s *Server) RunSSH(ctx context.Context) {
	if p := s.sshPoller(); p != nil {
		p.Run(ctx)
	}
}

// sshOn answers 409 when SSH hosts are turned off.
func (s *Server) sshOn(w http.ResponseWriter) (*sshpoll.Poller, bool) {
	p := s.sshPoller()
	if p == nil {
		writeError(w, http.StatusConflict, sshOff)
	}
	return p, p != nil
}

func (s *Server) listSSHHosts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sshOn(w); !ok {
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	hosts, err := s.Store.SSHHosts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]sshHostDTO, 0, len(hosts))
	for i := range hosts {
		if c.sees(hosts[i].TeamID) {
			out = append(out, toSSHHost(&hosts[i]))
		}
	}
	writeJSON(w, http.StatusOK, paged[sshHostDTO]{Items: out, Total: len(out)})
}

// sshHost loads the host of the path, if the caller's role in its team is
// at least need, answering 404 or 403 itself.
func (s *Server) sshHost(w http.ResponseWriter, r *http.Request, need string) (*store.SSHHost, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	h, err := s.Store.SSHHostByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "SSH host not found")
		return nil, false
	}
	if !s.allow(w, r, h.TeamID, need, "SSH host") {
		return nil, false
	}
	return h, true
}

func (s *Server) getSSHHost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sshOn(w); !ok {
		return
	}
	if h, ok := s.sshHost(w, r, store.TeamViewer); ok {
		writeJSON(w, http.StatusOK, toSSHHost(h))
	}
}

type sshHostBody struct {
	Address         *string `json:"address"`
	Port            *int    `json:"port"`
	Username        *string `json:"username"`
	PrivateKey      *string `json:"private_key"`
	GenerateKey     bool    `json:"generate_key"`
	IntervalSeconds *int    `json:"interval_seconds"`
	// TeamID: the team of a new host.
	TeamID *int64 `json:"team_id"`
}

var (
	sshHostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	sshUsername = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
)

// applySSHBody checks a body and applies it to h. The key, when the body sets
// one, comes back sealed into h, with a line for the audit log.
func (s *Server) applySSHBody(p *sshpoll.Poller, b *sshHostBody, h *store.SSHHost) (keyNote string, err error) {
	if b.Address != nil {
		h.Address = *b.Address
	}
	if b.Port != nil {
		h.Port = *b.Port
	}
	if b.Username != nil {
		h.Username = *b.Username
	}
	if b.IntervalSeconds != nil {
		h.IntervalSeconds = *b.IntervalSeconds
	}
	if ip, perr := netip.ParseAddr(h.Address); perr == nil {
		if ip.Zone() != "" {
			return "", errors.New("address: no zone, please")
		}
		if s.Config.Notify.CheckIP(net.IP(ip.AsSlice())) != nil {
			return "", errors.New("address: this address is refused (link-local, metadata, or by CRONCROW_NOTIFY_ALLOW_LOOPBACK / CRONCROW_NOTIFY_BLOCK_PRIVATE)")
		}
	} else if !sshHostname.MatchString(h.Address) {
		return "", errors.New("address: a host name or an IP address")
	}
	if h.Port < 1 || h.Port > 65535 {
		return "", errors.New("port: 1 to 65535")
	}
	if !sshUsername.MatchString(h.Username) {
		return "", errors.New("username: 1 to 64 letters, digits, . _ or -")
	}
	if h.IntervalSeconds < sshpoll.MinInterval || h.IntervalSeconds > sshpoll.MaxInterval {
		return "", fmt.Errorf("interval_seconds: %d to %d", sshpoll.MinInterval, sshpoll.MaxInterval)
	}
	var key *sshpoll.Key
	switch {
	case b.GenerateKey && b.PrivateKey != nil:
		return "", errors.New("give private_key or generate_key, not both")
	case b.GenerateKey:
		if key, err = sshpoll.GenerateKey(); err != nil {
			return "", err
		}
		keyNote = "key: generated " + key.Type + " " + key.Fingerprint
	case b.PrivateKey != nil:
		if key, err = sshpoll.ParsePrivateKey(*b.PrivateKey); err != nil {
			return "", fmt.Errorf("private_key: %w", err)
		}
		keyNote = "key: pasted " + key.Type + " " + key.Fingerprint
	case h.PrivateKey == nil:
		return "", errors.New("give private_key, or generate_key: true")
	}
	if key != nil {
		if h.PrivateKey, err = p.Sealer.Seal(key.PEM); err != nil {
			return "", err
		}
		h.PublicKey, h.KeyFingerprint, h.KeyType = key.PublicKey, key.Fingerprint, key.Type
	}
	return keyNote, nil
}

// sshAudit fills the audit entry of a change of h.
func sshAudit(r *http.Request, h *store.SSHHost, keyNote string) {
	auditTarget(r, "ssh_host", h.ID, h.Address)
	auditDetail(r, "address: %s port %d, user %s, every %d s", h.Address, h.Port, h.Username, h.IntervalSeconds)
	if keyNote != "" {
		auditDetail(r, "%s", keyNote)
	}
}

func (s *Server) createSSHHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.sshOn(w)
	if !ok {
		return
	}
	var b sshHostBody
	if !readJSON(w, r, 32*1024, &b) {
		return
	}
	n, err := s.Store.CountSSHHosts(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n >= sshpoll.MaxHosts {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many SSH hosts (at most %d)", sshpoll.MaxHosts))
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamAdmin)
	if !ok {
		return
	}
	h := &store.SSHHost{Port: 22, IntervalSeconds: 300, TeamID: team}
	if b.Address == nil || b.Username == nil {
		writeError(w, http.StatusBadRequest, "address and username are required")
		return
	}
	keyNote, err := s.applySSHBody(p, &b, h)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.Store.CreateSSHHost(r.Context(), h)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sshAudit(r, created, keyNote)
	p.Kick()
	writeJSON(w, http.StatusCreated, toSSHHost(created))
}

func (s *Server) patchSSHHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.sshOn(w)
	if !ok {
		return
	}
	h, ok := s.sshHost(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b sshHostBody
	if !readJSON(w, r, 32*1024, &b) {
		return
	}
	keyNote, err := s.applySSHBody(p, &b, h)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.UpdateSSHHost(r.Context(), h); err != nil {
		s.internalError(w, r, err)
		return
	}
	if h, err = s.Store.SSHHostByID(r.Context(), h.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	sshAudit(r, h, keyNote)
	p.Kick()
	writeJSON(w, http.StatusOK, toSSHHost(h))
}

func (s *Server) deleteSSHHost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sshOn(w); !ok {
		return
	}
	h, ok := s.sshHost(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	done, err := s.removeHost(w, r, &store.Host{ID: h.ID, TeamID: h.TeamID, Hostname: h.Hostname, SSH: true}, h.Address)
	if !done {
		return
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "ssh_host", h.ID, h.Address)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) confirmSSHHostKey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.sshOn(w)
	if !ok {
		return
	}
	h, ok := s.sshHost(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b struct {
		Fingerprint string `json:"fingerprint"`
	}
	if !readJSON(w, r, 4096, &b) {
		return
	}
	if b.Fingerprint == "" || len(b.Fingerprint) > 100 {
		writeError(w, http.StatusBadRequest, "fingerprint: the SHA256:… fingerprint being confirmed")
		return
	}
	if err := s.Store.ConfirmSSHHostKey(r.Context(), h.ID, b.Fingerprint); err != nil {
		if errors.Is(err, store.ErrHostKeyMismatch) {
			writeError(w, http.StatusConflict, "this is not the host key the host presented: test the connection again and compare")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "ssh_host", h.ID, h.Address)
	auditDetail(r, "host key: %s", b.Fingerprint)
	if h, err := s.Store.SSHHostByID(r.Context(), h.ID); err == nil {
		p.Kick()
		writeJSON(w, http.StatusOK, toSSHHost(h))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testSSHHost(w http.ResponseWriter, r *http.Request) {
	p, ok := s.sshOn(w)
	if !ok {
		return
	}
	h, ok := s.sshHost(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	err := p.Test(r.Context(), h)
	if errors.Is(err, sshpoll.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	res := struct {
		OK    bool       `json:"ok"`
		Error string     `json:"error,omitempty"`
		Host  sshHostDTO `json:"host"`
	}{OK: err == nil}
	if err != nil {
		res.Error = sshpoll.Message(err)
	}
	auditTarget(r, "ssh_host", h.ID, h.Address)
	if res.OK {
		auditDetail(r, "connection works")
	} else {
		auditDetail(r, "connection failed: %s", res.Error)
	}
	if fresh, err := s.Store.SSHHostByID(r.Context(), h.ID); err == nil {
		h = fresh
	}
	res.Host = toSSHHost(h)
	writeJSON(w, http.StatusOK, res)
}

// sshSink stores what polls find, like an agent's heartbeat, inventory
// and events.
type sshSink struct{ s *Server }

func (k sshSink) Apply(ctx context.Context, h *store.SSHHost, res *sshpoll.Result) error {
	s := k.s
	if len(res.Jobs) > maxInventoryJobs {
		return fmt.Errorf("too many jobs (%d, at most %d)", len(res.Jobs), maxInventoryJobs)
	}
	cleanHostInfo(&res.Host)
	if err := s.syncJobs(ctx, h.ID, res.Jobs); err != nil {
		return err
	}
	if _, err := s.storeRuns(ctx, h.ID, "", res.Runs, true); err != nil {
		return err
	}
	// Last: the missed run check never looks past this time, and the
	// runs up to it are stored now.
	wasOffline, err := s.Store.Heartbeat(ctx, h.ID, res.Host, 0, h.Address)
	if err != nil {
		return err
	}
	// The first poll brings a new host online: nothing to report.
	if wasOffline && h.LastSuccessAt != nil {
		if host, err := s.Store.HostByID(ctx, h.ID); err == nil {
			s.Monitor.OnHostBack(ctx, host)
		}
	}
	return nil
}

func (k sshSink) HostKeyChanged(ctx context.Context, h *store.SSHHost, fingerprint string) {
	if host, err := k.s.Store.HostByID(ctx, h.ID); err == nil {
		k.s.Monitor.OnHostKeyChanged(ctx, host, fingerprint)
	}
}
