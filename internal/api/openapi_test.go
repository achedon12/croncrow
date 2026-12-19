package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/version"
)

// openAPIMethods are the operations a path item may hold.
var openAPIMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// openAPIKeyOrder is the order of the keys of an operation in the file.
var openAPIKeyOrder = []string{"tags", "summary", "description", "operationId", "x-croncrow-access",
	"x-croncrow-scopes", "parameters", "requestBody", "responses", "security"}

var accessNames = map[access]string{accessPublic: "public", accessAgent: "agent", accessRead: "read",
	accessUser: "user", accessTeam: "team", accessAdmin: "admin"}

type openAPIOperation struct {
	method, path string
	op           map[string]any
	item         map[string]any
}

// loadOpenAPI decodes the embedded document and lists its operations by
// "METHOD /path".
func loadOpenAPI(t *testing.T) (map[string]any, map[string]openAPIOperation) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(openAPIDocument, &doc); err != nil {
		t.Fatalf("internal/api/openapi.json is not valid JSON: %v", err)
	}
	ops := map[string]openAPIOperation{}
	paths, _ := doc["paths"].(map[string]any)
	for path, v := range paths {
		item, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("paths[%q] is not an object", path)
		}
		for _, m := range openAPIMethods {
			if op, ok := item[m].(map[string]any); ok {
				key := strings.ToUpper(m) + " " + path
				ops[key] = openAPIOperation{method: m, path: path, op: op, item: item}
			}
		}
	}
	return doc, ops
}

// openAPIPattern is a route's pattern as an OpenAPI path: "{path...}"
// becomes "{path}".
func openAPIPattern(pattern string) string {
	return strings.ReplaceAll(pattern, "...}", "}")
}

