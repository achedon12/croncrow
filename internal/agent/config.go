// Package agent implements croncrow-agent: discovery loop, journal
// following, full-tracking wrapper and crontab edits.
package agent

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/schtasks"
)

// DefaultInterval is the time between two heartbeats. The default paths
// are in paths_unix.go and paths_windows.go.
const DefaultInterval = 60 * time.Second

// Config is the agent configuration file (a flat YAML mapping).
type Config struct {
	ServerURL         string
	APIKey            string
	Interval          time.Duration
	AllowCrontabEdits bool
	// AllowRunNow lets admins start a job from the interface (off unless
	// set in the file).
	AllowRunNow bool
	Insecure    bool
	StateDir    string
	Hostname    string
	Kubernetes  KubernetesConfig
	Docker      DockerConfig
	// SelfUpdate lets admins update the agent from the interface (off
	// unless set in the file): it downloads the release the server asks
	// for, checks it and replaces its own binary.
	SelfUpdate bool
	// TaskScheduler selects the Windows tasks reported.
	TaskScheduler TaskSchedulerConfig
	Nomad         NomadConfig
}

// NomadConfig is the nomad: section: the periodic jobs of a Nomad
// cluster, read through its HTTP API, reported as jobs of this host.
type NomadConfig struct {
	Enabled bool
	// Address of the HTTP API (https://nomad.service.consul:4646).
	Address string
	// TokenFile holds the ACL token; read before each request, never
	// logged. Empty: no token (a cluster without ACLs).
	TokenFile string
	// Namespace to read; "*": every one the token can see.
	Namespace string
	// Region to read; empty: the region of the Nomad agent at Address.
	Region string
	// CAFile, CertFile, KeyFile and ServerName: see nomad.TLS.
	CAFile     string
	CertFile   string
	KeyFile    string
	ServerName string
	// Insecure allows a plain http:// address that is not on this
	// machine.
	Insecure bool
}

// TaskSchedulerConfig is the task_scheduler: section, read on Windows:
// which tasks are reported, by path (see schtasks.Match). A task is left
// out when it matches an exclude pattern and no include one; Microsoft's
// own tasks, under \Microsoft\, are excluded by default.
type TaskSchedulerConfig struct {
	Include []string
	Exclude []string
}

// KubernetesConfig is the kubernetes: section: cluster mode, where the
// agent reports the CronJobs of the cluster it runs in instead of the
// jobs of a host.
type KubernetesConfig struct {
	Enabled bool
	// Namespaces to read; empty: all of them.
	Namespaces []string
	// Timezone of the schedules of CronJobs without spec.timeZone: the
	// zone of the cluster's kube-controller-manager.
	Timezone string
}

// DockerConfig is the docker: section: jobs defined by Ofelia labels on
// containers, read through the Docker Engine API.
type DockerConfig struct {
	Enabled bool
	Socket  string
}

// Defaults of the optional sections.
const (
	DefaultDockerSocket   = "/var/run/docker.sock"
	DefaultKubernetesZone = "UTC"
	DefaultNomadNamespace = "*"
)

// DefaultConfig returns the defaults applied before reading a file.
func DefaultConfig() *Config {
	return &Config{Interval: DefaultInterval, AllowCrontabEdits: true, StateDir: DefaultStateDir,
		Kubernetes:    KubernetesConfig{Timezone: DefaultKubernetesZone},
		Docker:        DockerConfig{Socket: DefaultDockerSocket},
		Nomad:         NomadConfig{Namespace: DefaultNomadNamespace},
		TaskScheduler: TaskSchedulerConfig{Exclude: append([]string(nil), schtasks.DefaultExclude...)}}
}

