package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
)

// SCIM 2.0 provisioning (RFC 7643, RFC 7644) at /scim/v2: the identity
// provider creates, updates and disables accounts, and its groups give
// team memberships through the mappings set in Settings. The routes are
// public in the route table: each authenticates the SCIM token itself,
// never a session cookie nor an API token.
const (
	scimTokenPrefix    = "ccscim_"
	maxSCIMTokenLength = 128
	maxSCIMTokenName   = 100
	// maxSCIMText bounds every text attribute (userName, displayName…).
	maxSCIMText = 256
	// maxSCIMBody bounds a request body: a group of a thousand members
	// fits.
	maxSCIMBody = 1 << 20
	maxSCIMOps  = 100
	// maxSCIMEmails bounds the emails of a user.
	maxSCIMEmails = 20
	// maxSCIMFilter bounds a filter.
	maxSCIMFilter = 256
	// Paging: count is at most scimMaxCount, scimDefaultCount by
	// default.
	scimMaxCount     = 200
	scimDefaultCount = 100
	scimContentType  = "application/scim+json; charset=utf-8"
)

// The schemas and messages of RFC 7643 and RFC 7644.
const (
	scimSchemaUser     = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimSchemaGroup    = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimSchemaList     = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimSchemaError    = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimSchemaSPConfig = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	scimSchemaResType  = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	scimSchemaSchema   = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)

// scimError is an error in the SCIM format: its HTTP status, its scimType
// (RFC 7644 §3.12, "" for none) and a message that never holds a secret.
type scimError struct {
	status   int
	scimType string
	detail   string
}

func (e *scimError) Error() string { return e.detail }

func scimInvalid(format string, args ...any) *scimError {
	return &scimError{http.StatusBadRequest, "invalidValue", fmt.Sprintf(format, args...)}
}

func writeSCIM(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", scimContentType)
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeSCIMError(w http.ResponseWriter, e *scimError) {
	body := map[string]any{"schemas": []string{scimSchemaError}, "status": strconv.Itoa(e.status), "detail": e.detail}
	if e.scimType != "" {
		body["scimType"] = e.scimType
	}
	writeSCIM(w, e.status, body)
}

// scimOn reports whether SCIM answers: the operator did not turn it off,
// and a token exists.
func (s *Server) scimOn(ctx context.Context) (bool, error) {
	if !s.Config.SCIM.Enabled {
		return false, nil
	}
	if s.Config.SCIM.Token != "" {
		return true, nil
	}
	n, err := s.Store.CountSCIMTokens(ctx)
	return n > 0, err
}

// scimAdminGroup is the group whose members are server administrators:
// the operator's, else the setting; "" for none.
func (s *Server) scimAdminGroup(ctx context.Context) string {
	if g := s.Config.SCIM.AdminGroup; g != "" {
		return g
	}
	return s.Store.Setting(ctx, store.SettingSCIMAdminGroup, "")
}

// scimAuthenticated checks the "Authorization: Bearer" header holds a
// SCIM token: the operator's (compared through its hash, in constant
// time) or one created in Settings (looked up by its hash, so timing
// says nothing of it). Session cookies and API tokens never pass.
func (s *Server) scimAuthenticated(r *http.Request) (bool, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(token) > maxSCIMTokenLength {
		return false, nil
	}
	hash := auth.HashToken(token)
	if env := s.Config.SCIM.Token; env != "" && subtle.ConstantTimeCompare([]byte(hash), []byte(auth.HashToken(env))) == 1 {
		return true, nil
	}
	if !strings.HasPrefix(token, scimTokenPrefix) {
		return false, nil
	}
	_, err := s.Store.SCIMTokenByHash(r.Context(), hash, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// scimRoute guards a SCIM handler: the rate limit per address, SCIM
// turned on (404 otherwise), then the SCIM token (401).
func (s *Server) scimRoute(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.scimLimiter.allow(limitKey(s.clientIP(r))); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeSCIMError(w, &scimError{http.StatusTooManyRequests, "", "too many requests"})
			return
		}
		on, err := s.scimOn(r.Context())
		if err != nil {
			s.scimInternal(w, r, err)
			return
		}
		if !on {
			writeSCIMError(w, &scimError{http.StatusNotFound, "", "SCIM provisioning is off"})
			return
		}
		ok, err := s.scimAuthenticated(r)
		if err != nil {
			s.scimInternal(w, r, err)
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow-scim"`)
			writeSCIMError(w, &scimError{http.StatusUnauthorized, "", "invalid SCIM token"})
			return
		}
		h(w, r)
	}
}

func (s *Server) scimInternal(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("SCIM request failed", "method", logsafe.String(r.Method), "path", logsafe.String(r.URL.Path), "err", logsafe.Err(err))
	writeSCIMError(w, &scimError{http.StatusInternalServerError, "", "internal error"})
}

// readSCIM decodes a size-limited SCIM (or plain JSON) body.
func readSCIM(w http.ResponseWriter, r *http.Request, v any) bool {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if ct != "" && !strings.HasPrefix(ct, "application/scim+json") && !strings.HasPrefix(ct, "application/json") {
		writeSCIMError(w, &scimError{http.StatusUnsupportedMediaType, "", "expected application/scim+json"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSCIMBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeSCIMError(w, &scimError{http.StatusRequestEntityTooLarge, "", "request body too large"})
			return false
		}
		if errors.Is(err, io.EOF) {
			writeSCIMError(w, &scimError{http.StatusBadRequest, "invalidSyntax", "request body is empty"})
			return false
		}
		writeSCIMError(w, &scimError{http.StatusBadRequest, "invalidSyntax", "invalid JSON"})
		return false
	}
	return true
}

func (s *Server) scimBase(r *http.Request) string { return s.baseURL(r) + "/scim/v2" }

// scimText cleans a text attribute: printable, trimmed, at most
// maxSCIMText bytes.
func scimText(name, v string) (string, *scimError) {
	c := cleanText(v, maxSCIMText+1)
	if len(c) > maxSCIMText {
		return "", scimInvalid("%s is longer than %d characters", name, maxSCIMText)
	}
	return c, nil
}

// --- attributes in --------------------------------------------------------------

// scimBool is a boolean as identity providers send it: true, or "True"
// (Entra ID sends strings).
type scimBool struct {
	set, v bool
}

func (b *scimBool) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case bool:
		b.set, b.v = true, x
	case string:
		p, err := strconv.ParseBool(strings.ToLower(strings.TrimSpace(x)))
		if err != nil {
			return errors.New("not a boolean")
		}
		b.set, b.v = true, p
	case nil:
	default:
		return errors.New("not a boolean")
	}
	return nil
}

