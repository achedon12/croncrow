package api

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestLiveHubBuffer(t *testing.T) {
	h := newLiveHub()
	lr, release, err := h.subscribe(1, 7, "u1")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, c := range []struct {
		off, size int64
		text      string
	}{{0, 6, "hello "}, {0, 6, "hello "}, {10, 3, "abc"}, {13, 2, "de"}} {
		if err := h.append(1, 7, c.off, c.size, c.text, 10); err != nil {
			t.Fatal(err)
		}
	}
	// The repeated chunk is ignored, the gap is a skipped marker, the
	// text stops at the limit of 10 bytes.
	evs, cur, _, ended := h.since(lr, liveCursor{})
	got := []string{}
	for _, ev := range evs {
		b, _ := json.Marshal(ev.data)
		got = append(got, ev.name+"@"+ev.id.String()+string(b))
	}
	want := `output@6-0{"text":"hello "} skipped@6-1{"bytes":4} output@10-1{"text":"abcd"} truncated@10-2{}`
	if ended || strings.Join(got, " ") != want {
		t.Fatalf("events = %v", got)
	}
	if cur != (liveCursor{10, 2}) {
		t.Fatalf("cursor = %v", cur)
	}
	// Resuming from any event id gives what follows it, once.
	evs, _, _, _ = h.since(lr, liveCursor{6, 1})
	if len(evs) != 2 || evs[0].name != "output" || evs[1].name != "truncated" {
		t.Fatalf("resume = %+v", evs)
	}
	if evs, _, _, _ = h.since(lr, cur); len(evs) != 0 {
		t.Fatalf("nothing new = %+v", evs)
	}
	// An id that is no place in the output starts again from the start.
	for _, bad := range []liveCursor{{99, 0}, {3, 2}, {11, 0}, {6, 9}} {
		if evs, _, _, _ = h.since(lr, bad); len(evs) != 4 {
			t.Errorf("%v: %d events", bad, len(evs))
		}
	}
	// More output after the limit changes nothing.
	_ = h.append(1, 7, 15, 3, "fgh", 10)
	if evs, _, _, _ = h.since(lr, cur); len(evs) != 0 {
		t.Fatalf("after truncation = %+v", evs)
	}
	h.finish(1)
	if _, _, _, ended = h.since(lr, cur); !ended {
		t.Fatal("not ended")
	}
	if len(h.runs) != 0 {
		t.Fatal("the buffer is kept after the end")
	}
}

func TestLiveHubKeepsCharactersWhole(t *testing.T) {
	h := newLiveHub()
	_ = h.append(1, 1, 0, 4, "aéé", 4)
	lr := h.runs[1]
	if string(lr.text) != "aé" {
		t.Fatalf("text = %q", lr.text)
	}
	big := strings.Repeat("é", liveEventText)
	_ = h.append(2, 1, 0, int64(len(big)), big, 1<<20)
	evs, _, _, _ := h.since(h.runs[2], liveCursor{})
	total := 0
	for _, ev := range evs {
		s := ev.data.(map[string]string)["text"]
		if len(s) > liveEventText || !strings.HasPrefix(s, "é") {
			t.Fatalf("event of %d bytes", len(s))
		}
		total += len(s)
	}
	if total != len(big) || len(evs) < 2 {
		t.Fatalf("%d events, %d bytes", len(evs), total)
	}
}