// LoadConfig reads and validates a config file. On Windows it first
// refuses a file, or a folder holding it, that a non-admin owns or may
// change.
func LoadConfig(path string) (*Config, error) {
	if err := checkConfigFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := ParseConfig(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// ParseConfig parses the YAML subset used by agent.yml: one "key: value"
// per line, comments, optional quotes, and one level of sections (a
// "section:" line followed by indented keys, read as "section.key").
func ParseConfig(content string) (*Config, error) {
	cfg := DefaultConfig()
	sc := bufio.NewScanner(strings.NewReader(content))
	n := 0
	section := ""
	for sc.Scan() {
		n++
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || line == "---" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"key: value\"", n)
		}
		k = strings.TrimSpace(k)
		indented := raw[0] == ' ' || raw[0] == '\t'
		switch {
		case indented && section != "":
			k = section + "." + k
		case indented:
			return nil, fmt.Errorf("line %d: indented key outside a section", n)
		case strings.TrimSpace(v) == "" || strings.HasPrefix(strings.TrimSpace(v), "#"):
			section = k
			continue
		default:
			section = ""
		}
		v = yamlScalar(v)
		var err error
		switch k {
		case "server_url":
			cfg.ServerURL = strings.TrimRight(v, "/")
		case "api_key":
			cfg.APIKey = v
		case "interval":
			cfg.Interval, err = parseInterval(v)
		case "allow_crontab_edits":
			cfg.AllowCrontabEdits, err = strconv.ParseBool(v)
		case "allow_run_now":
			cfg.AllowRunNow, err = strconv.ParseBool(v)
		case "insecure":
			cfg.Insecure, err = strconv.ParseBool(v)
		case "state_dir":
			cfg.StateDir = v
		case "hostname":
			cfg.Hostname = v
		case "kubernetes.enabled":
			cfg.Kubernetes.Enabled, err = strconv.ParseBool(v)
		case "kubernetes.namespaces":
			cfg.Kubernetes.Namespaces = parseList(v)
		case "kubernetes.timezone":
			cfg.Kubernetes.Timezone = v
		case "docker.enabled":
			cfg.Docker.Enabled, err = strconv.ParseBool(v)
		case "docker.socket":
			cfg.Docker.Socket = v
		case "nomad.enabled":
			cfg.Nomad.Enabled, err = strconv.ParseBool(v)
		case "nomad.address":
			cfg.Nomad.Address = strings.TrimRight(v, "/")
		case "nomad.token_file":
			cfg.Nomad.TokenFile = v
		case "nomad.namespace":
			cfg.Nomad.Namespace = v
		case "nomad.region":
			cfg.Nomad.Region = v
		case "nomad.ca_file":
			cfg.Nomad.CAFile = v
		case "nomad.cert_file":
			cfg.Nomad.CertFile = v
		case "nomad.key_file":
			cfg.Nomad.KeyFile = v
		case "nomad.server_name":
			cfg.Nomad.ServerName = v
		case "nomad.insecure":
			cfg.Nomad.Insecure, err = strconv.ParseBool(v)
		case "self_update":
			cfg.SelfUpdate, err = strconv.ParseBool(v)
		case "task_scheduler.include":
			cfg.TaskScheduler.Include = parseList(v)
		case "task_scheduler.exclude":
			cfg.TaskScheduler.Exclude = parseList(v)
		default:
			// Unknown keys are ignored so newer configs keep working.
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", n, k, err)
		}
	}
	return cfg, cfg.Validate()
}

func yamlScalar(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		if end := strings.LastIndexByte(v, v[0]); end > 0 {
			return v[1:end]
		}
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

// parseList reads "a, b" or a flow sequence "[a, b]".
func parseList(v string) []string {
	v = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(v), "["), "]")
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = yamlScalar(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// validNamespace matches a Kubernetes namespace name (an RFC 1123 label).
var validNamespace = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// validNomadName matches a Nomad namespace or region name.
var validNomadName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

func parseInterval(v string) (time.Duration, error) {
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second, nil
	}
	return time.ParseDuration(v)
}

// Validate checks the configuration. Plain http:// is refused unless
// insecure is set: API keys and job output must not travel in clear text.
func (c *Config) Validate() error {
	if c.ServerURL == "" {
		return errors.New("server_url is required")
	}
	u, err := url.Parse(c.ServerURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("server_url %q is not a valid URL", c.ServerURL)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !c.Insecure {
			return errors.New("server_url uses http://: use https:// or set insecure: true")
		}
	default:
		return fmt.Errorf("server_url scheme %q is not supported", u.Scheme)
	}
	if c.Interval < 10*time.Second {
		return errors.New("interval must be at least 10s")
	}
	if c.StateDir == "" || !filepath.IsAbs(c.StateDir) {
		return errors.New("state_dir must be an absolute path")
	}
	for _, ns := range c.Kubernetes.Namespaces {
		if !validNamespace.MatchString(ns) {
			return fmt.Errorf("kubernetes.namespaces: %q is not a namespace name", ns)
		}
	}
	if _, err := time.LoadLocation(c.Kubernetes.Timezone); err != nil || c.Kubernetes.Timezone == "" || c.Kubernetes.Timezone == "Local" {
		return fmt.Errorf("kubernetes.timezone: %q is not a time zone", c.Kubernetes.Timezone)
	}
	if c.Docker.Enabled && !filepath.IsAbs(c.Docker.Socket) {
		return errors.New("docker.socket must be an absolute path")
	}
	if runtime.GOOS == "windows" && (c.Docker.Enabled || c.Kubernetes.Enabled) {
		return errors.New("docker and kubernetes are not supported on Windows")
	}
	if c.Nomad.Enabled {
		if err := c.Nomad.validate(); err != nil {
			return err
		}
	}
	for _, list := range [][]string{c.TaskScheduler.Include, c.TaskScheduler.Exclude} {
		if len(list) > 100 {
			return errors.New("task_scheduler: at most 100 patterns per list")
		}
		for _, p := range list {
			if len(p) > 512 || strings.ContainsAny(p, "'\x00\n") {
				return fmt.Errorf("task_scheduler: invalid pattern %q", p)
			}
		}
	}
	return nil
}