type scimName struct {
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
	Formatted  string `json:"formatted,omitempty"`
}

type scimEmailIn struct {
	Value   string   `json:"value"`
	Type    string   `json:"type"`
	Primary scimBool `json:"primary"`
}

type scimUserIn struct {
	UserName    string        `json:"userName"`
	ExternalID  string        `json:"externalId"`
	DisplayName string        `json:"displayName"`
	Name        *scimName     `json:"name"`
	Emails      []scimEmailIn `json:"emails"`
	Active      scimBool      `json:"active"`
}

// scimUserState is a user as SCIM sees it, before it is saved.
type scimUserState struct {
	store.SCIMUserInput
	active bool
	// emailSet: the email came from emails (else from userName).
	emailSet bool
}

// primaryEmail picks the email of a list: the primary one, else the
// work one, else the first.
func primaryEmail(list []scimEmailIn) string {
	for _, e := range list {
		if e.Primary.v {
			return e.Value
		}
	}
	for _, e := range list {
		if strings.EqualFold(e.Type, "work") {
			return e.Value
		}
	}
	if len(list) > 0 {
		return list[0].Value
	}
	return ""
}

// userState reads a whole user (POST, PUT); active stays as it was when
// absent.
func userState(in scimUserIn, active bool) (*scimUserState, *scimError) {
	st := &scimUserState{active: active}
	st.UserName, st.ExternalID, st.DisplayName = in.UserName, in.ExternalID, in.DisplayName
	if in.Name != nil {
		st.GivenName, st.FamilyName = in.Name.GivenName, in.Name.FamilyName
	}
	if len(in.Emails) > maxSCIMEmails {
		return nil, scimInvalid("at most %d emails", maxSCIMEmails)
	}
	if e := primaryEmail(in.Emails); e != "" {
		st.Email, st.emailSet = e, true
	}
	if in.Active.set {
		st.active = in.Active.v
	}
	return st, nil
}

// check cleans and validates a user before it is saved.
func (st *scimUserState) check() *scimError {
	var e *scimError
	for _, f := range []struct {
		name string
		v    *string
	}{{"userName", &st.UserName}, {"externalId", &st.ExternalID}, {"displayName", &st.DisplayName},
		{"name.givenName", &st.GivenName}, {"name.familyName", &st.FamilyName}} {
		if *f.v, e = scimText(f.name, *f.v); e != nil {
			return e
		}
	}
	if st.UserName == "" {
		return scimInvalid("userName is required")
	}
	if !st.emailSet {
		st.Email = st.UserName
	}
	st.Email = strings.TrimSpace(st.Email)
	if !validEmail(st.Email) {
		return scimInvalid("a valid email is required (emails, or a userName that is one)")
	}
	return nil
}

// scimOp is an operation of a PATCH (RFC 7644 §3.5.2).
type scimOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type scimPatch struct {
	Operations []scimOp `json:"Operations"`
}

// readPatch reads a PATCH body and checks its operations.
func readPatch(w http.ResponseWriter, r *http.Request) ([]scimOp, bool) {
	var p scimPatch
	if !readSCIM(w, r, &p) {
		return nil, false
	}
	if len(p.Operations) == 0 || len(p.Operations) > maxSCIMOps {
		writeSCIMError(w, scimInvalid("a PATCH holds 1 to %d operations", maxSCIMOps))
		return nil, false
	}
	for i := range p.Operations {
		op := &p.Operations[i]
		op.Op = strings.ToLower(op.Op)
		if op.Op != "add" && op.Op != "replace" && op.Op != "remove" {
			writeSCIMError(w, &scimError{http.StatusBadRequest, "invalidSyntax", "op must be add, replace or remove"})
			return nil, false
		}
		if len(op.Path) > maxSCIMFilter {
			writeSCIMError(w, &scimError{http.StatusBadRequest, "invalidPath", "path too long"})
			return nil, false
		}
		op.Path = strings.TrimSpace(op.Path)
		if op.Op == "remove" && op.Path == "" {
			writeSCIMError(w, &scimError{http.StatusBadRequest, "noTarget", "remove needs a path"})
			return nil, false
		}
	}
	return p.Operations, true
}

// attrName lowers a path and drops the core schema's URN in front of it.
func attrName(path, schema string) string {
	p := strings.ToLower(path)
	if rest, ok := strings.CutPrefix(p, strings.ToLower(schema)+":"); ok {
		return rest
	}
	return p
}

// emailValuePath matches the paths of an email's value:
// emails[type eq "work"].value, emails[primary eq true].value.
var emailValuePath = regexp.MustCompile(`^emails\[[^\]]{1,100}\]\.value$`)

