package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestNormalizeRunbook(t *testing.T) {
	cases := []struct {
		in, want string
		err      bool
	}{
		{"", "", false},
		{"  \n\t ", "", false},
		{"# Restore\r\n\r\n1. Stop\r\n", "# Restore\n\n1. Stop", false},
		{"a\rb", "a\nb", false},
		{"<script>alert(1)</script>", "<script>alert(1)</script>", false},
		{"a\x00b", "", true},
		{"bad \xff utf-8", "", true},
		{strings.Repeat("é", MaxRunbookBytes/2), strings.Repeat("é", MaxRunbookBytes/2), false},
		{strings.Repeat("é", MaxRunbookBytes/2) + "x", "", true},
	}
	for _, c := range cases {
		got, err := NormalizeRunbook(c.in)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%.40q: %.40q %v", c.in, got, err)
		}
	}
}

func runbookJobs(t *testing.T, s *Store) (*Host, *Job, *Job) {
	t.Helper()
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/bin/dump"},
		{Key: "sitemap", Type: protocol.JobCron, Schedule: "0 4 * * *", Command: "/bin/sitemap"},
	}); err != nil {
		t.Fatal(err)
	}
	dump, _ := s.JobByKey(ctx, h.ID, "dump")
	sitemap, _ := s.JobByKey(ctx, h.ID, "sitemap")
	return h, dump, sitemap
}

func TestRunbookVersions(t *testing.T) {
	s := newStore(t)
	_, dump, _ := runbookJobs(t, s)
	u, err := s.CreateUser(ctx, "ops@example.com", "x", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	k := RunbookKey{JobID: dump.ID}
	if _, err := s.Runbook(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no runbook: %v", err)
	}
	if _, err := s.RunbookVersions(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no versions: %v", err)
	}
	// Deleting what does not exist changes nothing.
	if v, changed, err := s.SaveRunbook(ctx, k, "", &u.ID, u.Email, time.Now()); err != nil || changed || v != 0 {
		t.Fatalf("delete nothing = %d %v %v", v, changed, err)
	}
	at := time.Unix(1_800_000_000, 0).UTC()
	if v, changed, err := s.SaveRunbook(ctx, k, "# Dump\n\nCheck the disk.", &u.ID, u.Email, at); err != nil || !changed || v != 1 {
		t.Fatalf("first save = %d %v %v", v, changed, err)
	}
	// The same body again: no new version.
	if v, changed, err := s.SaveRunbook(ctx, k, "# Dump\n\nCheck the disk.", &u.ID, u.Email, at); err != nil || changed || v != 1 {
		t.Fatalf("same save = %d %v %v", v, changed, err)
	}
	if v, changed, err := s.SaveRunbook(ctx, k, "# Dump\n\nCheck the disk, then rerun.", nil, "API token ci", at.Add(time.Hour)); err != nil || !changed || v != 2 {
		t.Fatalf("second save = %d %v %v", v, changed, err)
	}
	rb, err := s.Runbook(ctx, k)
	if err != nil || rb.Version != 2 || rb.UpdatedBy != "API token ci" || !rb.UpdatedAt.Equal(at.Add(time.Hour)) || rb.JobID == nil || *rb.JobID != dump.ID || rb.Tag != "" {
		t.Fatalf("runbook = %+v %v", rb, err)
	}
	// Deleting keeps the history, as an empty version.
	if v, changed, err := s.SaveRunbook(ctx, k, "", &u.ID, u.Email, at.Add(2*time.Hour)); err != nil || !changed || v != 3 {
		t.Fatalf("delete = %d %v %v", v, changed, err)
	}
	if _, err := s.Runbook(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted runbook: %v", err)
	}
	list, err := s.RunbookVersions(ctx, k)
	if err != nil || len(list) != 3 || list[0].Version != 3 || list[0].Body != "" || list[2].Version != 1 || list[2].Email != u.Email ||
		list[2].UserID == nil || *list[2].UserID != u.ID || list[1].UserID != nil {
		t.Fatalf("versions = %+v %v", list, err)
	}
	// Saved again, numbering goes on.
	if v, _, err := s.SaveRunbook(ctx, k, "back", &u.ID, u.Email, at); err != nil || v != 4 {
		t.Fatalf("save after delete = %d %v", v, err)
	}
	// Only the latest versions are kept.
	for i := 0; i < MaxRunbookVersions+5; i++ {
		if _, _, err := s.SaveRunbook(ctx, k, fmt.Sprintf("v%d", i), &u.ID, u.Email, at); err != nil {
			t.Fatal(err)
		}
	}
	list, _ = s.RunbookVersions(ctx, k)
	if len(list) != MaxRunbookVersions || list[0].Version != 4+MaxRunbookVersions+5 || list[len(list)-1].Version != list[0].Version-MaxRunbookVersions+1 {
		t.Fatalf("kept %d versions, %d to %d", len(list), list[len(list)-1].Version, list[0].Version)
	}
	// The account's deletion keeps the versions it saved.
	if err := s.DeleteUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = s.RunbookVersions(ctx, k)
	if len(list) != MaxRunbookVersions || list[0].UserID != nil || list[0].Email != u.Email {
		t.Fatalf("versions after the account's deletion = %+v", list[0])
	}
	// The job's deletion deletes its runbook.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, dump.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM runbooks) + (SELECT COUNT(*) FROM runbook_versions)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left: %d %v", n, err)
	}
}

