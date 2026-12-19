package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestNormalizeTags(t *testing.T) {
	cases := []struct {
		in   []string
		want string // "error" for a refusal
	}{
		{nil, "[]"},
		{[]string{}, "[]"},
		{[]string{"backups"}, "[backups]"},
		{[]string{" Web ", "db", "web", ""}, "[db web]"},
		{[]string{"project-x", "eu_west", "2024"}, "[2024 eu_west project-x]"},
		{[]string{strings.Repeat("a", 32)}, "[" + strings.Repeat("a", 32) + "]"},
		{[]string{strings.Repeat("a", 33)}, "error"},
		{[]string{"-dash"}, "error"},
		{[]string{"_under"}, "error"},
		{[]string{"two words"}, "error"},
		{[]string{"émoji"}, "error"},
		{[]string{"a,b"}, "error"},
		{[]string{"a/b"}, "error"},
		{[]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}, "[a b c d e f g h i j]"},
		{[]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}, "error"},
	}
	for _, c := range cases {
		got, err := NormalizeTags(c.in)
		switch {
		case c.want == "error" && err == nil:
			t.Errorf("%q: accepted as %v", c.in, got)
		case c.want != "error" && (err != nil || fmt.Sprint(got) != c.want):
			t.Errorf("%q: %v %v, want %s", c.in, got, err, c.want)
		}
	}
}

func TestJobAndHostTags(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/bin/dump"},
		{Key: "sitemap", Type: protocol.JobCron, Schedule: "0 4 * * *", Command: "/bin/sitemap"},
		{Key: "gone", Type: protocol.JobCron, Schedule: "0 5 * * *", Command: "/bin/gone"},
	}); err != nil {
		t.Fatal(err)
	}
	dump, _ := s.JobByKey(ctx, h.ID, "dump")
	sitemap, _ := s.JobByKey(ctx, h.ID, "sitemap")
	gone, _ := s.JobByKey(ctx, h.ID, "gone")
	if len(dump.Tags) != 0 || dump.Tags == nil || len(dump.EffectiveTags()) != 0 {
		t.Fatalf("new job tags = %#v", dump.Tags)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SetJobTags(ctx, dump.ID, []string{"backups", "db"}))
	must(s.SetJobTags(ctx, gone.ID, []string{"backups", "legacy"}))
	must(s.SetHostTags(ctx, h.ID, []string{"web", "db"}))
	must(s.SetJobTags(ctx, sitemap.ID, []string{"seo"}))
	must(s.SetJobTags(ctx, sitemap.ID, []string{"web"})) // replaces
	// The job "gone" disappears from the inventory: its tags stay, it no longer counts.
	must(s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/bin/dump"},
		{Key: "sitemap", Type: protocol.JobCron, Schedule: "0 4 * * *", Command: "/bin/sitemap"},
	}))

	dump, _ = s.JobByID(ctx, dump.ID)
	if fmt.Sprint(dump.Tags, dump.HostTags, dump.EffectiveTags()) != "[backups db] [db web] [backups db web]" {
		t.Fatalf("dump = %v %v %v", dump.Tags, dump.HostTags, dump.EffectiveTags())
	}
	if hh, _ := s.HostByID(ctx, h.ID); fmt.Sprint(hh.Tags) != "[db web]" {
		t.Fatalf("host tags = %v", hh.Tags)
	}

	// Filters: own tags and the host's.
	for tag, want := range map[string]int{"backups": 1, "web": 2, "db": 2, "seo": 0, "legacy": 0, "nothing": 0} {
		jobs, total, err := s.JobsPage(ctx, JobFilter{Tag: tag})
		if err != nil || total != want || len(jobs) != want {
			t.Errorf("tag %s: %d jobs %v, want %d", tag, total, err, want)
		}
	}
	if counts, _ := s.StatusCounts(ctx, "backups", AllTeams()); counts[JobUnknown] != 1 {
		t.Errorf("status counts = %v", counts)
	}
	if counts, _ := s.StatusCounts(ctx, "", AllTeams()); counts[JobUnknown] != 2 {
		t.Errorf("status counts = %v", counts)
	}

	tags, err := s.Tags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(tags) != "[{backups 1 0} {db 2 1} {legacy 0 0} {web 2 1}]" {
		t.Errorf("tags = %v", tags)
	}

	// What an alert carries.
	for _, c := range []struct {
		host, job *int64
		want      string
	}{
		{nil, &dump.ID, "[backups db web]"},
		{&h.ID, &sitemap.ID, "[db web]"},
		{&h.ID, nil, "[db web]"},
		{nil, nil, "[]"},
		{nil, ptr(int64(999)), "[]"},
	} {
		if got, err := s.TagsFor(ctx, c.host, c.job); err != nil || fmt.Sprint(got) != c.want {
			t.Errorf("TagsFor(%v, %v) = %v %v, want %s", c.host, c.job, got, err, c.want)
		}
	}

	// Removing a host forgets its tags and its jobs'.
	must(s.DeleteHost(ctx, h.ID))
	if tags, _ := s.Tags(ctx); len(tags) != 0 {
		t.Errorf("tags after deleting the host = %v", tags)
	}
}

func ptr(v int64) *int64 { return &v }

func TestTagScopedSilencesAndChannels(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/bin/dump"}})
	dump, _ := s.JobByKey(ctx, h.ID, "dump")
	_ = s.SetJobTags(ctx, dump.ID, []string{"backups"})
	now := time.Now()
	end := now.Add(time.Hour)
	if err := s.CreateSilence(ctx, &Silence{Tag: "backups", StartsAt: now.Add(-time.Minute), EndsAt: &end}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Silences(ctx)
	if len(list) != 1 || list[0].Tag != "backups" || list[0].HostID != nil || list[0].JobID != nil {
		t.Fatalf("silences = %+v", list)
	}
	if ok, _ := s.Silenced(ctx, &h.ID, &dump.ID, now); !ok {
		t.Error("the tagged job is not silenced")
	}
	if ok, _ := s.Silenced(ctx, &h.ID, nil, now); ok {
		t.Error("the host (untagged) is silenced")
	}
	_ = s.SetHostTags(ctx, h.ID, []string{"backups"})
	if ok, _ := s.Silenced(ctx, &h.ID, nil, now); !ok {
		t.Error("the tagged host is not silenced")
	}
	if ok, _ := s.Silenced(ctx, &h.ID, &dump.ID, end.Add(time.Minute)); ok {
		t.Error("silenced after the end")
	}

	c := &Channel{Name: "mail", Type: "email", Config: map[string]string{"to": "a@example.com"}, Events: AlertTypes, Enabled: true,
		Tags: []string{"backups"}, ExcludeTags: []string{"legacy", "dev"}}
	if err := s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ChannelByID(ctx, c.ID)
	if fmt.Sprint(got.Tags, got.ExcludeTags) != "[backups] [dev legacy]" {
		t.Fatalf("channel = %+v", got)
	}
	got.Tags, got.ExcludeTags = nil, nil
	_ = s.SaveChannel(ctx, got)
	if got, _ = s.ChannelByID(ctx, c.ID); len(got.Tags) != 0 || len(got.ExcludeTags) != 0 || got.Tags == nil {
		t.Fatalf("cleared channel = %#v", got)
	}
}
