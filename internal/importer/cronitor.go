package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxCronitorFile bounds a Cronitor export.
const MaxCronitorFile = 1 << 20

// crMonitor is a Cronitor monitor, as GET /api/monitors lists it or as
// cronitor.yaml defines it.
type crMonitor struct {
	Key          string   `json:"key" yaml:"key"`
	Name         string   `json:"name" yaml:"name"`
	Type         string   `json:"type" yaml:"type"`
	Schedule     string   `json:"schedule" yaml:"schedule"`
	Schedules    []string `json:"schedules" yaml:"schedules"`
	Timezone     string   `json:"timezone" yaml:"timezone"`
	Tags         []string `json:"tags" yaml:"tags"`
	GraceSeconds *float64 `json:"grace_seconds" yaml:"grace_seconds"`
	Paused       bool     `json:"paused" yaml:"paused"`
}

// cronitorSections are the sections of cronitor.yaml and the type of the
// monitors they define.
var cronitorSections = map[string]string{"jobs": "job", "heartbeats": "heartbeat", "checks": "check", "sites": "site", "events": "event"}

// ErrNotCronitor is a file that is not a Cronitor export.
var ErrNotCronitor = errors.New("the file is not a Cronitor export: give the JSON of GET /api/monitors, or cronitor.yaml")

// ParseCronitor maps a Cronitor export: the JSON of GET /api/monitors
// (an object with a monitors list, or a bare list), or the YAML of
// cronitor.yaml (jobs:, heartbeats:… sections, keyed by monitor key).
// Jobs and heartbeats with a cron or "every N minutes" schedule become
// push checks; other monitors (HTTP checks, sites, events) are skipped.
func ParseCronitor(data []byte) ([]Candidate, error) {
	if len(data) > MaxCronitorFile {
		return nil, errors.New("the file is larger than 1 MB")
	}
	var monitors []crMonitor
	var err error
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		monitors, err = cronitorJSON(trimmed)
	} else {
		monitors, err = cronitorYAML(trimmed)
	}
	if err != nil {
		return nil, err
	}
	if len(monitors) > MaxChecks {
		return nil, errTooManyMonitors
	}
	out := make([]Candidate, 0, len(monitors))
	for i := range monitors {
		monitors[i].bound()
		out = append(out, mapCronitor(&monitors[i]))
	}
	return out, nil
}

