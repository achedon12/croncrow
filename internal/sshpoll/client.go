package sshpoll

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

// Time and size limits of a poll.
const (
	DialTimeout    = 10 * time.Second
	CommandTimeout = 30 * time.Second
	PollTimeout    = 2 * time.Minute
	// MaxOutput is the most read from one command's standard output.
	MaxOutput = 4 << 20
	// maxStderr is the most kept of its error output, for messages.
	maxStderr = 512
)

// ErrTooLarge: a command wrote more than MaxOutput.
var ErrTooLarge = errors.New("output larger than 4 MiB")

// Target is a host to connect to.
type Target struct {
	Address  string
	Port     int
	Username string
	Signer   ssh.Signer
	// HostKey is the confirmed host key fingerprint ("SHA256:..."), empty
	// when none is.
	HostKey string
	// CheckIP refuses addresses (the server's outbound address policy);
	// nil allows all.
	CheckIP func(net.IP) error
}

// Dial connects and signs in, within DialTimeout. A host key other than
// the confirmed one fails with a *HostKeyError before the client key is
// offered.
func Dial(ctx context.Context, t Target) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	d := &net.Dialer{Timeout: DialTimeout}
	if t.CheckIP != nil {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if err := t.CheckIP(net.ParseIP(host)); err != nil {
				return fmt.Errorf("%s: %w", host, err)
			}
			return nil
		}
	}
	addr := net.JoinHostPort(t.Address, strconv.Itoa(t.Port))
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// The handshake shares the dial's deadline.
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	cfg := &ssh.ClientConfig{
		User:            t.Username,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(t.Signer)},
		HostKeyCallback: HostKeyCallback(t.HostKey),
		Timeout:         DialTimeout,
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if !stop() || err != nil {
		_ = conn.Close()
		var hk *HostKeyError
		if errors.As(err, &hk) {
			return nil, hk
		}
		if err == nil {
			err = ctx.Err()
		}
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// Output is what a command printed and how it ended.
type Output struct {
	Stdout []byte
	// Stderr: the start of the error output.
	Stderr string
	// Exit status; -1 when the command did not end normally.
	Exit int
}

// Run runs one command within CommandTimeout and reads at most MaxOutput
// of its output: past that, it stops the command and returns what was
// read with ErrTooLarge.
func Run(ctx context.Context, c *ssh.Client, cmd string) (*Output, error) {
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	sess, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()
	stdout, err := sess.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr limitedBuffer
	stderr.max = maxStderr
	sess.Stderr = &stderr
	if err := sess.Start(cmd); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, MaxOutput+1))
	res := &Output{Stdout: out, Exit: -1}
	if len(out) > MaxOutput {
		res.Stdout = out[:MaxOutput]
		_ = sess.Close()
		return res, ErrTooLarge
	}
	waitErr := sess.Wait()
	res.Stderr = stderr.String()
	if ctx.Err() != nil {
		return res, fmt.Errorf("command timed out after %s", CommandTimeout)
	}
	if readErr != nil {
		return res, readErr
	}
	var exit *ssh.ExitError
	switch {
	case waitErr == nil:
		res.Exit = 0
	case errors.As(waitErr, &exit):
		res.Exit = exit.ExitStatus()
	default:
		return res, waitErr
	}
	return res, nil
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
