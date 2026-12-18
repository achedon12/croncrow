// Package ofelia finds the jobs that Ofelia (a job scheduler for Docker)
// reads from container labels, and their runs in Ofelia's own logs,
// through the Docker Engine API on its unix socket. It only ever sends GET
// requests.
package ofelia

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// DefaultSocket is the Docker Engine's usual socket.
const DefaultSocket = "/var/run/docker.sock"

// Docker reads the Docker Engine API. Its HTTP client refuses every
// method but GET: reading containers and logs is all the agent does.
type Docker struct {
	// BaseURL is "http://docker" over the socket (an httptest URL in tests).
	BaseURL string
	HTTP    *http.Client
}

// NewDocker returns a client for the Engine listening on socket.
func NewDocker(socket string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    2,
		IdleConnTimeout: 90 * time.Second,
	}
	return &Docker{BaseURL: "http://docker", HTTP: NewHTTPClient(tr)}
}

// NewHTTPClient wraps a transport so that only GET requests go through.
func NewHTTPClient(tr http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: getOnly{tr},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type getOnly struct{ next http.RoundTripper }

func (t getOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		return nil, fmt.Errorf("docker: %s refused, the agent only reads", r.Method)
	}
	return t.next.RoundTrip(r)
}

// get fetches path: at most limit+1 bytes of the body.
func (d *Docker) get(ctx context.Context, path string, q url.Values, limit int64) ([]byte, error) {
	u := d.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string `json:"message"`
		}
		msg := http.StatusText(resp.StatusCode)
		if json.Unmarshal(data, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("docker answered %d: %s", resp.StatusCode, msg)
	}
	return data, nil
}

func (d *Docker) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	data, err := d.get(ctx, path, q, maxJSON)
	if err != nil {
		return err
	}
	if len(data) > maxJSON {
		return fmt.Errorf("docker: response to %s over %d bytes", path, maxJSON)
	}
	return json.Unmarshal(data, out)
}

const maxJSON = 16 << 20

// Container is an entry of GET /containers/json (docker ps).
type Container struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	Labels map[string]string `json:"Labels"`
	State  string            `json:"State"`
}

// Inspect is the part of GET /containers/{id}/json (docker inspect) the
// agent uses.
type Inspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Config struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
		Tty    bool              `json:"Tty"`
	} `json:"Config"`
}

// Containers lists the running containers.
func (d *Docker) Containers(ctx context.Context) ([]Container, error) {
	var out []Container
	err := d.getJSON(ctx, "/containers/json", nil, &out)
	return out, err
}

// Inspect returns a container's details.
func (d *Docker) Inspect(ctx context.Context, id string) (*Inspect, error) {
	var out Inspect
	if err := d.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Logs returns the end of a container's logs since a time (whole
// seconds), with Docker's timestamps, at most tail lines and limit bytes
// (cut at the end). tty says whether the container has a terminal: its
// logs are then not multiplexed.
func (d *Docker) Logs(ctx context.Context, id string, since time.Time, tail, limit int, tty bool) ([]byte, error) {
	q := url.Values{
		"stdout":     {"1"},
		"stderr":     {"1"},
		"timestamps": {"1"},
		"tail":       {fmt.Sprint(tail)},
	}
	if !since.IsZero() {
		q.Set("since", fmt.Sprint(since.Unix()))
	}
	data, err := d.get(ctx, "/containers/"+url.PathEscape(id)+"/logs", q, int64(limit))
	if err != nil {
		return nil, err
	}
	if !tty {
		data = demux(data)
	}
	if len(data) > limit {
		data = data[:limit]
	}
	return data, nil
}

// demux joins the frames of a multiplexed log stream (an 8-byte header:
// stream, three zero bytes, big-endian size). A stream that does not
// start with a header is returned as it is.
func demux(b []byte) []byte {
	if len(b) < 8 || b[0] > 2 || b[1] != 0 || b[2] != 0 || b[3] != 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for len(b) >= 8 {
		n := int(b[4])<<24 | int(b[5])<<16 | int(b[6])<<8 | int(b[7])
		b = b[8:]
		if n > len(b) {
			n = len(b) // the end was cut by the size limit
		}
		out = append(out, b[:n]...)
		b = b[n:]
	}
	return out
}