// TestOpenAPIDocumentsEveryRoute checks that the document and the route
// table list the same routes, with the same access levels and token
// scopes.
func TestOpenAPIDocumentsEveryRoute(t *testing.T) {
	_, ops := loadOpenAPI(t)
	s := &Server{}
	routes := map[string]route{}
	for _, rt := range s.routes() {
		routes[openAPIPattern(rt.pattern)] = rt
	}
	var missing, stale []string
	for key := range routes {
		if _, ok := ops[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range ops {
		if _, ok := routes[key]; !ok {
			stale = append(stale, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("routes of routes() (internal/api/server.go) missing from internal/api/openapi.json: "+
			"add an operation for each under \"paths\" (see \"The OpenAPI document\" in CONTRIBUTING.md):\n\t%s",
			strings.Join(missing, "\n\t"))
	}
	if len(stale) > 0 {
		t.Errorf("operations of internal/api/openapi.json that are not routes of routes() (internal/api/server.go): "+
			"remove them, or fix their method or path:\n\t%s", strings.Join(stale, "\n\t"))
	}

	for key, rt := range routes {
		o, ok := ops[key]
		if !ok {
			continue
		}
		if got, want := o.op["x-croncrow-access"], accessNames[rt.access]; got != want {
			t.Errorf("%s: x-croncrow-access is %v, the route table says %q", key, got, want)
		}
		var want []string
		if rt.access == accessRead {
			want = append(want, "read")
		}
		if scope, ok := tokenScopes[rt.pattern]; ok {
			want = append(want, scope)
		}
		var got []string
		if v, ok := o.op["x-croncrow-scopes"]; ok {
			list, _ := v.([]any)
			if len(list) == 0 {
				t.Errorf("%s: x-croncrow-scopes must be a list of scopes, or left out", key)
			}
			for _, s := range list {
				str, _ := s.(string)
				got = append(got, str)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: x-croncrow-scopes is %v, API tokens may call it with %v", key, got, want)
		}
	}
}

// TestOpenAPIDocumentIsValid checks the rules of OpenAPI 3.1 the document
// could break by hand.
func TestOpenAPIDocumentIsValid(t *testing.T) {
	doc, ops := loadOpenAPI(t)
	if doc["openapi"] != "3.1.0" {
		t.Errorf("openapi is %v, want 3.1.0", doc["openapi"])
	}
	info, _ := doc["info"].(map[string]any)
	if info["title"] == "" || info["title"] == nil || info["version"] != "dev" {
		t.Errorf("info = %v: it needs a title, and the version placeholder \"dev\"", info)
	}
	if n := bytes.Count(openAPIDocument, []byte(openAPIVersion)); n != 1 {
		t.Errorf("%s appears %d times: only info.version may use it (it is replaced when served)", openAPIVersion, n)
	}

	declaredTags := map[string]bool{}
	tags, _ := doc["tags"].([]any)
	for _, v := range tags {
		tag, _ := v.(map[string]any)
		name, _ := tag["name"].(string)
		declaredTags[name] = true
	}
	components, _ := doc["components"].(map[string]any)
	schemes, _ := components["securitySchemes"].(map[string]any)

	pathParam := regexp.MustCompile(`\{([^}]+)\}`)
	statusCode := regexp.MustCompile(`^[1-5]([0-9][0-9]|XX)$`)
	opIDs := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(ops)) {
		o := ops[key]
		id, _ := o.op["operationId"].(string)
		if id == "" {
			t.Errorf("%s: no operationId", key)
		} else if other, ok := opIDs[id]; ok {
			t.Errorf("%s: operationId %q is %s's already", key, id, other)
		}
		opIDs[id] = key
		if s, _ := o.op["summary"].(string); s == "" {
			t.Errorf("%s: no summary", key)
		}
		opTags, _ := o.op["tags"].([]any)
		if len(opTags) == 0 {
			t.Errorf("%s: no tags", key)
		}
		for _, v := range opTags {
			if name, _ := v.(string); !declaredTags[name] {
				t.Errorf("%s: tag %v is not in the document's tags", key, v)
			}
		}

		responses, _ := o.op["responses"].(map[string]any)
		if len(responses) == 0 {
			t.Errorf("%s: no responses", key)
		}
		for code := range responses {
			if code != "default" && !statusCode.MatchString(code) {
				t.Errorf("%s: %q is not a status code", key, code)
			}
		}

		if _, ok := o.op["requestBody"]; ok && !slices.Contains([]string{"post", "put", "patch", "delete"}, o.method) {
			t.Errorf("%s: a request body on a %s", key, strings.ToUpper(o.method))
		}

		// Path parameters: exactly those of the template, each required.
		want := map[string]bool{}
		for _, m := range pathParam.FindAllStringSubmatch(o.path, -1) {
			want[m[1]] = true
		}
		got := map[string]bool{}
		seen := map[string]bool{}
		var params []any
		if list, ok := o.item["parameters"].([]any); ok {
			params = append(params, list...)
		}
		if list, ok := o.op["parameters"].([]any); ok {
			params = append(params, list...)
		}
		for _, v := range params {
			p, _ := v.(map[string]any)
			if r, ok := p["$ref"].(string); ok {
				resolved, err := openAPIRef(doc, r)
				if err != nil {
					continue // reported by the walk below
				}
				p, _ = resolved.(map[string]any)
			}
			name, _ := p["name"].(string)
			in, _ := p["in"].(string)
			if seen[in+" "+name] {
				t.Errorf("%s: parameter %s in %s declared twice", key, name, in)
			}
			seen[in+" "+name] = true
			if in != "path" {
				continue
			}
			got[name] = true
			if p["required"] != true {
				t.Errorf("%s: path parameter %s must be required", key, name)
			}
			if !want[name] {
				t.Errorf("%s: path parameter %s is not in the path", key, name)
			}
		}
		for name := range want {
			if !got[name] {
				t.Errorf("%s: path parameter %s is not declared", key, name)
			}
		}

		security, ok := o.op["security"].([]any)
		if !ok {
			t.Errorf("%s: no security (an empty list for a public route)", key)
		}
		for _, v := range security {
			req, _ := v.(map[string]any)
			for name := range req {
				if _, ok := schemes[name]; !ok {
					t.Errorf("%s: security scheme %s is not in components.securitySchemes", key, name)
				}
			}
		}
	}

	// Every $ref resolves.
	var walk func(at string, v any)
	walk = func(at string, v any) {
		switch v := v.(type) {
		case map[string]any:
			if r, ok := v["$ref"].(string); ok {
				if _, err := openAPIRef(doc, r); err != nil {
					t.Errorf("%s: $ref %s: %v", at, r, err)
				}
			}
			for k, child := range v {
				walk(at+"/"+k, child)
			}
		case []any:
			for i, child := range v {
				walk(at+"/"+strconv.Itoa(i), child)
			}
		}
	}
	walk("#", doc)
}

// openAPIRef follows a local reference ("#/components/schemas/Job").
func openAPIRef(doc map[string]any, ref string) (any, error) {
	rest, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return nil, fmt.Errorf("only references within the document are used")
	}
	var cur any = doc
	for _, part := range strings.Split(rest, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is not an object", part)
		}
		if cur, ok = m[part]; !ok {
			return nil, fmt.Errorf("no %s", part)
		}
	}
	return cur, nil
}

// TestOpenAPIDocumentIsTidy checks the file's layout: 2-space indents and
// the same key order in every operation.
func TestOpenAPIDocumentIsTidy(t *testing.T) {
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, openAPIDocument); err != nil {
		t.Fatal(err)
	}
	if err := json.Indent(&indented, compact.Bytes(), "", "  "); err != nil {
		t.Fatal(err)
	}
	indented.WriteByte('\n')
	if !bytes.Equal(indented.Bytes(), openAPIDocument) {
		t.Error("internal/api/openapi.json is not indented with 2 spaces, or does not end with one newline " +
			"(python3 -c 'import json,sys; print(json.dumps(json.load(sys.stdin), indent=2, ensure_ascii=False))' fixes it)")
	}

	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPIDocument, &doc); err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths {
		for method, raw := range item {
			if !slices.Contains(openAPIMethods, method) {
				continue
			}
			keys, err := objectKeys(raw)
			if err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			last := -1
			for _, k := range keys {
				i := slices.Index(openAPIKeyOrder, k)
				if i < 0 {
					t.Errorf("%s %s: unexpected key %q", strings.ToUpper(method), path, k)
					continue
				}
				if i < last {
					t.Errorf("%s %s: keys %v are not in the order %v", strings.ToUpper(method), path, keys, openAPIKeyOrder)
					break
				}
				last = i
			}
		}
	}
}

