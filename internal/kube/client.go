// Package kube reads the CronJobs of a Kubernetes cluster and the Jobs
// they start, through the Kubernetes API, with plain read-only HTTP
// requests (no client library): the agent's cluster mode.
package kube

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// ServiceAccountDir is where Kubernetes mounts the pod's ServiceAccount
// token and the cluster's CA certificate.
const ServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// maxResponse bounds one API response (a page of a list, a version).
const maxResponse = 16 << 20

// Client makes GET requests to the Kubernetes API. The token is read from
// its file before each request: Kubernetes rotates projected tokens.
type Client struct {
	BaseURL   string // https://host:port
	TokenFile string
	HTTP      *http.Client
}

// InCluster returns a client for the API server of the cluster the pod
// runs in, from the environment Kubernetes sets and the ServiceAccount
// files.
func InCluster() (*Client, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, errors.New("not running in a Kubernetes pod (KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT are not set)")
	}
	ca, err := os.ReadFile(filepath.Join(ServiceAccountDir, "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("cluster CA certificate: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("cluster CA certificate: no certificate found")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &Client{
		BaseURL:   "https://" + net.JoinHostPort(host, port),
		TokenFile: filepath.Join(ServiceAccountDir, "token"),
		HTTP:      NewHTTPClient(tr),
	}, nil
}

// NewHTTPClient returns an HTTP client that only sends GET requests and
// never follows redirects (the token goes to the API server only).
func NewHTTPClient(tr http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: getOnly{tr},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// getOnly refuses any request but GET: the agent only reads the cluster.
type getOnly struct{ next http.RoundTripper }

func (t getOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet {
		return nil, fmt.Errorf("kube: %s refused, the agent only reads", r.Method)
	}
	return t.next.RoundTrip(r)
}

// APIError is a non-2xx answer of the API server.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("kubernetes API answered %d: %s", e.Status, e.Message)
}

// IsGone reports a 410 Gone: a list continuation token that expired.
func IsGone(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusGone
}

// get fetches path with query q, and fails when the body is over limit
// bytes.
func (c *Client) get(ctx context.Context, path string, q url.Values, limit int64) ([]byte, error) {
	data, err := c.fetch(ctx, path, q, limit)
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("kube: response to %s over %d bytes", path, limit)
	}
	return data, err
}

// fetch fetches path with query q: at most limit+1 bytes of the body.
func (c *Client) fetch(ctx context.Context, path string, q url.Values, limit int64) ([]byte, error) {
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	tok, err := os.ReadFile(c.TokenFile)
	if err != nil {
		return nil, fmt.Errorf("ServiceAccount token: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var st struct {
			Message string `json:"message"`
		}
		msg := http.StatusText(resp.StatusCode)
		if json.Unmarshal(data, &st) == nil && st.Message != "" {
			msg = st.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	return data, nil
}

// listPage is the size of one page of a list.
const listPage = 250

// maxListItems bounds a whole list (every page).
const maxListItems = 20000

// list reads every page of a list into items, calling add for each page.
// An expired continuation token (410 Gone) restarts the list once.
func list[T any](ctx context.Context, c *Client, path string, q url.Values, add func([]T)) error {
	for attempt := 0; ; attempt++ {
		err := listOnce(ctx, c, path, q, add)
		if err == nil || !IsGone(err) || attempt > 0 {
			return err
		}
	}
}

func listOnce[T any](ctx context.Context, c *Client, path string, q url.Values, add func([]T)) error {
	var pages [][]T
	cont, n := "", 0
	for {
		v := url.Values{}
		for k, vs := range q {
			v[k] = vs
		}
		v.Set("limit", fmt.Sprint(listPage))
		if cont != "" {
			v.Set("continue", cont)
		}
		data, err := c.get(ctx, path, v, maxResponse)
		if err != nil {
			return err
		}
		var page struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []T `json:"items"`
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return fmt.Errorf("kube: %s: %w", path, err)
		}
		pages = append(pages, page.Items)
		n += len(page.Items)
		if n > maxListItems {
			return fmt.Errorf("kube: %s: more than %d items", path, maxListItems)
		}
		if page.Metadata.Continue == "" {
			break
		}
		cont = page.Metadata.Continue
	}
	// Only a complete list is used: a restart must not add items twice.
	for _, p := range pages {
		add(p)
	}
	return nil
}

// Version returns the API server's version, e.g. "v1.31.2".
func (c *Client) Version(ctx context.Context) (string, error) {
	data, err := c.get(ctx, "/version", nil, 64<<10)
	if err != nil {
		return "", err
	}
	var v struct {
		GitVersion string `json:"gitVersion"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	return v.GitVersion, nil
}