func cronitorJSON(data []byte) ([]crMonitor, error) {
	var list []crMonitor
	if data[0] == '[' {
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, ErrNotCronitor
		}
		return list, nil
	}
	var body struct {
		Monitors *[]crMonitor `json:"monitors"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Monitors == nil {
		return nil, ErrNotCronitor
	}
	return *body.Monitors, nil
}

// errTooManyMonitors: past MaxChecks.
var errTooManyMonitors = fmt.Errorf("more than %d monitors: split the file", MaxChecks)

// cronitorYAML reads cronitor.yaml as a tree of nodes first, which keeps
// aliases unexpanded: a file with anchors or aliases is refused outright
// (a few lines of them can stand for billions of entries), and entries
// are counted before any is decoded.
func cronitorYAML(data []byte) ([]crMonitor, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, ErrNotCronitor
	}
	if err := noAliases(&root); err != nil {
		return nil, err
	}
	doc := &root
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, ErrNotCronitor
	}
	sections := map[string]*yaml.Node{}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		sections[doc.Content[i].Value] = doc.Content[i+1]
	}
	var out []crMonitor
	found, total := false, 0
	// In a fixed order, for a stable preview.
	for _, section := range []string{"jobs", "heartbeats", "checks", "sites", "events"} {
		node, ok := sections[section]
		if !ok {
			continue
		}
		found = true
		typ := cronitorSections[section]
		switch node.Kind {
		case yaml.MappingNode:
			if total += len(node.Content) / 2; total > MaxChecks {
				return nil, errTooManyMonitors
			}
			for i := 0; i+1 < len(node.Content); i += 2 {
				var m crMonitor
				if err := node.Content[i+1].Decode(&m); err != nil {
					return nil, fmt.Errorf("%s: %s: not a monitor", section, clip(node.Content[i].Value))
				}
				m.Key, m.Type = node.Content[i].Value, typ
				out = append(out, m)
			}
		case yaml.SequenceNode:
			if total += len(node.Content); total > MaxChecks {
				return nil, errTooManyMonitors
			}
			for _, item := range node.Content {
				var m crMonitor
				if err := item.Decode(&m); err != nil {
					return nil, fmt.Errorf("%s: not a list of monitors", section)
				}
				m.Type = typ
				out = append(out, m)
			}
		case yaml.ScalarNode:
			// An empty section.
		default:
			return nil, fmt.Errorf("%s: not a list of monitors", section)
		}
	}
	if !found {
		return nil, ErrNotCronitor
	}
	return out, nil
}

// errAliases refuses YAML anchors and aliases.
var errAliases = errors.New("the file uses YAML anchors or aliases (& and *): write each monitor out in full")

// noAliases walks the tree, without recursion, for an anchor or an alias.
func noAliases(root *yaml.Node) error {
	stack := []*yaml.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.Kind == yaml.AliasNode || n.Anchor != "" {
			return errAliases
		}
		stack = append(stack, n.Content...)
	}
	return nil
}

// Bounds of one monitor's lists, once decoded.
const (
	maxMonitorTags      = 50
	maxMonitorSchedules = 10
)

// bound cuts the strings and lists of a decoded monitor.
func (m *crMonitor) bound() {
	for _, s := range []*string{&m.Key, &m.Name, &m.Type, &m.Schedule, &m.Timezone} {
		*s = clip(*s)
	}
	if len(m.Tags) > maxMonitorTags {
		m.Tags = m.Tags[:maxMonitorTags]
	}
	for i := range m.Tags {
		if len(m.Tags[i]) > 64 {
			m.Tags[i] = m.Tags[i][:64]
		}
	}
	if len(m.Schedules) > maxMonitorSchedules {
		m.Schedules = m.Schedules[:maxMonitorSchedules]
	}
	for i := range m.Schedules {
		m.Schedules[i] = clip(m.Schedules[i])
	}
}

func mapCronitor(m *crMonitor) Candidate {
	c := Candidate{SourceID: clip(m.Key), SourceName: clip(m.Name)}
	c.Name = c.SourceName
	if c.Name == "" {
		c.Name = c.SourceID
	}
	switch typ := strings.ToLower(strings.TrimSpace(m.Type)); typ {
	case "", "job", "heartbeat":
	default:
		c.skip(note(CodeUnsupportedType, clip(typ), "a Cronitor %s monitor: only jobs and heartbeats become push checks", clip(typ)))
		return c
	}
	schedule := strings.TrimSpace(m.Schedule)
	if schedule == "" && len(m.Schedules) == 1 {
		schedule = strings.TrimSpace(m.Schedules[0])
	}
	switch {
	case len(m.Schedules) > 1 && strings.TrimSpace(m.Schedule) == "":
		c.skip(note(CodeUnsupportedSchedule, clip(strings.Join(m.Schedules, "; ")), "several schedules: a push check has one"))
	case schedule == "":
		c.skip(note(CodeNoSchedule, "", "no schedule"))
	default:
		if seconds, ok := interval(schedule); ok {
			c.setPeriod(seconds)
		} else {
			c.setSchedule(clip(schedule), clip(m.Timezone))
		}
	}
	if m.GraceSeconds != nil {
		c.setGrace(*m.GraceSeconds)
	}
	c.setTags(m.Tags)
	if m.Paused {
		c.Notes = append(c.Notes, note(CodePaused, "", "paused at the source: Croncrow watches it from its first ping"))
	}
	return c
}
