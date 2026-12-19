package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// client talks to the API with a token. The token is only ever sent in
// the Authorization header: never printed, never in an error.
type client struct {
	base, token string
	http        *http.Client
	out, errOut io.Writer
	in          io.Reader
	json        bool
	loc         *time.Location
	poll        time.Duration
	// tty: stdout is a terminal.
	tty bool
	// getenv reads the environment (the import commands' --api-key-env).
	getenv func(string) string
}

// apiError is an answer of the server that is not a success.
type apiError struct {
	status   int
	msg      string
	problems []string
}

func (e *apiError) Error() string { return e.msg }

// maxResponse bounds what is read of an answer.
const maxResponse = 32 << 20

// do sends a request and returns the body of a 2xx answer.
func (c *client) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "croncrow-cli/"+version.Version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("cannot reach %s: %v", c.base, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return data, nil
	}
	ae := &apiError{status: res.StatusCode}
	var e struct {
		Error    string   `json:"error"`
		Problems []string `json:"problems"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		ae.msg, ae.problems = e.Error, e.Problems
	} else {
		ae.msg = fmt.Sprintf("the server answered %s", res.Status)
	}
	switch res.StatusCode {
	case http.StatusUnauthorized:
		ae.msg += " (check the API token)"
	case http.StatusForbidden:
		if strings.Contains(ae.msg, "scope") {
			ae.msg += " (an admin can create a token with it)"
		}
	}
	return nil, ae
}

// get decodes the JSON answer of a GET into v.
func (c *client) get(ctx context.Context, path string, v any) error {
	data, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// printJSON writes v indented.
func (c *client) printJSON(v any) error {
	enc := json.NewEncoder(c.out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// paged is a page of a list of the API.
type paged[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

// all reads every page of a list (at most 50 pages of 200): each item
// as the server sent it, and decoded.
func all[T any](ctx context.Context, c *client, path string, q url.Values) ([]json.RawMessage, []T, error) {
	var raw []json.RawMessage
	q.Set("per_page", "200")
	for page := 1; page <= 50; page++ {
		q.Set("page", fmt.Sprint(page))
		var p paged[json.RawMessage]
		if err := c.get(ctx, path+"?"+q.Encode(), &p); err != nil {
			return nil, nil, err
		}
		raw = append(raw, p.Items...)
		if len(p.Items) == 0 || len(raw) >= p.Total {
			break
		}
	}
	items, err := decode[T](raw)
	return raw, items, err
}

// decode decodes each item of a list.
func decode[T any](raw []json.RawMessage) ([]T, error) {
	out := make([]T, 0, len(raw))
	for _, r := range raw {
		var v T
		if err := json.Unmarshal(r, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