// patchUser applies the operations to a user. Attributes Croncrow does
// not keep (phone numbers, titles, the enterprise extension…) are
// accepted and ignored.
func patchUser(st *scimUserState, ops []scimOp) *scimError {
	for _, op := range ops {
		if op.Path == "" {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(op.Value, &m); err != nil {
				return scimInvalid("an operation without a path needs an object value")
			}
			for k, v := range m {
				if e := patchUserAttr(st, op.Op, attrName(k, scimSchemaUser), v); e != nil {
					return e
				}
			}
			continue
		}
		if e := patchUserAttr(st, op.Op, attrName(op.Path, scimSchemaUser), op.Value); e != nil {
			return e
		}
	}
	return nil
}

func patchUserAttr(st *scimUserState, op, path string, v json.RawMessage) *scimError {
	str := func(dst *string) *scimError {
		if op == "remove" {
			*dst = ""
			return nil
		}
		if err := json.Unmarshal(v, dst); err != nil {
			return scimInvalid("%s must be a string", path)
		}
		return nil
	}
	switch path {
	case "active":
		if op == "remove" {
			return nil
		}
		var b scimBool
		if err := json.Unmarshal(v, &b); err != nil || !b.set {
			return scimInvalid("active must be a boolean")
		}
		st.active = b.v
	case "username":
		if op == "remove" {
			return &scimError{http.StatusBadRequest, "mutability", "userName is required"}
		}
		return str(&st.UserName)
	case "displayname":
		return str(&st.DisplayName)
	case "externalid":
		return str(&st.ExternalID)
	case "name.givenname":
		return str(&st.GivenName)
	case "name.familyname":
		return str(&st.FamilyName)
	case "name":
		if op == "remove" {
			st.GivenName, st.FamilyName = "", ""
			return nil
		}
		var n scimName
		if err := json.Unmarshal(v, &n); err != nil {
			return scimInvalid("name must be an object")
		}
		if op == "replace" || n.GivenName != "" {
			st.GivenName = n.GivenName
		}
		if op == "replace" || n.FamilyName != "" {
			st.FamilyName = n.FamilyName
		}
	case "emails", "emails.value":
		if op == "remove" {
			return &scimError{http.StatusBadRequest, "mutability", "an account needs an email"}
		}
		var list []scimEmailIn
		if err := json.Unmarshal(v, &list); err != nil {
			var one string
			if json.Unmarshal(v, &one) != nil {
				return scimInvalid("emails must be a list")
			}
			list = []scimEmailIn{{Value: one}}
		}
		if len(list) > maxSCIMEmails {
			return scimInvalid("at most %d emails", maxSCIMEmails)
		}
		if e := primaryEmail(list); e != "" {
			st.Email, st.emailSet = e, true
		}
	default:
		if emailValuePath.MatchString(path) {
			if op == "remove" {
				return &scimError{http.StatusBadRequest, "mutability", "an account needs an email"}
			}
			var e string
			if err := json.Unmarshal(v, &e); err != nil {
				return scimInvalid("an email must be a string")
			}
			st.Email, st.emailSet = e, true
		}
	}
	return nil
}

// --- filters and paging -------------------------------------------------------

// scimFilter is the only form of filter supported: attribute eq "value".
type scimFilter struct {
	attr, value string
}

var filterRe = regexp.MustCompile(`(?i)^\s*([a-z0-9:._]+)\s+eq\s+("(?:[^"\\]|\\.)*")\s*$`)

// parseFilter reads ?filter= for the attributes allowed (lowercase).
func parseFilter(r *http.Request, schema string, allowed ...string) (*scimFilter, *scimError) {
	raw := r.URL.Query().Get("filter")
	if raw == "" {
		return nil, nil
	}
	bad := &scimError{http.StatusBadRequest, "invalidFilter", "only `attribute eq \"value\"` filters on " + strings.Join(allowed, ", ") + " are supported"}
	if len(raw) > maxSCIMFilter {
		return nil, &scimError{http.StatusBadRequest, "invalidFilter", "filter too long"}
	}
	m := filterRe.FindStringSubmatch(raw)
	if m == nil {
		return nil, bad
	}
	attr := attrName(m[1], schema)
	var value string
	if err := json.Unmarshal([]byte(m[2]), &value); err != nil {
		return nil, bad
	}
	for _, a := range allowed {
		if strings.EqualFold(a, attr) {
			return &scimFilter{attr: strings.ToLower(a), value: value}, nil
		}
	}
	return nil, bad
}

// scimPage reads startIndex (from 1) and count (at most scimMaxCount).
func scimPage(r *http.Request) (start, count int) {
	q := r.URL.Query()
	start, err := strconv.Atoi(q.Get("startIndex"))
	if err != nil || start < 1 {
		start = 1
	}
	count, err = strconv.Atoi(q.Get("count"))
	if err != nil {
		count = scimDefaultCount
	}
	return start, min(max(count, 0), scimMaxCount)
}

type scimList struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    []any    `json:"Resources"`
}

func pageOf[T any](r *http.Request, all []T, out func(T) any) scimList {
	start, count := scimPage(r)
	l := scimList{Schemas: []string{scimSchemaList}, TotalResults: len(all), StartIndex: start, Resources: []any{}}
	for i := start - 1; i < len(all) && len(l.Resources) < count; i++ {
		l.Resources = append(l.Resources, out(all[i]))
	}
	l.ItemsPerPage = len(l.Resources)
	return l
}

// --- users ----------------------------------------------------------------------

type scimMeta struct {
	ResourceType string    `json:"resourceType"`
	Created      time.Time `json:"created"`
	LastModified time.Time `json:"lastModified"`
	Location     string    `json:"location"`
}

type scimRef struct {
	Value   string `json:"value"`
	Ref     string `json:"$ref,omitempty"`
	Display string `json:"display,omitempty"`
}

