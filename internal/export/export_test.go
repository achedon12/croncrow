package export

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// local reaches the fake servers on loopback, which only tests may do.
var local = netguard.Policy{AllowPrivate: true, AllowLoopback: true}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func newSealer(t *testing.T) *sshpoll.Sealer {
	t.Helper()
	s, err := sshpoll.NewSealerFor(make([]byte, 32), SealPurpose)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func sampleRun(status string) (*store.Job, *store.Run) {
	exit, dur := 2, int64(1500)
	j := &store.Job{ID: 7, HostID: 3, Hostname: "db-1", Type: "cron", Command: "/usr/local/bin/backup.sh", TeamID: 1, Tags: []string{"prod"}}
	r := &store.Run{ID: 42, JobID: 7, HostID: 3, Status: status, StartedAt: time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), ExitCode: &exit,
		DurationMs: &dur}
	return j, r
}

// --- RFC 5424 ---------------------------------------------------------------

var rfc5424 = regexp.MustCompile(`^<(\d{1,3})>1 (\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}Z) (\S+) croncrow - (\S+) (-|\[.*?[^\\]\]) (.*)$`)

func TestFormatSyslog(t *testing.T) {
	e := Event{Kind: KindAudit, Time: time.Date(2026, 12, 1, 3, 4, 5, 6000, time.FixedZone("x", 3600)), Severity: sevNotice,
		Message: "user.update é", Fields: map[string]string{"details": `a "quoted" \ back]slash`, "actor": "admin@example.com", "bad key=": "v"}}
	msg := string(FormatSyslog(&e, 16, "croncrow server", MaxTCPMessage))
	m := rfc5424.FindStringSubmatch(msg)
	if m == nil {
		t.Fatalf("not RFC 5424: %q", msg)
	}
	if m[1] != strconv.Itoa(16*8+5) || m[2] != "2026-12-01T02:04:05.000006Z" || m[3] != "croncrowserver" || m[4] != "audit" {
		t.Fatalf("header %q", m[1:5])
	}
	want := `[croncrow@32473 actor="admin@example.com" badkey="v" details="a \"quoted\" \\ back\]slash"]`
	if m[5] != want {
		t.Fatalf("structured data\n got %s\nwant %s", m[5], want)
	}
	if m[6] != "user.update é" || strings.HasPrefix(m[6], "\uFEFF") {
		t.Fatalf("msg %q", m[6])
	}
	// No field: the nil value; no host name either.
	e.Fields = map[string]string{}
	if msg := string(FormatSyslog(&e, 1, "", MaxUDPMessage)); !strings.HasPrefix(msg, "<13>1 2026-12-01T02:04:05.000006Z - croncrow - audit - user.update") {
		t.Fatalf("%q", msg)
	}
}

func TestFormatSyslogIsBounded(t *testing.T) {
	j, r := sampleRun(store.StatusFailed)
	e := WithOutput(RunEvent(j, r), strings.Repeat("é", 50000)+"\nPGPASSWORD=hunter2 done")
	if strings.Contains(e.Output, "hunter2") || !strings.Contains(e.Output, "PGPASSWORD=****") || len(e.Output) > MaxOutput+len("…") {
		t.Fatalf("output not masked or not capped: %d bytes", len(e.Output))
	}
	for _, max := range []int{MaxUDPMessage, MaxTCPMessage} {
		b := FormatSyslog(&e, 16, "h", max)
		if len(b) > max || !utf8Valid(b) {
			t.Fatalf("%d bytes for %d", len(b), max)
		}
	}
	if b := FormatSyslog(&e, 16, "h", MaxTCPMessage); !strings.Contains(string(b), "PGPASSWORD=****") {
		t.Fatal("the end of the output is missing")
	}
	if got := frame([]byte("héllo")); string(got) != "6 héllo" {
		t.Fatalf("frame %q", got)
	}
}

func utf8Valid(b []byte) bool { return strings.ToValidUTF8(string(b), "?") == string(b) }

// --- filters ----------------------------------------------------------------