// objectKeys lists the keys of a JSON object in the order they are
// written.
func objectKeys(raw json.RawMessage) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, fmt.Errorf("not an object")
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func TestOpenAPIServed(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/openapi.json", nil)
	expect(t, r, http.StatusOK)
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]any `json:"paths"`
	}
	r.json(t, &doc)
	if doc.OpenAPI != "3.1.0" || doc.Info.Version != version.Version || len(doc.Paths) == 0 {
		t.Errorf("served document: openapi %q, version %q (want %q), %d paths", doc.OpenAPI, doc.Info.Version, version.Version, len(doc.Paths))
	}
	etag := r.header.Get("ETag")
	if etag == "" || r.header.Get("Cache-Control") != "no-cache" {
		t.Errorf("ETag %q, Cache-Control %q", etag, r.header.Get("Cache-Control"))
	}
	expect(t, e.do("GET", "/api/openapi.json", nil, "If-None-Match", etag), http.StatusNotModified)
}

func TestOpenAPIVersionInjected(t *testing.T) {
	var doc struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.Unmarshal(openAPIWithVersion("9.8.7"), &doc); err != nil || doc.Info.Version != "9.8.7" {
		t.Errorf("info.version = %q (%v), want the server's version", doc.Info.Version, err)
	}
}