func (n NomadConfig) validate() error {
	u, err := url.Parse(n.Address)
	if n.Address == "" || err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("nomad.address %q is not the URL of Nomad's HTTP API (https://host:4646)", n.Address)
	}
	switch u.Scheme {
	case "https":
	case "http":
		// The token travels in clear: only to this machine, unless asked.
		if !n.Insecure && !isLoopback(u.Hostname()) {
			return errors.New("nomad.address uses http:// to another machine: use https:// or set nomad.insecure: true")
		}
	default:
		return fmt.Errorf("nomad.address scheme %q is not supported", u.Scheme)
	}
	for k, p := range map[string]string{"token_file": n.TokenFile, "ca_file": n.CAFile, "cert_file": n.CertFile, "key_file": n.KeyFile} {
		if p != "" && !filepath.IsAbs(p) {
			return fmt.Errorf("nomad.%s must be an absolute path", k)
		}
	}
	if (n.CertFile == "") != (n.KeyFile == "") {
		return errors.New("nomad.cert_file and nomad.key_file go together")
	}
	if n.Namespace != "*" && !validNomadName.MatchString(n.Namespace) {
		return fmt.Errorf("nomad.namespace: %q is not a namespace name (or * for all)", n.Namespace)
	}
	if n.Region != "" && !validNomadName.MatchString(n.Region) {
		return fmt.Errorf("nomad.region: %q is not a region name", n.Region)
	}
	if len(n.ServerName) > 253 || strings.ContainsAny(n.ServerName, " /\x00") {
		return fmt.Errorf("nomad.server_name: %q is not a host name", n.ServerName)
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Marshal renders the config as YAML.
func (c *Config) Marshal() string {
	var b strings.Builder
	b.WriteString("# croncrow-agent configuration\n")
	fmt.Fprintf(&b, "server_url: %q\n", c.ServerURL)
	fmt.Fprintf(&b, "api_key: %q\n", c.APIKey)
	fmt.Fprintf(&b, "interval: %s\n", c.Interval)
	b.WriteString("# Lets the server switch full tracking on and off for a cron job.\n")
	b.WriteString("# Only the targeted line is changed and a backup is kept.\n")
	fmt.Fprintf(&b, "allow_crontab_edits: %t\n", c.AllowCrontabEdits)
	b.WriteString("# Lets admins start a job now from Croncrow; it runs as the job's user.\n")
	fmt.Fprintf(&b, "allow_run_now: %t\n", c.AllowRunNow)
	b.WriteString("# Lets admins update the agent from Croncrow: it downloads the release,\n")
	b.WriteString("# checks its checksum and signed provenance, then replaces itself.\n")
	fmt.Fprintf(&b, "self_update: %t\n", c.SelfUpdate)
	b.WriteString("# Allow a plain http:// server_url (not recommended).\n")
	fmt.Fprintf(&b, "insecure: %t\n", c.Insecure)
	fmt.Fprintf(&b, "state_dir: %q\n", c.StateDir)
	if c.Hostname != "" {
		fmt.Fprintf(&b, "hostname: %q\n", c.Hostname)
	}
	if k := c.Kubernetes; k.Enabled {
		b.WriteString("# Cluster mode: the CronJobs of the cluster, not the jobs of a host.\n")
		b.WriteString("kubernetes:\n  enabled: true\n")
		if len(k.Namespaces) > 0 {
			fmt.Fprintf(&b, "  namespaces: %q\n", strings.Join(k.Namespaces, ", "))
		}
		fmt.Fprintf(&b, "  timezone: %q\n", k.Timezone)
	}
	if d := c.Docker; d.Enabled {
		b.WriteString("# Jobs of Ofelia labels, read through the Docker socket.\n")
		fmt.Fprintf(&b, "docker:\n  enabled: true\n  socket: %q\n", d.Socket)
	}
	if n := c.Nomad; n.Enabled {
		b.WriteString("# Periodic jobs of a Nomad cluster, read through its HTTP API.\n")
		fmt.Fprintf(&b, "nomad:\n  enabled: true\n  address: %q\n", n.Address)
		for _, kv := range [][2]string{{"token_file", n.TokenFile}, {"namespace", n.Namespace}, {"region", n.Region},
			{"ca_file", n.CAFile}, {"cert_file", n.CertFile}, {"key_file", n.KeyFile}, {"server_name", n.ServerName}} {
			if kv[1] != "" {
				fmt.Fprintf(&b, "  %s: %q\n", kv[0], kv[1])
			}
		}
		if n.Insecure {
			b.WriteString("  insecure: true\n")
		}
	}
	if runtime.GOOS == "windows" {
		ts := c.TaskScheduler
		b.WriteString("# Tasks reported, by path (\\Folder\\ for a folder, * as a wildcard): a task\n")
		b.WriteString("# matching an exclude pattern is left out unless it matches an include one.\n")
		fmt.Fprintf(&b, "task_scheduler:\n  include: %s\n  exclude: %s\n", quotedList(ts.Include), quotedList(ts.Exclude))
	}
	return b.String()
}

// quotedList writes a flow sequence of single-quoted items, in which a
// backslash is an ordinary character.
func quotedList(items []string) string {
	q := make([]string, len(items))
	for i, it := range items {
		q[i] = "'" + it + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// Save writes the config with mode 0600 (it holds the API key).
func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, []byte(c.Marshal()), 0o600)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