func TestWants(t *testing.T) {
	j, r := sampleRun(store.StatusFailed)
	run := RunEvent(j, r)
	audit := AuditEvent(store.AuditEntry{ID: 1, Action: "user.create", Actor: "a@example.com"})
	inc, ok := IncidentEvent(store.IncidentTimelineEvent{Event: store.IncidentEvent{ID: 1, Kind: store.EventOpened},
		Incident: store.Incident{ID: 5, TeamID: 2, Hostname: "web-1", Title: "backup failed"}})
	if !ok {
		t.Fatal("opened is exported")
	}
	if _, ok := IncidentEvent(store.IncidentTimelineEvent{Event: store.IncidentEvent{Kind: store.EventFailure}}); ok {
		t.Fatal("a failure event is not exported (the run is)")
	}
	for _, c := range []struct {
		name            string
		d               store.ExportDestination
		run, audit, inc bool
	}{
		{"all", store.ExportDestination{Enabled: true}, true, true, true},
		{"off", store.ExportDestination{}, false, false, false},
		{"kinds", store.ExportDestination{Enabled: true, Kinds: []string{KindAudit}}, false, true, false},
		{"statuses", store.ExportDestination{Enabled: true, Statuses: []string{store.StatusSuccess}}, false, true, true},
		{"team 1", store.ExportDestination{Enabled: true, TeamFilter: true, Teams: []int64{1}}, true, false, false},
		{"team 2", store.ExportDestination{Enabled: true, TeamFilter: true, Teams: []int64{2}}, false, false, true},
		{"no team left", store.ExportDestination{Enabled: true, TeamFilter: true}, false, false, false},
		{"tags", store.ExportDestination{Enabled: true, Tags: []string{"prod"}}, true, true, false},
	} {
		if Wants(&c.d, &run) != c.run || Wants(&c.d, &audit) != c.audit || Wants(&c.d, &inc) != c.inc {
			t.Errorf("%s: run %t audit %t incident %t", c.name, Wants(&c.d, &run), Wants(&c.d, &audit), Wants(&c.d, &inc))
		}
	}
}

// --- validation and secrets ---------------------------------------------------

func TestAddressesArePublicUnlessAllowed(t *testing.T) {
	public := netguard.Policy{}
	private := netguard.Policy{AllowPrivate: true}
	for _, c := range []struct {
		url             string
		public, private bool
	}{
		{"https://loki.example.com", true, true},
		{"https://logs.example.com:3100/loki/api/v1/push", true, true},
		{"http://loki.example.com", false, true},
		{"https://10.0.0.5", false, true},
		{"https://[fd00::1]:3100", false, true},
		{"https://localhost:3100", false, false},
		{"https://127.0.0.1", false, false},
		{"https://169.254.169.254", false, false},
		{"https://100.100.100.200", false, false},
		{"https://user:pw@loki.example.com", false, false},
		{"https://loki.example.com/?token=x", false, false},
		{"ftp://loki.example.com", false, false},
		{"https://bad_host!", false, false},
	} {
		_, errPub := ParseLokiURL(c.url, public)
		_, errPriv := ParseLokiURL(c.url, private)
		if (errPub == nil) != c.public || (errPriv == nil) != c.private {
			t.Errorf("%s: public %v, private %v", c.url, errPub, errPriv)
		}
	}
	for _, c := range []struct {
		address         string
		public, private bool
	}{
		{"syslog.example.com:6514", true, true},
		{"192.168.1.10:514", false, true},
		{"[fe80::1]:514", false, false},
		{"169.254.169.254:514", false, false},
		{"syslog.example.com", false, false},
		{"syslog.example.com:0", false, false},
		{"syslog.example.com:70000", false, false},
	} {
		errPub, errPriv := ValidAddress(c.address, public), ValidAddress(c.address, private)
		if (errPub == nil) != c.public || (errPriv == nil) != c.private {
			t.Errorf("%s: public %v, private %v", c.address, errPub, errPriv)
		}
	}
	if PushURL("https://loki.example.com/") != "https://loki.example.com/loki/api/v1/push" ||
		PushURL("https://x.example.com/loki/api/v1/push") != "https://x.example.com/loki/api/v1/push" {
		t.Fatal("push URL")
	}
}