func TestLiveHubLimits(t *testing.T) {
	h := newLiveHub()
	now := time.Now()
	h.now = func() time.Time { return now }
	for i := int64(0); i < liveMaxRunsPerHost; i++ {
		if err := h.append(i, 1, 0, 1, "x", 10); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.append(100, 1, 0, 1, "x", 10); err != errLiveBusy {
		t.Fatalf("host limit: %v", err)
	}
	if err := h.append(100, 2, 0, 1, "x", 10); err != nil {
		t.Fatalf("another host: %v", err)
	}
	// Runs that went quiet, and that nobody watches, make room.
	lr, release, _ := h.subscribe(0, 1, "u1")
	now = now.Add(liveIdle + time.Second)
	if err := h.append(101, 1, 0, 1, "x", 10); err != nil {
		t.Fatalf("after idle: %v", err)
	}
	if h.runs[0] != lr || h.runs[1] != nil {
		t.Fatal("a watched run must stay, a quiet one go")
	}
	release()
	release()
	if h.subs != 0 || h.perUser["u1"] != 0 {
		t.Fatalf("release twice: %d %v", h.subs, h.perUser)
	}

	// Streams: per account, per run.
	h = newLiveHub()
	var releases []func()
	for i := 0; i < liveMaxSubsPerUser; i++ {
		_, rel, err := h.subscribe(int64(i), 1, "u1")
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	if _, _, err := h.subscribe(99, 1, "u1"); err != errLiveBusy {
		t.Fatalf("user limit: %v", err)
	}
	for i := 0; i < liveMaxSubsPerRun; i++ {
		_, rel, err := h.subscribe(50, 1, fmt.Sprintf("u%d", i+2))
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, rel)
	}
	if _, _, err := h.subscribe(50, 1, "other"); err != errLiveBusy {
		t.Fatalf("run limit: %v", err)
	}
	for _, rel := range releases {
		rel()
	}
	if h.subs != 0 || len(h.runs) != 0 || len(h.perUser) != 0 {
		t.Fatalf("left: %d subs, %d runs, %v", h.subs, len(h.runs), h.perUser)
	}
}

// secondHost registers another host, db-1, with a job of the same key.
func (e *testEnv) secondHost() string {
	e.t.Helper()
	r := e.do("POST", "/api/enrollment-tokens", map[string]any{"name": "db", "expires_in_hours": 24})
	expect(e.t, r, 201)
	var tok struct {
		Token string `json:"token"`
	}
	r.json(e.t, &tok)
	r = e.agent("", "/register", protocol.RegisterRequest{Token: tok.Token, Host: protocol.HostInfo{Hostname: "db-1", Timezone: "UTC"}})
	expect(e.t, r, 201)
	var reg protocol.RegisterResponse
	r.json(e.t, &reg)
	expect(e.t, e.agent(reg.APIKey, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-backup", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "30 3 * * *", Command: "/usr/local/bin/backup.sh"},
	}}), 204)
	return reg.APIKey
}

// startRun starts a fully tracked run and returns its id.
func (e *testEnv) startRun(key, runID string) int64 {
	e.t.Helper()
	expect(e.t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: runID, JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: time.Now().Add(-time.Minute).UTC()},
	}}), 200)
	var id int64
	if err := e.server.Store.DB.QueryRow(`SELECT id FROM runs WHERE agent_run_id = ?`, runID).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func chunk(off int64, data string) protocol.OutputChunk {
	return protocol.OutputChunk{Offset: off, Size: int64(len(data)), Data: data}
}

func TestAgentOutputOnlyForItsOwnRuns(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, _ := e.agentJob()
	other := e.secondHost()
	id := e.startRun(key, "w-aaaa")

	expect(t, e.agent("", "/runs/w-aaaa/output", chunk(0, "x")), 401)
	// Another host does not see the run, even with a job of the same key.
	expect(t, e.agent(other, "/runs/w-aaaa/output", chunk(0, "x")), 404)
	expect(t, e.agent(key, "/runs/w-nope/output", chunk(0, "x")), 404)
	for _, bad := range []protocol.OutputChunk{{Offset: -1}, {Size: -1}, {Size: maxChunkSize + 1}, {Data: strings.Repeat("x", maxChunkData+1)}} {
		expect(t, e.agent(key, "/runs/w-aaaa/output", bad), 400)
	}
	expect(t, e.agent(key, "/runs/w-aaaa/output", chunk(0, "one\x00\n")), 204)
	lr := e.server.live.runs[id]
	if lr == nil || string(lr.text) != "one\n" {
		t.Fatalf("live = %+v", lr)
	}
	if e.server.live.runs[id].hostID == 0 || len(e.server.live.runs) != 1 {
		t.Fatal("wrong entry")
	}

	// A run of another kind does not stream.
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "j-1", JobKey: "k-backup", Source: protocol.SourceJournal, StartedAt: time.Now().Add(-time.Minute).UTC()},
	}}), 200)
	expect(t, e.agent(key, "/runs/j-1/output", chunk(0, "x")), 409)

	// The final event ends it: the buffer goes, later chunks are refused.
	end, code := time.Now().UTC(), 0
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-aaaa", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: time.Now().Add(-time.Minute).UTC(), EndedAt: &end, ExitCode: &code, Output: "one\n"},
	}}), 200)
	if e.server.live.runs[id] != nil {
		t.Fatal("the buffer outlived the run")
	}
	expect(t, e.agent(key, "/runs/w-aaaa/output", chunk(4, "late")), 410)
}

// sseEvent is one event read from a stream.
type sseEvent struct{ id, name, data string }

