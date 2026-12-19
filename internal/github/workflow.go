package github

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"go.yaml.in/yaml/v3"
)

// Limits of what a workflow file may hold.
const (
	// MaxWorkflowFile bounds a workflow file read (GitHub's own limit
	// on what Actions reads is far lower than what this allows).
	MaxWorkflowFile = 512 << 10
	// MaxCronsPerWorkflow bounds the crons kept of one workflow.
	MaxCronsPerWorkflow = 20
	// maxCronLength bounds one cron expression.
	maxCronLength = 100
)

// Workflow is what a workflow file says of its schedule.
type Workflow struct {
	// Name is the workflow's name ("" when it has none).
	Name string
	// Entries are the entries of its "on: schedule", in order.
	Entries []ScheduleEntry
}

// ScheduleEntry is one entry of a workflow's "on: schedule": its cron with
// the spaces collapsed, and its timezone key ("" when it has none; GitHub
// ignores it, Forgejo reads it).
type ScheduleEntry struct {
	Cron     string
	Timezone string
	// NotCron says why an entry is not a cron entry ("": it is one).
	NotCron string
}

// ParseWorkflow reads a workflow file's name and the entries of its
// "on: schedule", without judging the crons: each runner has its own
// rules. A workflow that is not
// triggered by a schedule, or only names it ("on: schedule",
// "on: [push, schedule]"), has none.
func ParseWorkflow(file []byte) (*Workflow, error) {
	if len(file) > MaxWorkflowFile {
		return nil, fmt.Errorf("the workflow file is larger than %d KiB", MaxWorkflowFile>>10)
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(file))
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("the workflow file is not valid YAML: %w", yamlError(err))
	}
	root := deref(&doc)
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = deref(root.Content[0])
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the workflow file is not a mapping")
	}
	w := &Workflow{}
	if n := mapValue(root, "name"); n != nil && n.Kind == yaml.ScalarNode {
		w.Name = strings.TrimSpace(n.Value)
	}
	on := mapValue(root, "on")
	if on == nil || on.Kind != yaml.MappingNode {
		return w, nil
	}
	sched := mapValue(on, "schedule")
	if sched == nil || sched.Kind != yaml.SequenceNode {
		return w, nil
	}
	for _, item := range sched.Content {
		item = deref(item)
		if item.Kind != yaml.MappingNode {
			w.Entries = append(w.Entries, ScheduleEntry{NotCron: "(not a cron entry)"})
			continue
		}
		v := mapValue(item, "cron")
		if v == nil || v.Kind != yaml.ScalarNode {
			w.Entries = append(w.Entries, ScheduleEntry{NotCron: "(no cron)"})
			continue
		}
		e := ScheduleEntry{Cron: strings.Join(strings.Fields(v.Value), " ")}
		if z := mapValue(item, "timezone"); z != nil && z.Kind == yaml.ScalarNode {
			e.Timezone = strings.TrimSpace(z.Value)
		}
		w.Entries = append(w.Entries, e)
	}
	return w, nil
}

// Schedules returns the crons of a workflow file's "on: schedule" (in
// order, without repeats), and the entries that are not valid GitHub crons
// (five fields, no @-macro, in UTC). A workflow that is not triggered by a
// schedule, or only names it ("on: schedule", "on: [push, schedule]"),
// has none.
func Schedules(file []byte) (crons, invalid []string, err error) {
	w, err := ParseWorkflow(file)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, e := range w.Entries {
		if e.NotCron != "" {
			invalid = append(invalid, e.NotCron)
			continue
		}
		expr := e.Cron
		if !ValidCron(expr) {
			invalid = append(invalid, cut(expr, maxCronLength))
			continue
		}
		if seen[expr] {
			continue
		}
		if len(crons) == MaxCronsPerWorkflow {
			invalid = append(invalid, expr+" (too many crons)")
			continue
		}
		seen[expr] = true
		crons = append(crons, expr)
	}
	return crons, invalid, nil
}

// ValidCron reports whether expr is a cron GitHub runs: five fields that
// parse (GitHub has no @-macros and no seconds).
func ValidCron(expr string) bool {
	if expr == "" || len(expr) > maxCronLength || strings.HasPrefix(expr, "@") || len(strings.Fields(expr)) != 5 {
		return false
	}
	_, err := cronexpr.Parse(expr)
	return err == nil
}

// deref follows an alias to the node it names.
func deref(n *yaml.Node) *yaml.Node {
	for i := 0; n.Kind == yaml.AliasNode && n.Alias != nil && i < 10; i++ {
		n = n.Alias
	}
	return n
}

// mapValue returns the value of key in a mapping (nil when absent). The
// key is matched as written: "on" stays "on", whatever YAML 1.1 says.
func mapValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := deref(m.Content[i]); k.Kind == yaml.ScalarNode && k.Value == key {
			return deref(m.Content[i+1])
		}
	}
	return nil
}

// yamlError keeps the first line of a YAML error.
func yamlError(err error) error {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return errors.New(cut(msg, 200))
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