type scimEmailOut struct {
	Value   string `json:"value"`
	Type    string `json:"type"`
	Primary bool   `json:"primary"`
}

type scimUserOut struct {
	Schemas     []string       `json:"schemas"`
	ID          string         `json:"id"`
	ExternalID  string         `json:"externalId,omitempty"`
	UserName    string         `json:"userName"`
	Name        *scimName      `json:"name,omitempty"`
	DisplayName string         `json:"displayName,omitempty"`
	Emails      []scimEmailOut `json:"emails"`
	Active      bool           `json:"active"`
	Groups      []scimRef      `json:"groups"`
	Meta        scimMeta       `json:"meta"`
}

func userOut(base string, u *store.SCIMUser, groups []store.SCIMGroupRef) scimUserOut {
	id := strconv.FormatInt(u.UserID, 10)
	o := scimUserOut{Schemas: []string{scimSchemaUser}, ID: id, ExternalID: u.ExternalID, UserName: u.UserName, DisplayName: u.DisplayName,
		Emails: []scimEmailOut{{Value: u.Email, Type: "work", Primary: true}}, Active: u.Active, Groups: []scimRef{},
		Meta: scimMeta{ResourceType: "User", Created: u.CreatedAt, LastModified: u.UpdatedAt, Location: base + "/Users/" + id}}
	if u.GivenName != "" || u.FamilyName != "" {
		o.Name = &scimName{GivenName: u.GivenName, FamilyName: u.FamilyName, Formatted: strings.TrimSpace(u.GivenName + " " + u.FamilyName)}
	}
	for _, g := range groups {
		gid := strconv.FormatInt(g.ID, 10)
		o.Groups = append(o.Groups, scimRef{Value: gid, Ref: base + "/Groups/" + gid, Display: g.DisplayName})
	}
	return o
}

// scimUserFromPath reads the {id} provisioned account: 404 for any other.
func (s *Server) scimUserFromPath(w http.ResponseWriter, r *http.Request) (*store.SCIMUser, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeSCIMError(w, &scimError{http.StatusNotFound, "", "user not found"})
		return nil, false
	}
	u, err := s.Store.SCIMUserByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeSCIMError(w, &scimError{http.StatusNotFound, "", "user not found"})
		return nil, false
	}
	if err != nil {
		s.scimInternal(w, r, err)
		return nil, false
	}
	return u, true
}

