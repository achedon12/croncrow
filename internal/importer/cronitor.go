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
		return nil, fmt.Errorf("more than %d monitors: split the file", MaxChecks)
	}
	out := make([]Candidate, 0, len(monitors))
	for i := range monitors {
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

func cronitorYAML(data []byte) ([]crMonitor, error) {
	var doc map[string]yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || doc == nil {
		return nil, ErrNotCronitor
	}
	var out []crMonitor
	found := false
	// In a fixed order, for a stable preview.
	for _, section := range []string{"jobs", "heartbeats", "checks", "sites", "events"} {
		node, ok := doc[section]
		if !ok {
			continue
		}
		found = true
		typ := cronitorSections[section]
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				var m crMonitor
				if err := node.Content[i+1].Decode(&m); err != nil {
					return nil, fmt.Errorf("%s: %s: not a monitor", section, clip(node.Content[i].Value))
				}
				m.Key, m.Type = node.Content[i].Value, typ
				out = append(out, m)
			}
		case yaml.SequenceNode:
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
		if len(out) > MaxChecks {
			break
		}
	}
	if !found {
		return nil, ErrNotCronitor
	}
	return out, nil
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
