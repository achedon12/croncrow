// Package sshtest is an in-process SSH server for tests: it accepts one
// client key and answers the commands it knows with fixed output.
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Reply is what a command prints and its exit status.
type Reply struct {
	Stdout string
	Stderr string
	Exit   int
}

// Server is a test SSH server on 127.0.0.1.
type Server struct {
	Addr string
	Port int

	mu       sync.Mutex
	replies  map[string]Reply
	commands []string
	hostKey  ssh.Signer
	client   ssh.PublicKey
	ln       net.Listener
}

// New starts a server that lets the holder of client's key in and answers
// replies (by exact command); other commands exit with 127.
func New(t testing.TB, client ssh.PublicKey, replies map[string]Reply) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{ln: ln, client: client, replies: replies}
	s.Addr = "127.0.0.1"
	s.Port = ln.Addr().(*net.TCPAddr).Port
	s.RotateHostKey(t)
	t.Cleanup(func() { _ = ln.Close() })
	go s.serve()
	return s
}

// RotateHostKey gives the server a new host key.
func (s *Server) RotateHostKey(t testing.TB) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.hostKey = signer
	s.mu.Unlock()
}

// HostKeyFingerprint is the SHA256 fingerprint of the current host key.
func (s *Server) HostKeyFingerprint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ssh.FingerprintSHA256(s.hostKey.PublicKey())
}

// Commands returns the commands received so far.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

func (s *Server) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	s.mu.Lock()
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) == string(s.client.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, ssh.ErrNoAuth
		},
	}
	cfg.AddHostKey(s.hostKey)
	s.mu.Unlock()
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sc.Close() }()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, requests, err := nc.Accept()
		if err != nil {
			return
		}
		go s.session(ch, requests)
	}
}

func (s *Server) session(ch ssh.Channel, requests <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	for req := range requests {
		if req.Type != "exec" || len(req.Payload) < 4 {
			_ = req.Reply(false, nil)
			continue
		}
		n := int(binary.BigEndian.Uint32(req.Payload))
		if n > len(req.Payload)-4 {
			_ = req.Reply(false, nil)
			continue
		}
		cmd := string(req.Payload[4 : 4+n])
		_ = req.Reply(true, nil)
		s.mu.Lock()
		s.commands = append(s.commands, cmd)
		r, ok := s.replies[cmd]
		s.mu.Unlock()
		if !ok {
			r = Reply{Stderr: "command not found", Exit: 127}
		}
		_, _ = ch.Write([]byte(r.Stdout))
		_, _ = ch.Stderr().Write([]byte(r.Stderr))
		status := make([]byte, 4)
		binary.BigEndian.PutUint32(status, uint32(r.Exit))
		_, _ = ch.SendRequest("exit-status", false, status)
		return
	}
}
