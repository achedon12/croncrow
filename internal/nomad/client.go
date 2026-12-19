// Package nomad reads the periodic jobs of a Nomad cluster and the child
// jobs their dispatcher launches, through Nomad's HTTP API, with plain
// read-only HTTP requests (no client library).
package nomad

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// maxResponse bounds one API response (a page of a list, a job).
const maxResponse = 16 << 20

// TLS is how the agent checks Nomad's certificate, and the certificate it
// shows when Nomad asks for one (verify_https_client).
type TLS struct {
	// CAFile: PEM certificates of the authorities that sign Nomad's
	// certificate; the system's when empty.
	CAFile string
	// CertFile and KeyFile: the agent's client certificate, both or none.
	// They are read again at each new connection, so a renewed
	// certificate is picked up.
	CertFile, KeyFile string
	// ServerName: the name Nomad's certificate is checked against, when
	// it is not the address's host (server.global.nomad).
	ServerName string
}

// Client makes GET requests to Nomad's HTTP API. The ACL token is read
// from its file before each request, so a new token is used as soon as
// the file changes; it is never part of an error.
type Client struct {
	BaseURL   string // https://host:port, without a trailing slash
	TokenFile string // "" when the cluster has no ACLs
	Region    string // "" for the agent's own region
	HTTP      *http.Client
}

// New returns a client for the API at address.
func New(address, tokenFile, region string, t TLS) (*Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: t.ServerName}
	if t.CAFile != "" {
		pem, err := os.ReadFile(t.CAFile)
		if err != nil {
			return nil, fmt.Errorf("nomad CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("nomad CA file: no certificate found")
		}
		cfg.RootCAs = pool
	}
	if t.CertFile != "" {
		if _, err := tls.LoadX509KeyPair(t.CertFile, t.KeyFile); err != nil {
			return nil, fmt.Errorf("nomad client certificate: %w", err)
		}
		cert, key := t.CertFile, t.KeyFile
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			c, err := tls.LoadX509KeyPair(cert, key)
			if err != nil {
				return nil, fmt.Errorf("nomad client certificate: %w", err)
			}
			return &c, nil
		}
	}
	tr.TLSClientConfig = cfg
	return &Client{BaseURL: strings.TrimRight(address, "/"), TokenFile: tokenFile, Region: region, HTTP: NewHTTPClient(tr)}, nil
}

// NewHTTPClient returns an HTTP client that only sends GET requests and
// never follows redirects (the token goes to the configured address
// only).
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
		return nil, fmt.Errorf("nomad: %s refused, the agent only reads", r.Method)
	}
	return t.next.RoundTrip(r)
}

// APIError is a non-2xx answer of Nomad.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("nomad API answered %d: %s", e.Status, e.Message)
}

// token reads the ACL token, "" without a token file.
func (c *Client) token() (string, error) {
	if c.TokenFile == "" {
		return "", nil
	}
	data, err := os.ReadFile(c.TokenFile)
	if err != nil {
		// The path only: the error of a read holds nothing of the file.
		return "", fmt.Errorf("nomad token file: %w", err)
	}
	tok := strings.TrimSpace(string(data))
	if tok == "" {
		return "", errors.New("nomad token file is empty")
	}
	return tok, nil
}

// get fetches path with query q and returns the body (at most limit
// bytes) and the X-Nomad-NextToken header of a paginated list.
func (c *Client) get(ctx context.Context, path string, q url.Values, limit int64) ([]byte, string, error) {
	v := url.Values{}
	for k, vs := range q {
		v[k] = vs
	}
	if c.Region != "" {
		v.Set("region", c.Region)
	}
	u := c.BaseURL + path
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	tok, err := c.token()
	if err != nil {
		return nil, "", err
	}
	if tok != "" {
		req.Header.Set("X-Nomad-Token", tok)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// Nomad answers errors in plain text ("Permission denied").
		msg := strings.TrimSpace(strings.ToValidUTF8(string(data), ""))
		if tok != "" {
			msg = strings.ReplaceAll(msg, tok, "[token]")
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, "", &APIError{Status: resp.StatusCode, Message: msg}
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("nomad: response to %s over %d bytes", path, limit)
	}
	return data, resp.Header.Get("X-Nomad-NextToken"), nil
}