func TestSyslogNeverReachesBlockedAddresses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// A name that resolves to loopback is refused once resolved.
	m := New(newStore(t), nil, netguard.Policy{AllowPrivate: true}, quiet())
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	d := &store.ExportDestination{Name: "s", Type: store.ExportSyslog, Address: "localhost.:" + port, Transport: TransportTCP}
	if err := m.Test(t.Context(), d); err == nil {
		t.Fatal("loopback reached")
	}
	d.Address = "127.0.0.1:" + port
	if err := m.Test(t.Context(), d); err == nil {
		t.Fatal("loopback reached")
	}
}

func TestSecretIsKeptForTheSameTargetOnly(t *testing.T) {
	s := newSealer(t)
	sealed, err := SealSecret(s, "https://loki.example.com", "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		url string
		ok  bool
	}{
		{"https://loki.example.com", true},
		{"https://loki.example.com/", true},
		{"https://loki.example.com:443", true},
		{"http://loki.example.com", false},
		{"https://loki.example.com:3100", false},
		{"https://evil.example.com", false},
		{"https://loki.example.com/other", false},
	} {
		got, err := OpenSecret(s, &store.ExportDestination{URL: c.url, Secret: sealed})
		if (err == nil) != c.ok || (c.ok && got != "s3cret") {
			t.Errorf("%s: %q %v", c.url, got, err)
		}
	}
	other, _ := sshpoll.NewSealerFor(make([]byte, 32), "croncrow gitea token")
	if _, err := OpenSecret(other, &store.ExportDestination{URL: "https://loki.example.com", Secret: sealed}); err == nil {
		t.Fatal("opened for another purpose")
	}
	if _, err := OpenSecret(nil, &store.ExportDestination{URL: "https://loki.example.com", Secret: sealed}); err == nil {
		t.Fatal("opened without a key")
	}
	for _, bad := range []string{"", "a\nb", "a\x00", strings.Repeat("x", MaxSecretLen+1)} {
		if ValidSecret(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// --- fake Loki ----------------------------------------------------------------

type lokiPush struct {
	header http.Header
	body   struct {
		Streams []struct {
			Stream map[string]string `json:"stream"`
			Values [][2]string       `json:"values"`
		} `json:"streams"`
	}
}

type fakeLoki struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	pushes chan lokiPush
}

func newFakeLoki(t *testing.T) *fakeLoki {
	f := &fakeLoki{status: http.StatusNoContent, pushes: make(chan lokiPush, 100)}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/loki/api/v1/push" || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad request", http.StatusNotFound)
			return
		}
		f.mu.Lock()
		status := f.status
		f.mu.Unlock()
		if status/100 != 2 {
			http.Error(w, "unavailable", status)
			return
		}
		var p lokiPush
		p.header = r.Header.Clone()
		if err := json.NewDecoder(r.Body).Decode(&p.body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.pushes <- p
		w.WriteHeader(status)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeLoki) set(status int) {
	f.mu.Lock()
	f.status = status
	f.mu.Unlock()
}

func (f *fakeLoki) next(t *testing.T) lokiPush {
	t.Helper()
	select {
	case p := <-f.pushes:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("nothing pushed to Loki")
	}
	return lokiPush{}
}

// lines returns the pushed log lines, decoded, and their labels.
func (p lokiPush) lines(t *testing.T) ([]map[string]string, []map[string]string) {
	t.Helper()
	var lines, labels []map[string]string
	for _, s := range p.body.Streams {
		for _, v := range s.Values {
			if _, err := strconv.ParseInt(v[0], 10, 64); err != nil {
				t.Fatalf("timestamp %q", v[0])
			}
			var line map[string]string
			if err := json.Unmarshal([]byte(v[1]), &line); err != nil {
				t.Fatalf("line %q: %v", v[1], err)
			}
			lines = append(lines, line)
			labels = append(labels, s.Stream)
		}
	}
	return lines, labels
}

func startManager(t *testing.T, m *Manager) (stop func()) {
	t.Helper()
	m.PollInterval = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	// Run loads the destinations first.
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.loadMu.Lock()
		started := m.runCtx != nil
		m.loadMu.Unlock()
		if started || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	t.Cleanup(stop)
	return stop
}

func addDestination(t *testing.T, st *store.Store, d *store.ExportDestination) {
	t.Helper()
	d.Enabled = true
	if d.Teams == nil {
		d.Teams = []int64{}
	}
	if err := Validate(d, local); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateExportDestination(t.Context(), d, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestLokiPush(t *testing.T) {
	st := newStore(t)
	f := newFakeLoki(t)
	sealer := newSealer(t)
	d := &store.ExportDestination{Name: "loki", Type: store.ExportLoki, URL: f.URL, Tenant: "ops", Auth: AuthBasic, Username: "croncrow"}
	addDestination(t, st, d)
	sealed, _ := SealSecret(sealer, d.URL, "pa:ss")
	d.Secret = sealed
	if err := st.UpdateExportDestination(t.Context(), d, time.Now()); err != nil {
		t.Fatal(err)
	}
	m := New(st, sealer, local, quiet())
	startManager(t, m)
	j, r := sampleRun(store.StatusFailed)
	m.ObserveRun(j, r)
	p := f.next(t)
	if got := p.header.Get("Authorization"); got != "Basic "+base64.StdEncoding.EncodeToString([]byte("croncrow:pa:ss")) {
		t.Fatalf("authorization %q", got)
	}
	if p.header.Get("X-Scope-OrgID") != "ops" || !strings.HasPrefix(p.header.Get("User-Agent"), "croncrow/") {
		t.Fatalf("headers %v", p.header)
	}
	lines, labels := p.lines(t)
	if len(lines) != 1 || lines[0]["status"] != "failed" || lines[0]["job"] != "backup" || lines[0]["exit_code"] != "2" ||
		lines[0]["kind"] != "run" || !strings.Contains(lines[0]["msg"], "run of backup on db-1: failed, exit 2, 1.5s") || lines[0]["output"] != "" {
		t.Fatalf("line %v", lines)
	}
	if labels[0]["app"] != "croncrow" || labels[0]["kind"] != "run" || labels[0]["level"] != "error" || labels[0]["host"] != "db-1" || len(labels[0]) != 4 {
		t.Fatalf("labels %v", labels[0])
	}
	// The status is recorded.
	got, _ := st.ExportDestinationByID(t.Context(), d.ID)
	deadline := time.Now().Add(5 * time.Second)
	for got.Sent != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		got, _ = st.ExportDestinationByID(t.Context(), d.ID)
	}
	if got.Sent != 1 || got.LastSuccessAt == nil || got.LastError != "" {
		t.Fatalf("status %+v", got)
	}
}

func TestLokiBearerAndTest(t *testing.T) {
	f := newFakeLoki(t)
	sealer := newSealer(t)
	sealed, _ := SealSecret(sealer, f.URL, "tok3n")
	d := &store.ExportDestination{Name: "grafana", Type: store.ExportLoki, URL: f.URL, Auth: AuthBearer, Secret: sealed}
	m := New(newStore(t), sealer, local, quiet())
	if err := m.Test(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	p := f.next(t)
	lines, labels := p.lines(t)
	if p.header.Get("Authorization") != "Bearer tok3n" || p.header.Get("X-Scope-OrgID") != "" || lines[0]["kind"] != "test" || labels[0]["kind"] != "test" {
		t.Fatalf("%v %v", p.header, lines)
	}
	// A secret sealed for another URL is never sent.
	d.URL = "http://" + strings.TrimPrefix(f.URL, "http://") + "/other"
	if err := m.Test(t.Context(), d); err == nil || !strings.Contains(err.Error(), "another URL") {
		t.Fatalf("err %v", err)
	}
	// Loki's refusal is reported, made safe.
	d.URL = f.URL
	f.set(http.StatusServiceUnavailable)
	if err := m.Test(t.Context(), d); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("err %v", err)
	}
}

// --- fake syslog ----------------------------------------------------------------

// readFramed reads one octet-counted message.
func readFramed(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	n, err := r.ReadString(' ')
	if err != nil {
		t.Fatal(err)
	}
	size, err := strconv.Atoi(strings.TrimSpace(n))
	if err != nil || size <= 0 {
		t.Fatalf("frame %q", n)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func acceptOne(t *testing.T, ln net.Listener) <-chan *bufio.Reader {
	out := make(chan *bufio.Reader, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		if tc, ok := c.(*tls.Conn); ok {
			_ = tc.Handshake()
		}
		out <- bufio.NewReader(c)
	}()
	return out
}

func TestSyslogTCPFraming(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := acceptOne(t, ln)
	st := newStore(t)
	d := &store.ExportDestination{Name: "syslog", Type: store.ExportSyslog, Address: ln.Addr().String(), Transport: TransportTCP, Facility: 3,
		IncludeOutput: true}
	addDestination(t, st, d)
	m := New(st, nil, local, quiet())
	m.Hostname = "cc-1"
	startManager(t, m)
	j, r := sampleRun(store.StatusSuccess)
	m.ObserveRun(j, r)
	m.ObserveRun(j, r)
	var rd *bufio.Reader
	select {
	case rd = <-conns:
	case <-time.After(10 * time.Second):
		t.Fatal("no connection")
	}
	for range 2 {
		msg := readFramed(t, rd)
		mm := rfc5424.FindStringSubmatch(msg)
		if mm == nil || mm[1] != "30" || mm[3] != "cc-1" || mm[4] != "run" || !strings.Contains(mm[5], `job="backup"`) ||
			!strings.Contains(mm[5], `status="success"`) || !strings.HasPrefix(mm[6], "run of backup on db-1: success") {
			t.Fatalf("message %q", msg)
		}
	}
}

// selfSigned makes a CA and a certificate it signs for localhost.
func selfSigned(t *testing.T) (caPEM []byte, cert tls.Certificate) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "syslog"}, DNSNames: []string{"syslog.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestSyslogTLS(t *testing.T) {
	caPEM, cert := selfSigned(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conns := acceptOne(t, ln)
	d := &store.ExportDestination{Name: "tls", Type: store.ExportSyslog, Address: ln.Addr().String(), Transport: TransportTLS,
		CAPEM: string(caPEM), ServerName: "syslog.test", Facility: 16}
	if err := Validate(d, local); err != nil {
		t.Fatal(err)
	}
	m := New(newStore(t), nil, local, quiet())
	if err := m.Test(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if msg := readFramed(t, <-conns); !strings.HasPrefix(msg, "<134>1 ") || !strings.Contains(msg, " croncrow - test [croncrow@32473 destination=\"tls\"] ") {
		t.Fatalf("message %q", msg)
	}
	// Without the CA, or for another name, the certificate is refused.
	for _, bad := range []*store.ExportDestination{
		{Name: "x", Type: store.ExportSyslog, Address: ln.Addr().String(), Transport: TransportTLS, ServerName: "syslog.test"},
		{Name: "x", Type: store.ExportSyslog, Address: ln.Addr().String(), Transport: TransportTLS, CAPEM: string(caPEM), ServerName: "other.test"},
	} {
		acceptOne(t, ln)
		var cerr *tls.CertificateVerificationError
		if err := m.Test(t.Context(), bad); !errors.As(err, &cerr) {
			t.Fatalf("err %v", err)
		}
	}
	if err := Validate(&store.ExportDestination{Name: "x", Type: store.ExportSyslog, Address: "a.example.com:6514", Transport: TransportTLS,
		CAPEM: "not a certificate"}, local); err == nil {
		t.Fatal("a CA without a certificate is accepted")
	}
}

func TestSyslogUDP(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	j, r := sampleRun(store.StatusFailed)
	e := WithOutput(RunEvent(j, r), strings.Repeat("x", 20000))
	m := New(newStore(t), nil, local, quiet())
	snd := m.newSender(&store.ExportDestination{Type: store.ExportSyslog, Address: pc.LocalAddr().String(), Transport: TransportUDP, Facility: 16})
	defer snd.Close()
	if err := snd.Send(t.Context(), []Event{e}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65536)
	_ = pc.SetReadDeadline(time.Now().Add(10 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n > MaxUDPMessage || n < MaxUDPMessage-8 || !strings.HasPrefix(string(buf[:n]), "<131>1 ") {
		t.Fatalf("%d bytes: %q", n, buf[:80])
	}
}

// --- queue --------------------------------------------------------------------

func TestBacklogResumesAfterRestart(t *testing.T) {
	st := newStore(t)
	f := newFakeLoki(t)
	f.set(http.StatusServiceUnavailable)
	d := &store.ExportDestination{Name: "loki", Type: store.ExportLoki, URL: f.URL}
	addDestination(t, st, d)
	m := New(st, nil, local, quiet())
	stop := startManager(t, m)
	j, r := sampleRun(store.StatusFailed)
	for i := range 5 {
		r.ID = int64(100 + i)
		m.ObserveRun(j, r)
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.Queued(t.Context(), d.ID) != 5 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got, _ := st.ExportDestinationByID(t.Context(), d.ID)
	for got.LastError == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		got, _ = st.ExportDestinationByID(t.Context(), d.ID)
	}
	if !strings.Contains(got.LastError, "503") || got.LastErrorAt == nil {
		t.Fatalf("status %+v", got)
	}
	stop()
	if n, _ := st.ExportBacklogCount(t.Context(), d.ID); n != 5 {
		t.Fatalf("backlog %d after the stop", n)
	}
	// After a restart, Loki is back: the backlog goes, in order.
	f.set(http.StatusNoContent)
	m2 := New(st, nil, local, quiet())
	startManager(t, m2)
	var ids []string
	for len(ids) < 5 {
		lines, _ := f.next(t).lines(t)
		for _, l := range lines {
			ids = append(ids, l["run_id"])
		}
	}
	if strings.Join(ids, ",") != "100,101,102,103,104" {
		t.Fatalf("runs %v", ids)
	}
	deadline = time.Now().Add(5 * time.Second)
	for m2.Queued(t.Context(), d.ID) != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n, _ := st.ExportBacklogCount(t.Context(), d.ID); n != 0 {
		t.Fatalf("backlog %d", n)
	}
}

func TestQueueIsBounded(t *testing.T) {
	st := newStore(t)
	d := &store.ExportDestination{Name: "loki", Type: store.ExportLoki, URL: "https://loki.example.com"}
	addDestination(t, st, d)
	m := New(st, nil, netguard.Policy{}, quiet())
	q := newQueue(m, d)
	e := TestEvent("loki", time.Now())
	for range MemoryQueue + 1 {
		q.enqueue(t.Context(), e)
	}
	if len(q.mem) != MemoryQueue/2 || q.backlog != MemoryQueue/2+1 || q.queued() != MemoryQueue+1 {
		t.Fatalf("memory %d, backlog %d", len(q.mem), q.backlog)
	}
	// The backlog drops its oldest past its bound, and counts them.
	dropped, err := st.AppendExportBacklog(t.Context(), d.ID, [][]byte{[]byte(`{}`), []byte(`{}`)}, MemoryQueue/2+1)
	if err != nil || dropped != 2 {
		t.Fatalf("dropped %d, %v", dropped, err)
	}
	got, _ := st.ExportDestinationByID(t.Context(), d.ID)
	if got.Dropped != 2 {
		t.Fatalf("dropped counter %d", got.Dropped)
	}
	// Loki's 400 drops the batch (sending it again would fail again).
	f := newFakeLoki(t)
	f.set(http.StatusBadRequest)
	d2 := &store.ExportDestination{Name: "refusing", Type: store.ExportLoki, URL: f.URL}
	addDestination(t, st, d2)
	m2 := New(st, nil, local, quiet())
	q2 := newQueue(m2, d2)
	q2.enqueue(t.Context(), e)
	var snd sender
	failures := 0
	if !q2.sendAll(t.Context(), &snd, &failures) || q2.queued() != 0 {
		t.Fatalf("queued %d", q2.queued())
	}
	got, _ = st.ExportDestinationByID(t.Context(), d2.ID)
	if got.Dropped != 1 || !strings.Contains(got.LastError, "400") {
		t.Fatalf("status %+v", got)
	}
	snd.Close()
}

func TestBackoff(t *testing.T) {
	for failures, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 4: 8 * time.Second, 30: maxBackoff} {
		for range 20 {
			if d := backoff(failures); d < want/2 || d > want {
				t.Fatalf("backoff(%d) = %s", failures, d)
			}
		}
	}
}

// --- the audit log and the incidents ------------------------------------------

func TestAuditAndIncidentsFollowTheirCursor(t *testing.T) {
	st := newStore(t)
	ctx := t.Context()
	// History before the export is never sent.
	if err := st.AddAudit(ctx, &store.AuditEntry{Action: "user.create", Actor: "old@example.com"}); err != nil {
		t.Fatal(err)
	}
	f := newFakeLoki(t)
	d := &store.ExportDestination{Name: "audit", Type: store.ExportLoki, URL: f.URL, Kinds: []string{KindAudit}}
	addDestination(t, st, d)
	m := New(st, nil, local, quiet())
	startManager(t, m)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok, _ := st.EventCursor(ctx, CursorAudit); ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := st.AddAudit(ctx, &store.AuditEntry{Action: "channel.update", Actor: "admin@example.com", Target: "ops", Details: "a ] b"}); err != nil {
		t.Fatal(err)
	}
	lines, labels := f.next(t).lines(t)
	if len(lines) != 1 || lines[0]["action"] != "channel.update" || lines[0]["details"] != "a ] b" || labels[0]["kind"] != "audit" {
		t.Fatalf("lines %v", lines)
	}
	select {
	case p := <-f.pushes:
		t.Fatalf("pushed again: %+v", p.body)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestIncidentEvents checks an incident's life is exported (not each
// failure), to the destinations of its job's team as it is now.
func TestIncidentEvents(t *testing.T) {
	st := newStore(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'web-1', 'kh', 0, 0, '1.0.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '0 3 * * *', '/usr/bin/sync.sh', 0)`,
		`INSERT INTO teams (id, name, created_at) VALUES (2, 'Data', 0)`,
	} {
		if _, err := st.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	f := newFakeLoki(t)
	d := &store.ExportDestination{Name: "ops", Type: store.ExportLoki, URL: f.URL, Kinds: []string{KindIncident}, TeamFilter: true, Teams: []int64{1}}
	addDestination(t, st, d)
	m := New(st, nil, local, quiet())
	startManager(t, m)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok, _ := st.EventCursor(ctx, CursorIncidents); ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, err := st.JobByID(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	inc, _, err := st.RecordIncidentProblem(ctx, job, store.EventFailure, nil, "sync failed", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AcknowledgeIncident(ctx, inc.ID, nil, "oncall@example.com", now); err != nil {
		t.Fatal(err)
	}
	var events []string
	for len(events) < 2 {
		lines, labels := f.next(t).lines(t)
		for i, l := range lines {
			if labels[i]["kind"] != "incident" || l["host"] != "web-1" || l["team_id"] != "1" || l["title"] != "sync failed" {
				t.Fatalf("line %v %v", l, labels[i])
			}
			events = append(events, l["event"])
		}
	}
	if strings.Join(events, ",") != "opened,acknowledged" {
		t.Fatalf("events %v", events)
	}
	// The job moves to another team: its incident leaves the destination.
	if _, err := st.DB.ExecContext(ctx, `UPDATE jobs SET team_id = 2 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := st.ResolveIncident(ctx, inc.ID, nil, "oncall@example.com", "", now); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-f.pushes:
		t.Fatalf("pushed for another team: %+v", p.body)
	case <-time.After(200 * time.Millisecond):
	}
}