// stream opens a live stream and returns its events as they come.
func (e *testEnv) stream(ctx context.Context, path string, headers ...string) (*http.Response, <-chan sseEvent) {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	client := e.client
	if req.Header.Get("Authorization") != "" {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	ch := make(chan sseEvent, 100)
	go func() {
		defer close(ch)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if ev.name != "" {
					ch <- ev
				}
				ev = sseEvent{}
			case strings.HasPrefix(line, "id: "):
				ev.id = line[4:]
			case strings.HasPrefix(line, "event: "):
				ev.name = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[6:]
			}
		}
	}()
	return res, ch
}

func next(t *testing.T, ch <-chan sseEvent) sseEvent {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return sseEvent{}
}

func TestRunLiveStream(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, _ := e.agentJob()
	id := e.startRun(key, "w-bbbb")
	path := "/api/runs/" + itoa(id) + "/live"
	expect(t, e.agent(key, "/runs/w-bbbb/output", chunk(0, "\x1b[32mstep 1\x1b[0m\r\n")), 204)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	res, ch := e.stream(ctx, path)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream = %d %v", res.StatusCode, res.Header)
	}
	ev := next(t, ch)
	if ev.name != "output" || ev.id != "17-0" || ev.data != `{"text":"\u001b[32mstep 1\u001b[0m\r\n"}` {
		t.Fatalf("first = %+v", ev)
	}
	// Output that comes later is pushed at once.
	expect(t, e.agent(key, "/runs/w-bbbb/output", chunk(20, "step 2\n")), 204)
	if ev = next(t, ch); ev.name != "skipped" || ev.data != `{"bytes":3}` || ev.id != "17-1" {
		t.Fatalf("skipped = %+v", ev)
	}
	if ev = next(t, ch); ev.name != "output" || ev.id != "24-1" {
		t.Fatalf("second = %+v", ev)
	}

	// A reconnection resumes after its last event, without duplicates.
	_, ch2 := e.stream(ctx, path, "Last-Event-ID", "17-1")
	if ev = next(t, ch2); ev.name != "output" || ev.data != `{"text":"step 2\n"}` {
		t.Fatalf("resumed = %+v", ev)
	}

	end, code := time.Now().UTC(), 3
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-bbbb", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: time.Now().Add(-time.Minute).UTC(), EndedAt: &end, ExitCode: &code, Output: "all\n"},
	}}), 200)
	for _, c := range []<-chan sseEvent{ch, ch2} {
		ev = next(t, c)
		var d liveEnd
		if ev.name != "end" || json.Unmarshal([]byte(ev.data), &d) != nil || d.Status != store.StatusFailed || d.ExitCode == nil || *d.ExitCode != 3 || d.EndedAt == nil {
			t.Fatalf("end = %+v", ev)
		}
		if _, open := <-c; open {
			t.Fatal("the stream stays open after the end")
		}
	}
	// A finished run: the end at once.
	_, ch3 := e.stream(ctx, path)
	if ev = next(t, ch3); ev.name != "end" {
		t.Fatalf("finished = %+v", ev)
	}
	expect(t, e.do("GET", "/api/runs/999/live", nil), 404)
	waitFor(t, func() bool { return e.server.live.subs == 0 && len(e.server.live.runs) == 0 })
}

// waitFor waits for cond, at most 5 seconds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func TestRunLiveClosesWithTheClient(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, _ := e.agentJob()
	id := e.startRun(key, "w-cccc")
	ctx, cancel := context.WithCancel(t.Context())
	res, _ := e.stream(ctx, "/api/runs/"+itoa(id)+"/live")
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	waitFor(t, func() bool {
		e.server.live.mu.Lock()
		defer e.server.live.mu.Unlock()
		return e.server.live.subs == 1
	})
	cancel()
	// The handler leaves, its stream is released, and the run nobody
	// watches nor streams to is dropped.
	waitFor(t, func() bool {
		e.server.live.mu.Lock()
		defer e.server.live.mu.Unlock()
		return e.server.live.subs == 0 && len(e.server.live.runs) == 0
	})
}

// TestRunLiveOutlastsServerTimeouts: the server's read and write timeouts
// (60 s in cmd/croncrow) do not cut a stream.
func TestRunLiveOutlastsServerTimeouts(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, _ := e.agentJob()
	id := e.startRun(key, "w-eeee")
	srv := httptest.NewUnstartedServer(e.server.Handler())
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	srv.Start()
	defer srv.Close()
	slow := &testEnv{t: t, srv: srv, server: e.server, client: e.client}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, ch := slow.stream(ctx, "/api/runs/"+itoa(id)+"/live")
	time.Sleep(time.Second)
	expect(t, e.agent(key, "/runs/w-eeee/output", chunk(0, "late line\n")), 204)
	if ev := next(t, ch); ev.name != "output" || ev.data != `{"text":"late line\n"}` {
		t.Fatalf("event = %+v", ev)
	}
}

