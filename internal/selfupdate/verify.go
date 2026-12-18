package selfupdate

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/golang/snappy"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"

	"github.com/achedon12/croncrow/internal/version"
)

// What a release's build provenance must say.
const (
	// AttestationsAPI lists the attestations of a digest, before
	// "sha256:<hex>".
	AttestationsAPI = "https://api.github.com/repos/" + Repository + "/attestations/"
	// Issuer is the OIDC issuer of GitHub Actions, in the signing
	// certificate.
	Issuer = "https://token.actions.githubusercontent.com"
	// WorkflowIdentity is the release workflow, before the tag: the
	// certificate's subject must be this workflow run for "v<version>".
	WorkflowIdentity = "https://github.com/" + Repository + "/.github/workflows/release.yml@refs/tags/v"
	// ProvenancePredicate is the SLSA provenance attest-build-provenance
	// signs.
	ProvenancePredicate = "https://slsa.dev/provenance/v1"
	maxAttestationBytes = 16 << 20
	maxAttestations     = 20
)

// Sigstore verifies the build provenance GitHub keeps for every file of a
// release (actions/attest-build-provenance in release.yml): a Sigstore
// bundle whose Fulcio certificate was issued to the release workflow run
// of the version's tag, logged in Rekor, over an in-toto statement whose
// subject is the binary's digest. It is checked against the Sigstore
// public-good trusted root, kept up to date through TUF.
type Sigstore struct {
	Client *http.Client
	// CacheDir keeps the TUF metadata of the trusted root.
	CacheDir string
	// API replaces AttestationsAPI in tests.
	API string
}

type attestations struct {
	Attestations []struct {
		Bundle    json.RawMessage `json:"bundle"`
		BundleURL string          `json:"bundle_url"`
	} `json:"attestations"`
}

// Verify implements Verifier.
func (s *Sigstore) Verify(ctx context.Context, digest [32]byte, release string) error {
	if !ValidVersion(release) {
		return errors.New("invalid version")
	}
	bundles, err := s.fetch(ctx, digest)
	if err != nil {
		return err
	}
	opts := tuf.DefaultOptions().WithCachePath(filepath.Join(s.CacheDir, "sigstore-tuf"))
	opts.Context = ctx
	trusted, err := root.FetchTrustedRootWithOptions(opts)
	if err != nil {
		return fmt.Errorf("sigstore trusted root: %w", err)
	}
	v, err := verify.NewVerifier(trusted, verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return err
	}
	return VerifyBundles(v, bundles, digest, release)
}

// SignedEntityVerifier is the part of sigstore-go's verifier used here.
type SignedEntityVerifier interface {
	Verify(entity verify.SignedEntity, pb verify.PolicyBuilder) (*verify.VerificationResult, error)
}

// VerifyBundles accepts the digest when one of the bundles verifies (see
// VerifyEntities).
func VerifyBundles(v SignedEntityVerifier, bundles [][]byte, digest [32]byte, release string) error {
	var entities []verify.SignedEntity
	var bad error
	for _, raw := range bundles {
		b := &bundle.Bundle{}
		if err := b.UnmarshalJSON(raw); err != nil {
			bad = err
			continue
		}
		entities = append(entities, b)
	}
	if len(entities) == 0 && bad != nil {
		return bad
	}
	return VerifyEntities(v, entities, digest, release)
}

// VerifyEntities accepts the digest when one of the signed entities
// verifies with the release workflow's identity for release (the
// workflow file, the tag, GitHub's OIDC issuer) and attests a SLSA
// provenance whose subject is that digest.
func VerifyEntities(v SignedEntityVerifier, entities []verify.SignedEntity, digest [32]byte, release string) error {
	id, err := verify.NewShortCertificateIdentity(Issuer, "", WorkflowIdentity+release, "")
	if err != nil {
		return err
	}
	policy := verify.NewPolicy(verify.WithArtifactDigest("sha256", digest[:]), verify.WithCertificateIdentity(id))
	last := errors.New("no attestation found for this binary")
	for _, e := range entities {
		res, err := v.Verify(e, policy)
		if err != nil {
			last = err
			continue
		}
		if res.Statement == nil || res.Statement.GetPredicateType() != ProvenancePredicate {
			last = errors.New("the attestation is not a build provenance")
			continue
		}
		return nil
	}
	return last
}

// fetch returns the Sigstore bundles GitHub keeps for the digest.
func (s *Sigstore) fetch(ctx context.Context, digest [32]byte) ([][]byte, error) {
	api := s.API
	if api == "" {
		api = AttestationsAPI
	}
	client := s.Client
	if client == nil {
		client = NewHTTPClient()
	}
	var buf bytes.Buffer
	if err := getAPI(ctx, client, api+"sha256:"+hex.EncodeToString(digest[:]), &buf); err != nil {
		return nil, fmt.Errorf("attestations: %w", err)
	}
	var list attestations
	if err := json.Unmarshal(buf.Bytes(), &list); err != nil {
		return nil, fmt.Errorf("attestations: %w", err)
	}
	var out [][]byte
	for i, a := range list.Attestations {
		if i >= maxAttestations {
			break
		}
		switch {
		case len(a.Bundle) > 0 && string(a.Bundle) != "null":
			out = append(out, a.Bundle)
		case a.BundleURL != "":
			// Large bundles are only linked, snappy-compressed.
			b, err := s.fetchBundle(ctx, client, a.BundleURL)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *Sigstore) fetchBundle(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !(u.Host == "github.com" || strings.HasSuffix(u.Host, ".githubusercontent.com") ||
		strings.HasSuffix(u.Host, ".github.com")) {
		return nil, fmt.Errorf("attestations: unexpected bundle URL host %q", u.Host)
	}
	var buf bytes.Buffer
	if err := get(ctx, client, raw, &buf, maxAttestationBytes); err != nil {
		return nil, fmt.Errorf("attestation bundle: %w", err)
	}
	n, err := snappy.DecodedLen(buf.Bytes())
	if err != nil || n > maxAttestationBytes {
		return nil, errors.New("attestation bundle: invalid or too large")
	}
	return snappy.Decode(nil, buf.Bytes())
}

// getAPI fetches a GitHub API document.
func getAPI(ctx context.Context, client *http.Client, raw string, buf *bytes.Buffer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "croncrow-agent/"+version.Version)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", raw, resp.Status)
	}
	_, err = buf.ReadFrom(io.LimitReader(resp.Body, maxAttestationBytes+1))
	if err == nil && buf.Len() > maxAttestationBytes {
		err = errors.New("response too large")
	}
	return err
}