func (s *Server) writeSCIMUser(w http.ResponseWriter, r *http.Request, status int, id int64) {
	u, err := s.Store.SCIMUserByID(r.Context(), id)
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	groups, err := s.Store.SCIMUserGroups(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	o := userOut(s.scimBase(r), u, groups[id])
	if status == http.StatusCreated {
		w.Header().Set("Location", o.Meta.Location)
	}
	writeSCIM(w, status, o)
}

func (s *Server) scimListUsers(w http.ResponseWriter, r *http.Request) {
	f, e := parseFilter(r, scimSchemaUser, "userName", "externalId", "emails.value", "displayName")
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	list, err := s.Store.SCIMUsers(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	groups, err := s.Store.SCIMUserGroups(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	if f != nil {
		list = slices.DeleteFunc(list, func(u store.SCIMUser) bool {
			switch f.attr {
			case "username":
				return !strings.EqualFold(u.UserName, f.value)
			case "externalid":
				return u.ExternalID != f.value
			case "emails.value":
				return !strings.EqualFold(u.Email, f.value)
			default:
				return u.DisplayName != f.value
			}
		})
	}
	base := s.scimBase(r)
	writeSCIM(w, http.StatusOK, pageOf(r, list, func(u store.SCIMUser) any { return userOut(base, &u, groups[u.UserID]) }))
}

func (s *Server) scimGetUser(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.scimUserFromPath(w, r); ok {
		s.writeSCIMUser(w, r, http.StatusOK, u.UserID)
	}
}

// scimProtected refuses to disable, delete or change the email of the
// owner (the account created at setup), and of any server administrator
// unless an admin group is configured: an identity provider cannot lock
// the administrators out.
func (s *Server) scimProtected(ctx context.Context, u *store.User, what string) (*scimError, error) {
	owner, err := s.Store.OwnerID(ctx)
	if err != nil {
		return nil, err
	}
	if u.ID == owner {
		return &scimError{http.StatusForbidden, "", "the account created at setup cannot be " + what + " through SCIM"}, nil
	}
	if u.IsAdmin() && s.scimAdminGroup(ctx) == "" {
		return &scimError{http.StatusForbidden, "", "a server administrator cannot be " + what + " through SCIM unless an admin group is configured"}, nil
	}
	return nil, nil
}

func (s *Server) scimCreateUser(w http.ResponseWriter, r *http.Request) {
	var in scimUserIn
	if !readSCIM(w, r, &in) {
		return
	}
	st, e := userState(in, true)
	if e == nil {
		e = st.check()
	}
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	ctx := r.Context()
	// An account that has the email is linked: the rules apply to it.
	if existing, err := s.Store.UserByEmail(ctx, st.Email); err == nil && !st.active {
		if e, err := s.scimProtected(ctx, existing, "disabled"); err != nil || e != nil {
			s.scimFail(w, r, e, err)
			return
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.scimInternal(w, r, err)
		return
	}
	u, created, err := s.Store.CreateSCIMUser(ctx, st.SCIMUserInput, maxUsers)
	switch {
	case errors.Is(err, store.ErrSCIMTaken):
		writeSCIMError(w, &scimError{http.StatusConflict, "uniqueness", "a provisioned user already has this userName, externalId or email"})
		return
	case errors.Is(err, store.ErrTooMany):
		writeSCIMError(w, scimInvalid("too many accounts (at most %d)", maxUsers))
		return
	case err != nil:
		s.scimInternal(w, r, err)
		return
	}
	note := auditNote{targetType: "user", targetID: u.ID, target: u.Email, details: []string{"SCIM userName: " + st.UserName}}
	action := "user.create"
	if !created {
		action = "user.update"
		note.details = append(note.details, "linked to SCIM")
	}
	if !st.active || !created {
		active, err := s.Store.SetSCIMUserActive(ctx, u.ID, st.active)
		if err != nil {
			s.scimInternal(w, r, err)
			return
		}
		if !active {
			note.details = append(note.details, "disabled")
		}
	}
	ch, err := s.Store.SyncSCIMAccess(ctx, u.ID, s.scimAdminGroup(ctx))
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	note.details = append(note.details, accessChangeText(ch, "SCIM")...)
	s.Log.Info("account provisioned through SCIM", "id", u.ID, "created", created)
	s.audit(r, action, "SCIM", note)
	s.writeSCIMUser(w, r, http.StatusCreated, u.ID)
}

// scimFail answers a refusal e, or an internal error err.
func (s *Server) scimFail(w http.ResponseWriter, r *http.Request, e *scimError, err error) {
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	writeSCIMError(w, e)
}

func (s *Server) scimPutUser(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.scimUserFromPath(w, r)
	if !ok {
		return
	}
	var in scimUserIn
	if !readSCIM(w, r, &in) {
		return
	}
	st, e := userState(in, cur.Active)
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	s.saveSCIMUser(w, r, cur, st)
}

func (s *Server) scimPatchUser(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.scimUserFromPath(w, r)
	if !ok {
		return
	}
	ops, ok := readPatch(w, r)
	if !ok {
		return
	}
	st := &scimUserState{SCIMUserInput: store.SCIMUserInput{UserName: cur.UserName, ExternalID: cur.ExternalID, DisplayName: cur.DisplayName,
		GivenName: cur.GivenName, FamilyName: cur.FamilyName, Email: cur.Email}, active: cur.Active, emailSet: true}
	if e := patchUser(st, ops); e != nil {
		writeSCIMError(w, e)
		return
	}
	s.saveSCIMUser(w, r, cur, st)
}

// saveSCIMUser saves a user changed by PUT or PATCH: its attributes, its
// email, then whether it is active.
func (s *Server) saveSCIMUser(w http.ResponseWriter, r *http.Request, cur *store.SCIMUser, st *scimUserState) {
	if e := st.check(); e != nil {
		writeSCIMError(w, e)
		return
	}
	ctx := r.Context()
	u, err := s.Store.UserByID(ctx, cur.UserID)
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	emailChanged := !strings.EqualFold(u.Email, st.Email)
	for _, c := range []struct {
		when bool
		what string
	}{{emailChanged, "given another email"}, {cur.Active && !st.active, "disabled"}} {
		if !c.when {
			continue
		}
		if e, err := s.scimProtected(ctx, u, c.what); err != nil || e != nil {
			s.scimFail(w, r, e, err)
			return
		}
	}
	if emailChanged {
		switch err := s.Store.UpdateUser(ctx, u.ID, st.Email, u.PasswordHash); {
		case errors.Is(err, store.ErrEmailTaken):
			writeSCIMError(w, &scimError{http.StatusConflict, "uniqueness", "another account has this email"})
			return
		case errors.Is(err, store.ErrTooMany):
			writeSCIMError(w, scimInvalid("too many email changes today"))
			return
		case err != nil:
			s.scimInternal(w, r, err)
			return
		}
		if err := s.Store.RefreshLinkEmails(ctx, u.ID, st.Email); err != nil {
			s.scimInternal(w, r, err)
			return
		}
	}
	if err := s.Store.UpdateSCIMUser(ctx, u.ID, st.SCIMUserInput); err != nil {
		if errors.Is(err, store.ErrSCIMTaken) {
			writeSCIMError(w, &scimError{http.StatusConflict, "uniqueness", "another provisioned user has this userName or externalId"})
			return
		}
		s.scimInternal(w, r, err)
		return
	}
	note := auditNote{targetType: "user", targetID: u.ID, target: st.Email}
	if emailChanged {
		note.details = append(note.details, "email changed by SCIM")
	}
	action := "user.update"
	if st.active != cur.Active {
		active, err := s.Store.SetSCIMUserActive(ctx, u.ID, st.active)
		if err != nil {
			s.scimInternal(w, r, err)
			return
		}
		switch {
		case !st.active:
			action = "user.disable"
			s.Log.Info("account disabled through SCIM", "id", u.ID)
		case active:
			action = "user.enable"
			s.Log.Info("account enabled through SCIM", "id", u.ID)
		default:
			note.details = append(note.details, "stays disabled: an admin disabled it")
		}
	}
	if action != "user.update" || len(note.details) > 0 {
		s.audit(r, action, "SCIM", note)
	}
	s.writeSCIMUser(w, r, http.StatusOK, u.ID)
}

// scimDeleteUser removes an account SCIM created; an account it linked is
// only disabled and unlinked (an admin may enable it again).
func (s *Server) scimDeleteUser(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.scimUserFromPath(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	u, err := s.Store.UserByID(ctx, cur.UserID)
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	if e, err := s.scimProtected(ctx, u, "deleted"); err != nil || e != nil {
		s.scimFail(w, r, e, err)
		return
	}
	note := auditNote{targetType: "user", targetID: u.ID, target: u.Email}
	if cur.Created {
		if err := s.Store.DeleteUser(ctx, u.ID); err != nil {
			s.scimInternal(w, r, err)
			return
		}
		s.Log.Info("account removed through SCIM", "id", u.ID)
		s.audit(r, "user.delete", "SCIM", note)
	} else {
		if err := s.Store.UnlinkSCIMUser(ctx, u.ID); err != nil {
			s.scimInternal(w, r, err)
			return
		}
		note.details = []string{"unlinked from SCIM and disabled"}
		s.Log.Info("account unlinked from SCIM and disabled", "id", u.ID)
		s.audit(r, "user.disable", "SCIM", note)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- groups ---------------------------------------------------------------------

type scimMemberIn struct {
	Value string `json:"value"`
}

type scimGroupIn struct {
	DisplayName string         `json:"displayName"`
	ExternalID  string         `json:"externalId"`
	Members     []scimMemberIn `json:"members"`
}

type scimGroupOut struct {
	Schemas     []string  `json:"schemas"`
	ID          string    `json:"id"`
	ExternalID  string    `json:"externalId,omitempty"`
	DisplayName string    `json:"displayName"`
	Members     []scimRef `json:"members,omitempty"`
	Meta        scimMeta  `json:"meta"`
}

func groupOut(base string, g *store.SCIMGroup, emails map[int64]string, withMembers bool) scimGroupOut {
	id := strconv.FormatInt(g.ID, 10)
	o := scimGroupOut{Schemas: []string{scimSchemaGroup}, ID: id, ExternalID: g.ExternalID, DisplayName: g.DisplayName,
		Meta: scimMeta{ResourceType: "Group", Created: g.CreatedAt, LastModified: g.UpdatedAt, Location: base + "/Groups/" + id}}
	if withMembers {
		o.Members = []scimRef{}
		for _, m := range g.Members {
			mid := strconv.FormatInt(m, 10)
			o.Members = append(o.Members, scimRef{Value: mid, Ref: base + "/Users/" + mid, Display: emails[m]})
		}
	}
	return o
}

// withMembers reads ?excludedAttributes=members (Entra ID asks for groups
// without their members).
func withMembers(r *http.Request) bool {
	for _, a := range strings.Split(r.URL.Query().Get("excludedAttributes"), ",") {
		if attrName(strings.TrimSpace(a), scimSchemaGroup) == "members" {
			return false
		}
	}
	return true
}

// scimEmails maps the provisioned accounts to their emails, to show the
// members of groups.
func (s *Server) scimEmails(ctx context.Context) (map[int64]string, error) {
	list, err := s.Store.SCIMUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(list))
	for _, u := range list {
		out[u.UserID] = u.Email
	}
	return out, nil
}

func (s *Server) writeSCIMGroup(w http.ResponseWriter, r *http.Request, status int, g *store.SCIMGroup) {
	emails, err := s.scimEmails(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	o := groupOut(s.scimBase(r), g, emails, withMembers(r))
	if status == http.StatusCreated {
		w.Header().Set("Location", o.Meta.Location)
	}
	writeSCIM(w, status, o)
}

func (s *Server) scimListGroups(w http.ResponseWriter, r *http.Request) {
	f, e := parseFilter(r, scimSchemaGroup, "displayName", "externalId")
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	list, err := s.Store.SCIMGroups(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	emails, err := s.scimEmails(r.Context())
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	if f != nil {
		list = slices.DeleteFunc(list, func(g store.SCIMGroup) bool {
			if f.attr == "externalid" {
				return g.ExternalID != f.value
			}
			return !strings.EqualFold(g.DisplayName, f.value)
		})
	}
	base, members := s.scimBase(r), withMembers(r)
	writeSCIM(w, http.StatusOK, pageOf(r, list, func(g store.SCIMGroup) any { return groupOut(base, &g, emails, members) }))
}

func (s *Server) scimGroupFromPath(w http.ResponseWriter, r *http.Request) (*store.SCIMGroup, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeSCIMError(w, &scimError{http.StatusNotFound, "", "group not found"})
		return nil, false
	}
	g, err := s.Store.SCIMGroupByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeSCIMError(w, &scimError{http.StatusNotFound, "", "group not found"})
		return nil, false
	}
	if err != nil {
		s.scimInternal(w, r, err)
		return nil, false
	}
	return g, true
}

func (s *Server) scimGetGroup(w http.ResponseWriter, r *http.Request) {
	if g, ok := s.scimGroupFromPath(w, r); ok {
		s.writeSCIMGroup(w, r, http.StatusOK, g)
	}
}

// memberIDs reads the ids of members.
func memberIDs(list []scimMemberIn) ([]int64, *scimError) {
	if len(list) > store.MaxSCIMGroupMembers {
		return nil, scimInvalid("a group has at most %d members", store.MaxSCIMGroupMembers)
	}
	out := make([]int64, 0, len(list))
	for _, m := range list {
		id, err := strconv.ParseInt(m.Value, 10, 64)
		if err != nil || id <= 0 {
			return nil, scimInvalid("a member is not a provisioned user")
		}
		out = append(out, id)
	}
	return out, nil
}

func checkGroup(g *store.SCIMGroup) *scimError {
	var e *scimError
	if g.DisplayName, e = scimText("displayName", g.DisplayName); e != nil {
		return e
	}
	if g.ExternalID, e = scimText("externalId", g.ExternalID); e != nil {
		return e
	}
	if g.DisplayName == "" {
		return scimInvalid("displayName is required")
	}
	if len(g.Members) > store.MaxSCIMGroupMembers {
		return scimInvalid("a group has at most %d members", store.MaxSCIMGroupMembers)
	}
	return nil
}

func (s *Server) scimCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in scimGroupIn
	if !readSCIM(w, r, &in) {
		return
	}
	members, e := memberIDs(in.Members)
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	g := &store.SCIMGroup{DisplayName: in.DisplayName, ExternalID: in.ExternalID, Members: members}
	s.saveSCIMGroup(w, r, g, http.StatusCreated)
}

func (s *Server) scimPutGroup(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.scimGroupFromPath(w, r)
	if !ok {
		return
	}
	var in scimGroupIn
	if !readSCIM(w, r, &in) {
		return
	}
	members, e := memberIDs(in.Members)
	if e != nil {
		writeSCIMError(w, e)
		return
	}
	g := &store.SCIMGroup{ID: cur.ID, DisplayName: in.DisplayName, ExternalID: in.ExternalID, Members: members}
	s.saveSCIMGroup(w, r, g, http.StatusOK)
}

// memberPath matches members[value eq "id"], the path of one member.
var memberPath = regexp.MustCompile(`(?i)^members\[\s*value\s+eq\s+"([^"]{1,40})"\s*\]$`)

func (s *Server) scimPatchGroup(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.scimGroupFromPath(w, r)
	if !ok {
		return
	}
	ops, ok := readPatch(w, r)
	if !ok {
		return
	}
	g := &store.SCIMGroup{ID: cur.ID, DisplayName: cur.DisplayName, ExternalID: cur.ExternalID, Members: slices.Clone(cur.Members)}
	for _, op := range ops {
		if e := patchGroup(g, op); e != nil {
			writeSCIMError(w, e)
			return
		}
	}
	s.saveSCIMGroup(w, r, g, http.StatusOK)
}

// patchGroup applies one operation to a group: its displayName and
// externalId, and its members added, removed or replaced, by a list or
// by the members[value eq "id"] path.
func patchGroup(g *store.SCIMGroup, op scimOp) *scimError {
	if op.Path == "" {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(op.Value, &m); err != nil {
			return scimInvalid("an operation without a path needs an object value")
		}
		for k, v := range m {
			if e := patchGroupAttr(g, op.Op, attrName(k, scimSchemaGroup), v); e != nil {
				return e
			}
		}
		return nil
	}
	if sm := memberPath.FindStringSubmatch(op.Path); sm != nil {
		if op.Op != "remove" {
			return &scimError{http.StatusBadRequest, "invalidPath", "only remove takes a member's path"}
		}
		id, err := strconv.ParseInt(sm[1], 10, 64)
		if err == nil {
			g.Members = slices.DeleteFunc(g.Members, func(m int64) bool { return m == id })
		}
		return nil
	}
	return patchGroupAttr(g, op.Op, attrName(op.Path, scimSchemaGroup), op.Value)
}

func patchGroupAttr(g *store.SCIMGroup, op, path string, v json.RawMessage) *scimError {
	switch path {
	case "displayname":
		if op == "remove" {
			return &scimError{http.StatusBadRequest, "mutability", "displayName is required"}
		}
		if err := json.Unmarshal(v, &g.DisplayName); err != nil {
			return scimInvalid("displayName must be a string")
		}
	case "externalid":
		if op == "remove" {
			g.ExternalID = ""
			return nil
		}
		if err := json.Unmarshal(v, &g.ExternalID); err != nil {
			return scimInvalid("externalId must be a string")
		}
	case "members":
		var list []scimMemberIn
		if len(bytes.TrimSpace(v)) > 0 {
			if err := json.Unmarshal(v, &list); err != nil {
				return scimInvalid("members must be a list")
			}
		}
		ids, e := memberIDs(list)
		if e != nil {
			return e
		}
		switch {
		case op == "replace":
			g.Members = ids
		case op == "add":
			for _, id := range ids {
				if !slices.Contains(g.Members, id) {
					g.Members = append(g.Members, id)
				}
			}
		case len(list) == 0:
			g.Members = nil
		default:
			g.Members = slices.DeleteFunc(g.Members, func(m int64) bool { return slices.Contains(ids, m) })
		}
		if len(g.Members) > store.MaxSCIMGroupMembers {
			return scimInvalid("a group has at most %d members", store.MaxSCIMGroupMembers)
		}
	}
	return nil
}

func (s *Server) saveSCIMGroup(w http.ResponseWriter, r *http.Request, g *store.SCIMGroup, status int) {
	if e := checkGroup(g); e != nil {
		writeSCIMError(w, e)
		return
	}
	ctx := r.Context()
	ch, err := s.Store.SaveSCIMGroup(ctx, g, s.scimAdminGroup(ctx))
	switch {
	case errors.Is(err, store.ErrSCIMTaken):
		writeSCIMError(w, &scimError{http.StatusConflict, "uniqueness", "another group has this displayName or externalId"})
		return
	case errors.Is(err, store.ErrSCIMUnknownMember):
		writeSCIMError(w, scimInvalid("a member is not a provisioned user"))
		return
	case errors.Is(err, store.ErrTooMany):
		writeSCIMError(w, scimInvalid("too many groups (at most %d)", store.MaxSCIMGroups))
		return
	case err != nil:
		s.scimInternal(w, r, err)
		return
	}
	action := "scim_group.update"
	if status == http.StatusCreated {
		action = "scim_group.create"
	}
	s.audit(r, action, "SCIM", auditNote{targetType: "scim_group", targetID: g.ID, target: g.DisplayName,
		details: append([]string{fmt.Sprintf("members: %d", len(g.Members))}, s.scimChangesText(ctx, ch)...)})
	s.writeSCIMGroup(w, r, status, g)
}

func (s *Server) scimDeleteGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.scimGroupFromPath(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ch, err := s.Store.DeleteSCIMGroup(ctx, g.ID, s.scimAdminGroup(ctx))
	if err != nil {
		s.scimInternal(w, r, err)
		return
	}
	s.audit(r, "scim_group.delete", "SCIM", auditNote{targetType: "scim_group", targetID: g.ID, target: g.DisplayName, details: s.scimChangesText(ctx, ch)})
	w.WriteHeader(http.StatusNoContent)
}

// scimChangesText describes what a change of groups did to accounts, for
// the audit log.
func (s *Server) scimChangesText(ctx context.Context, ch store.SCIMAccessChanges) []string {
	if len(ch) == 0 {
		return nil
	}
	emails, _ := s.scimEmails(ctx)
	ids := make([]int64, 0, len(ch))
	for id := range ch {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []string
	for _, id := range ids {
		name := emails[id]
		if name == "" {
			name = "account " + strconv.FormatInt(id, 10)
		}
		for _, line := range accessChangeText(ch[id], "SCIM") {
			out = append(out, name+": "+line)
		}
	}
	return out
}

// --- discovery ------------------------------------------------------------------

func (s *Server) scimServiceProviderConfig(w http.ResponseWriter, r *http.Request) {
	writeSCIM(w, http.StatusOK, map[string]any{
		"schemas":          []string{scimSchemaSPConfig},
		"documentationUri": "https://achedon12.github.io/croncrow/scim",
		"patch":            map[string]bool{"supported": true},
		"bulk":             map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":           map[string]any{"supported": true, "maxResults": scimMaxCount},
		"changePassword":   map[string]bool{"supported": false},
		"sort":             map[string]bool{"supported": false},
		"etag":             map[string]bool{"supported": false},
		"authenticationSchemes": []map[string]any{{
			"type": "oauthbearertoken", "name": "SCIM token", "primary": true,
			"description": "A SCIM token created in Settings, Provisioning, sent as Authorization: Bearer.",
		}},
		"meta": map[string]string{"resourceType": "ServiceProviderConfig", "location": s.scimBase(r) + "/ServiceProviderConfig"},
	})
}

func scimResourceTypes(base string) []map[string]any {
	return []map[string]any{
		{"schemas": []string{scimSchemaResType}, "id": "User", "name": "User", "endpoint": "/Users", "schema": scimSchemaUser,
			"schemaExtensions": []any{}, "meta": map[string]string{"resourceType": "ResourceType", "location": base + "/ResourceTypes/User"}},
		{"schemas": []string{scimSchemaResType}, "id": "Group", "name": "Group", "endpoint": "/Groups", "schema": scimSchemaGroup,
			"schemaExtensions": []any{}, "meta": map[string]string{"resourceType": "ResourceType", "location": base + "/ResourceTypes/Group"}},
	}
}

func (s *Server) scimListResourceTypes(w http.ResponseWriter, r *http.Request) {
	list := scimResourceTypes(s.scimBase(r))
	writeSCIM(w, http.StatusOK, pageOf(r, list, func(m map[string]any) any { return m }))
}

func (s *Server) scimGetResourceType(w http.ResponseWriter, r *http.Request) {
	for _, m := range scimResourceTypes(s.scimBase(r)) {
		if m["id"] == r.PathValue("id") {
			writeSCIM(w, http.StatusOK, m)
			return
		}
	}
	writeSCIMError(w, &scimError{http.StatusNotFound, "", "resource type not found"})
}

// scimAttr describes an attribute in /Schemas.
func scimAttr(name, typ string, required bool, uniqueness string, sub ...map[string]any) map[string]any {
	a := map[string]any{"name": name, "type": typ, "multiValued": false, "required": required, "caseExact": false,
		"mutability": "readWrite", "returned": "default", "uniqueness": uniqueness}
	if len(sub) > 0 {
		a["subAttributes"] = sub
	}
	return a
}

func scimMulti(a map[string]any) map[string]any {
	a["multiValued"] = true
	return a
}

func scimSchemas(base string) []map[string]any {
	member := []map[string]any{scimAttr("value", "string", true, "none"), scimAttr("display", "string", false, "none")}
	return []map[string]any{
		{"schemas": []string{scimSchemaSchema}, "id": scimSchemaUser, "name": "User", "description": "A Croncrow account",
			"attributes": []map[string]any{
				scimAttr("userName", "string", true, "server"),
				scimAttr("externalId", "string", false, "server"),
				scimAttr("displayName", "string", false, "none"),
				scimAttr("name", "complex", false, "none", scimAttr("givenName", "string", false, "none"), scimAttr("familyName", "string", false, "none")),
				scimMulti(scimAttr("emails", "complex", true, "none", scimAttr("value", "string", true, "server"),
					scimAttr("type", "string", false, "none"), scimAttr("primary", "boolean", false, "none"))),
				scimAttr("active", "boolean", false, "none"),
			},
			"meta": map[string]string{"resourceType": "Schema", "location": base + "/Schemas/" + scimSchemaUser}},
		{"schemas": []string{scimSchemaSchema}, "id": scimSchemaGroup, "name": "Group", "description": "A group of the identity provider",
			"attributes": []map[string]any{
				scimAttr("displayName", "string", true, "server"),
				scimAttr("externalId", "string", false, "server"),
				scimMulti(scimAttr("members", "complex", false, "none", member...)),
			},
			"meta": map[string]string{"resourceType": "Schema", "location": base + "/Schemas/" + scimSchemaGroup}},
	}
}

func (s *Server) scimListSchemas(w http.ResponseWriter, r *http.Request) {
	writeSCIM(w, http.StatusOK, pageOf(r, scimSchemas(s.scimBase(r)), func(m map[string]any) any { return m }))
}

func (s *Server) scimGetSchema(w http.ResponseWriter, r *http.Request) {
	for _, m := range scimSchemas(s.scimBase(r)) {
		if m["id"] == r.PathValue("id") {
			writeSCIM(w, http.StatusOK, m)
			return
		}
	}
	writeSCIMError(w, &scimError{http.StatusNotFound, "", "schema not found"})
}
