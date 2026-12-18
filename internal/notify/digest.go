package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// EventDigest is the channel event of the weekly digest. Channels opt in
// to it; it is not an alert.
const EventDigest = "digest"

// Events lists every event a channel may subscribe to.
func Events() []string { return append(append([]string{}, store.AlertTypes...), EventDigest) }

// DigestMessage builds the weekly digest message. link points to the
// server (empty when no public URL is set).
func DigestMessage(g *store.Digest, link, serverURL string) Message {
	return Message{
		Type: EventDigest, Title: DigestTitle(g), Text: DigestText(g, plainText), URL: link, ServerURL: serverURL,
		Time: g.To, Digest: g,
	}
}

// DigestTitle names the period, like "Weekly digest, Dec 11 to Dec 18".
func DigestTitle(g *store.Digest) string {
	return fmt.Sprintf("Weekly digest, %s to %s", g.From.Format("Jan 2"), g.To.Format("Jan 2"))
}

// textStyle says how to write bold text for a destination.
type textStyle func(string) string

var (
	plainText     textStyle = func(s string) string { return s }
	markdownText  textStyle = func(s string) string { return "**" + s + "**" }
	slackMarkdown textStyle = func(s string) string { return "*" + s + "*" }
)

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func where(host string) string {
	if host == "" {
		return " (push check)"
	}
	return " on " + host
}

// DigestText writes the digest as short text: one line for a quiet week,
// else the totals and the lists that are not empty.
func DigestText(g *store.Digest, bold textStyle) string {
	if g.Quiet() {
		if g.Runs == 0 {
			return "A quiet week: nothing ran and nothing went wrong."
		}
		return fmt.Sprintf("A quiet week: %s, no failure, no missed run, no host offline.", plural(g.Runs, "run", "runs"))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Past 7 days: %s, %s, %s.", plural(g.Runs, "run", "runs"), plural(g.Failures, "failure", "failures"),
		plural(g.Missed, "missed run", "missed runs"))
	if len(g.TopFailing) > 0 {
		b.WriteString("\n\n" + bold("Failed most") + "\n")
		for _, j := range g.TopFailing {
			fmt.Fprintf(&b, "• %s%s: %s\n", j.Label, where(j.Hostname), plural(j.Failures, "failure", "failures"))
		}
	}
	if len(g.Slowest) > 0 {
		b.WriteString("\n" + bold("Slowest") + "\n")
		for _, j := range g.Slowest {
			fmt.Fprintf(&b, "• %s%s: longest %s, median %s\n", j.Label, where(j.Hostname), formatDuration(j.LongestMs), formatDuration(j.MedianMs))
		}
	}
	if len(g.OfflineHosts) > 0 {
		b.WriteString("\n" + bold("Went offline") + "\n")
		for _, h := range g.OfflineHosts {
			fmt.Fprintf(&b, "• %s: %s\n", h.Hostname, plural(h.Times, "time", "times"))
		}
	}
	if g.Silenced > 0 {
		fmt.Fprintf(&b, "\n%s during silences, not sent.", plural(g.Silenced, "alert", "alerts"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// SampleDigest returns a digest with a bit of everything, to check and
// preview templates.
func SampleDigest(now time.Time) Message {
	g := &store.Digest{
		From: now.AddDate(0, 0, -7), To: now, Runs: 1204, Failures: 4, Missed: 1, Silenced: 2,
		TopFailing:   []store.DigestFailing{{JobID: 12, Label: "backup", Hostname: "db-1", Failures: 3}, {JobID: 30, Label: "nightly-report", Failures: 1}},
		Slowest:      []store.DigestSlow{{JobID: 7, Label: "vacuum", Hostname: "db-1", LongestMs: 3_720_000, MedianMs: 2_400_000}},
		OfflineHosts: []store.DigestOffline{{HostID: 3, Hostname: "web-2", Times: 2}},
	}
	return DigestMessage(g, "https://croncrow.example.com/", "https://croncrow.example.com")
}
