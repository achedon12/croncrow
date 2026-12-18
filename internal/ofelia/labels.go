package ofelia

import (
	"sort"
	"strings"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Ofelia's label names.
const (
	labelPrefix  = "ofelia."
	labelEnabled = "ofelia.enabled"
	labelService = "ofelia.service"
)

// Job kinds Ofelia reads from labels.
const (
	KindExec       = "job-exec"        // runs a command in a running container
	KindRun        = "job-run"         // starts a new container (or an existing one)
	KindLocal      = "job-local"       // runs a command in Ofelia's own container
	KindServiceRun = "job-service-run" // runs a Swarm service
)

// Name returns a container's name, without Docker's leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		if len(c.ID) > 12 {
			return c.ID[:12]
		}
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// IsOfelia reports whether the container is Ofelia itself: labelled as
// its service container, or running an Ofelia image.
func (c Container) IsOfelia() bool {
	if c.Labels[labelService] == "true" {
		return true
	}
	img := strings.ToLower(c.Image)
	if i := strings.LastIndexByte(img, '/'); i >= 0 {
		img = img[i+1:]
	}
	return img == "ofelia" || strings.HasPrefix(img, "ofelia:") || strings.HasPrefix(img, "ofelia@")
}

// JobKey is the key of an Ofelia job: its kind, name and the container
// whose labels define it.
func JobKey(container, kind, name string) string {
	return discovery.JobKey(protocol.JobOfelia, container, kind, name)
}

// FromLabels returns the jobs defined by the labels of the containers, the
// way Ofelia reads them: only containers labelled ofelia.enabled=true
// count; job-exec jobs can be defined on any of them (they then run in
// that container), the other kinds only on Ofelia's own container. tz is
// the zone Ofelia runs in (its container's TZ), for schedules without
// their own.
func FromLabels(containers []Container, tz string) []protocol.Job {
	var jobs []protocol.Job
	for _, c := range containers {
		if c.Labels[labelEnabled] != "true" {
			continue
		}
		service := c.IsOfelia()
		name := c.Name()
		type def struct{ kind, name string }
		params := map[def]map[string]string{}
		for k, v := range c.Labels {
			if !strings.HasPrefix(k, labelPrefix) {
				continue
			}
			parts := strings.Split(k, ".")
			if len(parts) < 4 {
				continue // a global setting
			}
			d := def{parts[1], parts[2]}
			switch d.kind {
			case KindExec:
			case KindRun, KindLocal, KindServiceRun:
				if !service {
					continue
				}
			default:
				continue
			}
			if params[d] == nil {
				params[d] = map[string]string{}
			}
			params[d][parts[3]] = v
		}
		for d, p := range params {
			sched := strings.TrimSpace(p["schedule"])
			if sched == "" || d.name == "" {
				continue
			}
			j := protocol.Job{
				Key:         JobKey(name, d.kind, d.name),
				Type:        protocol.JobOfelia,
				Source:      name + ":" + labelPrefix + d.kind + "." + d.name,
				Description: d.name,
				Schedule:    sched,
				Command:     strings.TrimSpace(p["command"]),
				User:        p["user"],
				Timezone:    tz,
			}
			if f := strings.Fields(sched); len(f) > 0 {
				for _, pre := range []string{"CRON_TZ=", "TZ="} {
					if z, ok := strings.CutPrefix(f[0], pre); ok {
						j.Timezone = z
					}
				}
			}
			switch d.kind {
			case KindExec:
				j.Container = p["container"]
				if j.Container == "" && !service {
					j.Container = name
				}
			case KindLocal:
				j.Container = name
			case KindRun:
				j.Container, j.Image = p["container"], p["image"]
			case KindServiceRun:
				j.Image = p["image"]
			}
			if j.Command == "" && j.Image != "" {
				j.Command = j.Image
			}
			jobs = append(jobs, j)
		}
	}
	sort.Slice(jobs, func(a, b int) bool { return jobs[a].Source < jobs[b].Source })
	return jobs
}

// Timezone returns the zone set by a TZ variable in a container's
// environment, "UTC" without one (Ofelia's image has no other zone).
func Timezone(env []string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "TZ="); ok && v != "" {
			return strings.TrimPrefix(v, ":")
		}
	}
	return "UTC"
}
