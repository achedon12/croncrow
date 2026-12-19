package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

// Client talks to the server's agent API.
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewClient returns a client with sane timeouts. It never follows
// redirects: the API key and job output go to the configured server only,
// and a redirect is reported as an error (an HTTPError with its 3xx
// status).
func NewClient(baseURL, apiKey string) *Client {
	return &Client{BaseURL: baseURL, APIKey: apiKey, HTTP: &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// HTTPError is returned for non-2xx answers.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("server answered %d: %s", e.Status, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+protocol.APIPrefix+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e protocol.ErrorResponse
		msg := http.StatusText(resp.StatusCode)
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		return &HTTPError{Status: resp.StatusCode, Message: msg}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Register exchanges an enrollment token for an API key.
func (c *Client) Register(ctx context.Context, req protocol.RegisterRequest) (*protocol.RegisterResponse, error) {
	var resp protocol.RegisterResponse
	if err := c.do(ctx, http.MethodPost, "/register", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Heartbeat reports liveness and fetches instructions.
func (c *Client) Heartbeat(ctx context.Context, req protocol.HeartbeatRequest) (*protocol.HeartbeatResponse, error) {
	var resp protocol.HeartbeatResponse
	if err := c.do(ctx, http.MethodPost, "/heartbeat", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Inventory sends the full job list.
func (c *Client) Inventory(ctx context.Context, inv protocol.Inventory) error {
	return c.do(ctx, http.MethodPost, "/inventory", inv, nil)
}

// Events sends a batch of run events.
func (c *Client) Events(ctx context.Context, req protocol.EventsRequest) (*protocol.EventsResponse, error) {
	var resp protocol.EventsResponse
	if err := c.do(ctx, http.MethodPost, "/events", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Output sends a chunk of a running run's output (0.7.0) for the live
// view.
func (c *Client) Output(ctx context.Context, runID string, chunk protocol.OutputChunk) error {
	return c.do(ctx, http.MethodPost, "/runs/"+url.PathEscape(runID)+"/output", chunk, nil)
}

// InstructionResult reports the outcome of an instruction.
func (c *Client) InstructionResult(ctx context.Context, id int64, res protocol.InstructionResult) error {
	return c.do(ctx, http.MethodPost, "/instructions/"+strconv.FormatInt(id, 10)+"/result", res, nil)
}