func TestRunLiveAccess(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, _ := e.agentJob()
	id := e.startRun(key, "w-dddd")
	path := "/api/runs/" + itoa(id) + "/live"
	expect(t, e.agent(key, "/runs/w-dddd/output", chunk(0, "secret-ish\n")), 204)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	anon := &testEnv{t: t, srv: e.srv, server: e.server, client: &http.Client{}}
	expect(t, anon.do("GET", path, nil), 401)
	// A viewer reads run output, live too.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")
	_, ch := v.stream(ctx, path)
	if ev := next(t, ch); ev.name != "output" {
		t.Fatalf("viewer = %+v", ev)
	}
	// API tokens need the runs:output scope, as for the stored output.
	read := e.createToken("read").Token
	expect(t, e.bearer("GET", path, read, ""), 403)
	expect(t, e.bearer("GET", "/api/runs/"+itoa(id), read, ""), 403)
	out := e.createToken("out", store.ScopeRunOutput).Token
	res, ch := e.stream(ctx, path, "Authorization", "Bearer "+out)
	if res.StatusCode != 200 {
		t.Fatalf("token: %d", res.StatusCode)
	}
	if ev := next(t, ch); ev.name != "output" {
		t.Fatalf("token = %+v", ev)
	}
	// Streams per account are bounded.
	for i := 1; i < liveMaxSubsPerUser; i++ {
		e.stream(ctx, path, "Authorization", "Bearer "+out)
	}
	waitFor(t, func() bool {
		e.server.live.mu.Lock()
		defer e.server.live.mu.Unlock()
		return e.server.live.subs == liveMaxSubsPerUser+1
	})
	expect(t, e.bearer("GET", path, out, ""), 429)
}

func TestResourceUsage(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, jobID := e.agentJob()
	path := "/api/jobs/" + itoa(jobID)
	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	i64 := func(v int64) *int64 { return &v }
	code := 0
	ev := func(id string, at time.Time, src string, u *protocol.ResourceUsage) protocol.RunEvent {
		end := at.Add(time.Second)
		return protocol.RunEvent{RunID: id, JobKey: "k-backup", Source: src, StartedAt: at, EndedAt: &end, ExitCode: &code, Usage: u}
	}
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		// A 0.6 agent: nothing.
		ev("w-old", start, protocol.SourceWrapper, nil),
		// Linux: everything; a negative number is dropped.
		ev("w-linux", start.Add(time.Minute), protocol.SourceWrapper, &protocol.ResourceUsage{CPUUserMs: i64(1200), CPUSystemMs: i64(300),
			MaxRSSBytes: i64(50 << 20), IOReadBytes: i64(4096), IOWriteBytes: i64(-5)}),
		// Usage is only taken from fully tracked runs.
		ev("j-1", start.Add(2*time.Minute), protocol.SourceJournal, &protocol.ResourceUsage{CPUUserMs: i64(1)}),
	}}), 200)
	var runs paged[runDTO]
	e.do("GET", path+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 3 {
		t.Fatalf("runs = %+v", runs)
	}
	journal, linux, old := runs.Items[0], runs.Items[1], runs.Items[2]
	if old.CPUUserMs != nil || old.MaxRSSBytes != nil || journal.CPUUserMs != nil {
		t.Fatalf("usage where none = %+v %+v", old, journal)
	}
	if *linux.CPUUserMs != 1200 || *linux.CPUSystemMs != 300 || *linux.MaxRSSBytes != 50<<20 || *linux.IOReadBytes != 4096 || linux.IOWriteBytes != nil {
		t.Fatalf("linux = %+v", linux)
	}
	raw := e.do("GET", "/api/runs/"+itoa(linux.ID), nil)
	if !strings.Contains(string(raw.body), `"max_rss_bytes":52428800`) || !strings.Contains(string(raw.body), `"io_write_bytes":null`) {
		t.Fatalf("run = %s", raw.body)
	}
	rows, err := csv.NewReader(strings.NewReader(string(e.do("GET", path+"/runs.csv", nil).body))).ReadAll()
	if err != nil || len(rows) != 4 || strings.Join(rows[0][10:15], ",") != "cpu_user_ms,cpu_system_ms,max_rss_bytes,io_read_bytes,io_write_bytes" ||
		strings.Join(rows[2][10:15], ",") != "1200,300,52428800,4096," || strings.Join(rows[3][10:15], ",") != ",,,," {
		t.Fatalf("csv = %v %v", rows, err)
	}
	var trend trendDTO
	e.do("GET", path+"/trends", nil).json(t, &trend)
	if len(trend.Points) != 3 || trend.Points[0].CPUMs != nil || *trend.Points[1].CPUMs != 1500 || *trend.Points[1].MaxRSSBytes != 50<<20 || trend.Points[1].IOWriteBytes != nil {
		t.Fatalf("trend = %+v", trend.Points)
	}
}