func TestTagRunbooks(t *testing.T) {
	s := newStore(t)
	h, dump, sitemap := runbookJobs(t, s)
	now := time.Now()
	for tag, body := range map[string]string{"backups": "# Backups", "web": "# Web", "unused": "# Unused"} {
		if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: tag}, body, nil, "", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SaveRunbook(ctx, RunbookKey{JobID: sitemap.ID}, "# Sitemap", nil, "", now); err != nil {
		t.Fatal(err)
	}
	tags := func(list []Runbook) string {
		var out []string
		for _, rb := range list {
			out = append(out, rb.Tag)
		}
		return strings.Join(out, ",")
	}
	if list, err := s.TagRunbooks(ctx, nil); err != nil || tags(list) != "backups,unused,web" {
		t.Fatalf("tag runbooks = %s %v", tags(list), err)
	}
	if list, err := s.TagRunbooks(ctx, []string{"web", "db"}); err != nil || tags(list) != "web" || list[0].Body != "# Web" {
		t.Fatalf("runbooks of web, db = %+v %v", list, err)
	}
	if list, err := s.TagRunbooks(ctx, []string{}); err != nil || len(list) != 0 {
		t.Fatalf("runbooks of no tag = %+v %v", list, err)
	}
	if list, err := s.Runbooks(ctx); err != nil || len(list) != 4 || list[0].JobID == nil || *list[0].JobID != sitemap.ID {
		t.Fatalf("all runbooks = %+v %v", list, err)
	}
	has := func() string {
		m, err := s.JobsWithRunbook(ctx, []int64{dump.ID, sitemap.ID, dump.ID, 9999})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(m[dump.ID], m[sitemap.ID], len(m))
	}
	if got := has(); got != "false true 1" {
		t.Fatalf("with a runbook: %s", got)
	}
	// Through the job's own tag, then through its host's.
	if err := s.SetJobTags(ctx, dump.ID, []string{"backups"}); err != nil {
		t.Fatal(err)
	}
	if got := has(); got != "true true 2" {
		t.Fatalf("with a runbook (job tag): %s", got)
	}
	if err := s.SetJobTags(ctx, dump.ID, []string{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostTags(ctx, h.ID, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if got := has(); got != "true true 2" {
		t.Fatalf("with a runbook (host tag): %s", got)
	}
	seen, err := s.JobTagsIn(ctx, AllTeams())
	if err != nil || len(seen) != 1 || !seen["web"] {
		t.Fatalf("job tags = %v %v", seen, err)
	}
	if seen, _ := s.JobTagsIn(ctx, OnlyTeams()); len(seen) != 0 {
		t.Fatalf("job tags of no team = %v", seen)
	}
	if seen, _ := s.JobTagsIn(ctx, OnlyTeams(DefaultTeamID)); !seen["web"] {
		t.Fatalf("job tags of the default team = %v", seen)
	}
	// A deleted tag runbook no longer counts.
	if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: "web"}, "", nil, "", now); err != nil {
		t.Fatal(err)
	}
	if got := has(); got != "false true 1" {
		t.Fatalf("after deleting the tag's runbook: %s", got)
	}
}

func TestTagRunbookLimit(t *testing.T) {
	s := newStore(t)
	now := time.Now()
	for i := 0; i < MaxTagRunbooks; i++ {
		if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: fmt.Sprintf("t%d", i)}, "x", nil, "", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: "one-more"}, "x", nil, "", now); !errors.Is(err, ErrTooMany) {
		t.Fatalf("past the limit: %v", err)
	}
	// Existing ones still change.
	if _, changed, err := s.SaveRunbook(ctx, RunbookKey{Tag: "t1"}, "y", nil, "", now); err != nil || !changed {
		t.Fatalf("change: %v %v", changed, err)
	}
	// A deleted one makes room, and its history goes.
	if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: "t2"}, "", nil, "", now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveRunbook(ctx, RunbookKey{Tag: "one-more"}, "x", nil, "", now); err != nil {
		t.Fatalf("after a deletion: %v", err)
	}
	if _, err := s.RunbookVersions(ctx, RunbookKey{Tag: "t2"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("history of the deleted one: %v", err)
	}
}
