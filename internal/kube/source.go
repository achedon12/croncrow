package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Bounds of one cycle.
const (
	// finishedPerCycle is how many finished Jobs get their pods and logs
	// read per cycle; the others wait for the next one.
	finishedPerCycle = 50
	// logTailLines and the output cap bound each log request.
	logTailLines = 2000
	// maxContainers is how many containers of a pod have their logs read.
	maxContainers = 4
	// maxState bounds the Jobs remembered between cycles.
	maxState = 20000
)

// StateFile is the file, in the agent's state directory, that remembers
// which Jobs were already reported.
const StateFile = "kubernetes-runs.json"

type objectMeta struct {
	Name            string    `json:"name"`
	Namespace       string    `json:"namespace"`
	UID             string    `json:"uid"`
	CreationTime    time.Time `json:"creationTimestamp"`
	OwnerReferences []struct {
		Kind       string `json:"kind"`
		UID        string `json:"uid"`
		Controller *bool  `json:"controller"`
	} `json:"ownerReferences"`
}

type container struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Command []string `json:"command"`
	Args    []string `json:"args"`
}

type cronJob struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Schedule    string  `json:"schedule"`
		TimeZone    *string `json:"timeZone"`
		Suspend     *bool   `json:"suspend"`
		JobTemplate struct {
			Spec struct {
				Template struct {
					Spec struct {
						Containers []container `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		} `json:"jobTemplate"`
	} `json:"spec"`
}

type job struct {
	Metadata objectMeta `json:"metadata"`
	Status   struct {
		StartTime      *time.Time `json:"startTime"`
		CompletionTime *time.Time `json:"completionTime"`
		Conditions     []struct {
			Type               string     `json:"type"`
			Status             string     `json:"status"`
			Reason             string     `json:"reason"`
			Message            string     `json:"message"`
			LastTransitionTime *time.Time `json:"lastTransitionTime"`
		} `json:"conditions"`
	} `json:"status"`
}

type pod struct {
	Metadata objectMeta `json:"metadata"`
	Spec     struct {
		Containers []container `json:"containers"`
	} `json:"spec"`
	Status struct {
		StartTime         *time.Time `json:"startTime"`
		ContainerStatuses []struct {
			Name  string `json:"name"`
			State struct {
				Terminated *struct {
					ExitCode int    `json:"exitCode"`
					Reason   string `json:"reason"`
				} `json:"terminated"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

// runState is what was reported of a Job.
type runState struct {
	Key     string `json:"key"`
	Started bool   `json:"started"`
	Done    bool   `json:"done"`
}

// Source lists the CronJobs of a cluster (all namespaces, or the ones in
// Namespaces) as jobs, and the Jobs they start as runs.
type Source struct {
	Client     *Client
	Namespaces []string
	StateDir   string
	// MaxOutput caps the output of a run (protocol.MaxOutputBytes if 0).
	MaxOutput int
	Now       func() time.Time

	cronJobs map[string]string // CronJob uid -> job key
	state    map[string]runState
}

// Name implements the agent's job source.
func (s *Source) Name() string { return "kubernetes" }

// JobKey is the key of a CronJob: stable as long as it keeps its
// namespace and name.
func JobKey(namespace, name string) string {
	return discovery.JobKey(protocol.JobK8sCronJob, namespace, name)
}

func (s *Source) paths(resource string) []string {
	if len(s.Namespaces) == 0 {
		return []string{"/apis/batch/v1/" + resource}
	}
	out := make([]string, 0, len(s.Namespaces))
	for _, ns := range s.Namespaces {
		out = append(out, "/apis/batch/v1/namespaces/"+url.PathEscape(ns)+"/"+resource)
	}
	return out
}

// Jobs lists the CronJobs.
func (s *Source) Jobs(ctx context.Context) ([]protocol.Job, error) {
	var cjs []cronJob
	for _, p := range s.paths("cronjobs") {
		if err := list(ctx, s.Client, p, nil, func(items []cronJob) { cjs = append(cjs, items...) }); err != nil {
			return nil, err
		}
	}
	jobs := make([]protocol.Job, 0, len(cjs))
	uids := make(map[string]string, len(cjs))
	for _, cj := range cjs {
		j := toJob(cj)
		uids[cj.Metadata.UID] = j.Key
		jobs = append(jobs, j)
	}
	s.cronJobs = uids
	return jobs, nil
}

func toJob(cj cronJob) protocol.Job {
	m := cj.Metadata
	j := protocol.Job{
		Key:         JobKey(m.Namespace, m.Name),
		Type:        protocol.JobK8sCronJob,
		Source:      m.Namespace + "/" + m.Name,
		Description: m.Name,
		Schedule:    strings.TrimSpace(cj.Spec.Schedule),
		Suspended:   cj.Spec.Suspend != nil && *cj.Spec.Suspend,
	}
	if cj.Spec.TimeZone != nil {
		j.Timezone = *cj.Spec.TimeZone
	} else if f := strings.Fields(j.Schedule); len(f) > 0 {
		// Older clusters accepted the zone in the schedule itself.
		for _, p := range []string{"CRON_TZ=", "TZ="} {
			if tz, ok := strings.CutPrefix(f[0], p); ok {
				j.Timezone = tz
			}
		}
	}
	if cs := cj.Spec.JobTemplate.Spec.Template.Spec.Containers; len(cs) > 0 {
		c := cs[0]
		j.Image = c.Image
		j.Command = strings.Join(append(append([]string{}, c.Command...), c.Args...), " ")
		if j.Command == "" {
			j.Command = c.Image
		}
	}
	return j
}

// owner returns the key of the CronJob that controls a Job, "" if none
// of the listed CronJobs does.
func (s *Source) owner(j job) string {
	for _, o := range j.Metadata.OwnerReferences {
		if o.Kind == "CronJob" && (o.Controller == nil || *o.Controller) {
			return s.cronJobs[o.UID]
		}
	}
	return ""
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) loadState() {
	if s.state != nil {
		return
	}
	s.state = map[string]runState{}
	if s.StateDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.StateDir, StateFile))
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, &s.state)
	if s.state == nil {
		s.state = map[string]runState{}
	}
}

// Runs turns the Jobs of the listed CronJobs into run events: a start
// when a Job is first seen running, and its end, exit code and logs once
// it has finished. commit saves what was reported, once the events are
// sent or spooled. Jobs must have been called first.
func (s *Source) Runs(ctx context.Context) ([]protocol.RunEvent, func() error, error) {
	if s.cronJobs == nil {
		return nil, nil, errors.New("kube: no CronJob list yet")
	}
	s.loadState()
	var all []job
	for _, p := range s.paths("jobs") {
		if err := list(ctx, s.Client, p, nil, func(items []job) { all = append(all, items...) }); err != nil {
			return nil, nil, err
		}
	}
	// Oldest first: runs reach the server in order.
	sort.SliceStable(all, func(a, b int) bool { return startOf(all[a]).Before(startOf(all[b])) })
	next := make(map[string]runState, len(s.state))
	var events []protocol.RunEvent
	finished := 0
	seen := map[string]bool{}
	for _, j := range all {
		key := s.owner(j)
		uid := j.Metadata.UID
		if key == "" || uid == "" {
			continue
		}
		seen[uid] = true
		st := s.state[uid]
		done, failed, ended, why := outcome(j)
		switch {
		case st.Done:
		case !done:
			if !st.Started {
				events = append(events, protocol.RunEvent{RunID: runID(uid), JobKey: key, Source: protocol.SourceKubernetes, StartedAt: startOf(j)})
				st = runState{Key: key, Started: true}
			}
		case finished < finishedPerCycle:
			finished++
			events = append(events, s.finish(ctx, j, key, failed, ended, why))
			st = runState{Key: key, Started: true, Done: true}
		default:
			// Read next cycle.
		}
		if st != (runState{}) && len(next) < maxState {
			next[uid] = st
		}
	}
	// A Job deleted while it ran: it is over, how is not known.
	now := s.now().UTC()
	for uid, st := range s.state {
		if !seen[uid] && st.Started && !st.Done && st.Key != "" {
			events = append(events, protocol.RunEvent{RunID: runID(uid), JobKey: st.Key, Source: protocol.SourceKubernetes, EndedAt: &now})
		}
	}
	commit := func() error {
		s.state = next
		return s.saveState()
	}
	return events, commit, nil
}

func runID(uid string) string { return "k8s-" + uid }

func startOf(j job) time.Time {
	if j.Status.StartTime != nil {
		return j.Status.StartTime.UTC()
	}
	return j.Metadata.CreationTime.UTC()
}

// outcome reads a Job's conditions: whether it has finished, failed, when
// and why.
func outcome(j job) (done, failed bool, ended time.Time, why string) {
	for _, c := range j.Status.Conditions {
		if c.Status != "True" {
			continue
		}
		switch c.Type {
		case "Complete", "SuccessCriteriaMet":
			done = true
		case "Failed", "FailureTarget":
			done, failed = true, true
			why = strings.TrimSpace(c.Reason + ": " + c.Message)
			why = strings.TrimSuffix(strings.TrimPrefix(why, ": "), ":")
		default:
			continue
		}
		if c.LastTransitionTime != nil {
			ended = c.LastTransitionTime.UTC()
		}
	}
	if j.Status.CompletionTime != nil && !failed {
		done, ended = true, j.Status.CompletionTime.UTC()
	}
	if done && ended.IsZero() {
		ended = startOf(j)
	}
	return done, failed, ended, why
}

// finish builds the end event of a finished Job, with the exit code and
// logs of its last pod when they can still be read.
func (s *Source) finish(ctx context.Context, j job, key string, failed bool, ended time.Time, why string) protocol.RunEvent {
	ev := protocol.RunEvent{RunID: runID(j.Metadata.UID), JobKey: key, Source: protocol.SourceKubernetes, StartedAt: startOf(j)}
	if ended.Before(ev.StartedAt) {
		ended = ev.StartedAt
	}
	ev.EndedAt = &ended
	limit := s.MaxOutput
	if limit <= 0 {
		limit = protocol.MaxOutputBytes
	}
	var out strings.Builder
	exit := -1
	if p, err := s.lastPod(ctx, j); err == nil && p != nil {
		exit = exitCode(p)
		s.logs(ctx, p, limit, &out)
	} else if err != nil {
		fmt.Fprintf(&out, "[croncrow: the pod could not be read: %v]\n", err)
	}
	if failed && why != "" {
		fmt.Fprintf(&out, "[croncrow: Job failed: %s]\n", why)
	}
	switch {
	case exit >= 0 && (exit != 0 || !failed):
	case failed:
		exit = 1 // the Job failed and no container exit code says how
	default:
		exit = 0
	}
	ev.ExitCode = &exit
	ev.Output = out.String()
	if len(ev.Output) >= limit {
		ev.Output, ev.OutputTruncated = ev.Output[:limit], true
	}
	return ev
}

// lastPod returns the Job's most recently started pod (a Job retries in
// new pods), nil when none is left.
func (s *Source) lastPod(ctx context.Context, j job) (*pod, error) {
	q := url.Values{"labelSelector": {"job-name=" + j.Metadata.Name}}
	var pods []pod
	path := "/api/v1/namespaces/" + url.PathEscape(j.Metadata.Namespace) + "/pods"
	if err := list(ctx, s.Client, path, q, func(items []pod) { pods = append(pods, items...) }); err != nil {
		return nil, err
	}
	var last *pod
	for i := range pods {
		p := &pods[i]
		if !ownedBy(p.Metadata, j.Metadata.UID) {
			continue
		}
		if last == nil || podStart(p).After(podStart(last)) {
			last = p
		}
	}
	return last, nil
}

func ownedBy(m objectMeta, uid string) bool {
	for _, o := range m.OwnerReferences {
		if o.UID == uid {
			return true
		}
	}
	return false
}

func podStart(p *pod) time.Time {
	if p.Status.StartTime != nil {
		return *p.Status.StartTime
	}
	return p.Metadata.CreationTime
}

// exitCode is the first non-zero exit code of the pod's containers, else
// 0 when they all ended, -1 when none did.
func exitCode(p *pod) int {
	code := -1
	for _, c := range p.Status.ContainerStatuses {
		t := c.State.Terminated
		if t == nil {
			continue
		}
		if t.ExitCode != 0 {
			return t.ExitCode
		}
		code = 0
	}
	return code
}

// logs appends the logs of the pod's containers (the last logTailLines
// lines of each, limit bytes in all).
func (s *Source) logs(ctx context.Context, p *pod, limit int, out *strings.Builder) {
	cs := p.Spec.Containers
	if len(cs) > maxContainers {
		cs = cs[:maxContainers]
	}
	for _, c := range cs {
		room := limit - out.Len()
		if room <= 0 {
			return
		}
		q := url.Values{
			"container":  {c.Name},
			"tailLines":  {fmt.Sprint(logTailLines)},
			"limitBytes": {fmt.Sprint(room)},
		}
		path := "/api/v1/namespaces/" + url.PathEscape(p.Metadata.Namespace) + "/pods/" + url.PathEscape(p.Metadata.Name) + "/log"
		data, err := s.Client.fetch(ctx, path, q, int64(room))
		if len(data) > room {
			data = data[:room]
		}
		if err != nil {
			fmt.Fprintf(out, "[croncrow: no logs for container %s: %v]\n", c.Name, err)
			continue
		}
		if len(p.Spec.Containers) > 1 {
			fmt.Fprintf(out, "[container %s]\n", c.Name)
		}
		out.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
}

func (s *Source) saveState() error {
	if s.StateDir == "" {
		return nil
	}
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	path := filepath.Join(s.StateDir, StateFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
