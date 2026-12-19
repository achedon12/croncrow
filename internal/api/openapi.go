package api

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// openAPIDocument is the OpenAPI 3.1 description of every route of the
// route table, kept by hand next to the handlers: the tests check that
// both list the same routes with the same access levels.
//
//go:embed openapi.json
var openAPIDocument []byte

// openAPIVersion is the placeholder of info.version in the file, replaced
// with the server's version when served.
const openAPIVersion = `"version": "dev"`

// openAPIWithVersion is the document with info.version set to v.
func openAPIWithVersion(v string) []byte {
	q, _ := json.Marshal(v)
	return bytes.Replace(openAPIDocument, []byte(openAPIVersion), append([]byte(`"version": `), q...), 1)
}

var openAPIServed = sync.OnceValues(func() ([]byte, string) {
	doc := openAPIWithVersion(version.Version)
	sum := sha256.Sum256(doc)
	return doc, `"` + hex.EncodeToString(sum[:16]) + `"`
})

// openAPI serves the OpenAPI document. It holds no secret and is the same
// for everyone, so it is public, and cached by its hash.
func (s *Server) openAPI(w http.ResponseWriter, r *http.Request) {
	doc, etag := openAPIServed()
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(doc))
}