func TestResourceAlerts(t *testing.T) {
	e := newEnv(t)
	e.setup()
	key, jobID := e.agentJob()
	path := "/api/jobs/" + itoa(jobID)
	var j jobDTO
	e.do("GET", path, nil).json(t, &j)
	if j.MaxMemoryMB != nil || j.MaxCPUSeconds != nil {
		t.Fatalf("defaults = %+v", j)
	}
	for _, bad := range []map[string]any{
		{"max_memory_mb": 0}, {"max_memory_mb": maxMemoryMB + 1}, {"max_memory_mb": "1G"}, {"max_memory_mb": 1.5},
		{"max_cpu_seconds": 0}, {"max_cpu_seconds": maxCPUSeconds + 1}, {"max_cpu_seconds": true},
	} {
		expect(t, e.do("PATCH", path, bad), 400)
	}
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	expect(t, e.as("v@example.com", "long enough pw").do("PATCH", path, map[string]any{"max_memory_mb": 10}), 403)
	r := e.do("PATCH", path, map[string]any{"max_memory_mb": 100, "max_cpu_seconds": 60})
	expect(t, r, 200)
	r.json(t, &j)
	if *j.MaxMemoryMB != 100 || *j.MaxCPUSeconds != 60 {
		t.Fatalf("patched = %+v", j)
	}
	var audit struct {
		Items []struct {
			Details string `json:"details"`
		} `json:"items"`
	}
	e.do("GET", "/api/audit", nil).json(t, &audit)
	if len(audit.Items) == 0 || !strings.Contains(audit.Items[0].Details, "max_memory_mb: 100") {
		t.Fatalf("audit = %+v", audit)
	}

	i64 := func(v int64) *int64 { return &v }
	code := 0
	start := time.Now().Add(-time.Hour).UTC()
	send := func(id string, u *protocol.ResourceUsage) {
		end := start.Add(time.Second)
		expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
			{RunID: id, JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code, Usage: u},
		}}), 200)
		start = start.Add(time.Minute)
	}
	send("w-ok", &protocol.ResourceUsage{CPUUserMs: i64(1000), CPUSystemMs: i64(1000), MaxRSSBytes: i64(100 << 20)})
	send("w-none", nil)
	send("w-mem", &protocol.ResourceUsage{CPUUserMs: i64(1000), CPUSystemMs: i64(1000), MaxRSSBytes: i64(300 << 20)})
	send("w-both", &protocol.ResourceUsage{CPUUserMs: i64(50000), CPUSystemMs: i64(20000), MaxRSSBytes: i64(300 << 20)})
	var alerts paged[alertDTO]
	e.do("GET", "/api/alerts", nil).json(t, &alerts)
	if alerts.Total != 2 {
		t.Fatalf("alerts = %+v", alerts.Items)
	}
	both, mem := alerts.Items[0], alerts.Items[1]
	if mem.Kind != store.AlertDuration || mem.Title != "backup used too much memory on web-1" || !strings.Contains(mem.Message, "300.0 MB of memory, more than its maximum of 100 MB") ||
		mem.ResolvedAt == nil {
		t.Errorf("memory alert = %+v", mem)
	}
	if both.Title != "backup used too much memory and CPU time on web-1" || !strings.Contains(both.Message, "1m10s of CPU time, more than its maximum of 1m0s") {
		t.Errorf("both = %+v", both)
	}
	// Off again.
	r = e.do("PATCH", path, map[string]any{"max_memory_mb": nil, "max_cpu_seconds": nil})
	r.json(t, &j)
	if j.MaxMemoryMB != nil || j.MaxCPUSeconds != nil {
		t.Fatalf("cleared = %+v", j)
	}
}
