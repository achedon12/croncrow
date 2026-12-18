// Command croncrow-agent discovers the scheduled jobs of a Linux host and
// reports them, with their runs, to a Croncrow server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/kube"
	"github.com/achedon12/croncrow/internal/ofelia"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

const usage = `Usage:
  croncrow-agent [daemon] [--config PATH]      run the agent (default)
  croncrow-agent register --server URL [--token-file PATH|-] [--config PATH] [--insecure] [--no-crontab-edits]
                       (token from CRONCROW_TOKEN, --token-file, or --token TOKEN, which
                       other local users can see in the process list)
  croncrow-agent run --job KEY [--config PATH] -- COMMAND [ARGS...]
  croncrow-agent run-now --spec PATH [--config PATH]
                       runs a job started from Croncrow (used by the agent itself, as root)
  croncrow-agent kubernetes [--config PATH] [--server URL] [--cluster-name NAME] [--namespaces A,B] [--insecure]
                       cluster mode, in a pod: report the cluster's CronJobs; registers at
                       first start with CRONCROW_TOKEN (or --token-file) and writes the config
  croncrow-agent discover                       print discovered jobs as JSON
  croncrow-agent version
`

func main() {
	args := os.Args[1:]
	cmd := "daemon"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var code int
	switch cmd {
	case "daemon":
		code = daemon(args)
	case "register":
		code = register(args)
	case "run":
		code = run(args)
	case "run-now":
		code = runNow(args)
	case "kubernetes":
		code = kubernetes(args)
	case "discover":
		code = discover()
	case "version", "--version":
		fmt.Println(version.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		code = 2
	}
	os.Exit(code)
}

type execRunner struct{}

func (execRunner) Output(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

func localZone() *time.Location {
	if loc, err := time.LoadLocation(agent.Timezone("/")); err == nil {
		return loc
	}
	return time.Local
}

func newDiscoverer() *discovery.Discoverer {
	d := &discovery.Discoverer{Root: "/", Location: localZone()}
	if _, err := exec.LookPath("systemctl"); err == nil {
		d.Exec = execRunner{}
	}
	return d
}

func newLogger(debug bool) *slog.Logger {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// runNow runs a job the server asked to start, from a spec the agent
// wrote: as the job's user, its output captured and reported, marked as
// started by hand.
func runNow(args []string) int {
	fs := flag.NewFlagSet("run-now", flag.ExitOnError)
	cfgPath := fs.String("config", agent.DefaultConfigPath, "config file")
	specPath := fs.String("spec", "", "run spec written by the agent")
	_ = fs.Parse(args)
	log := newLogger(false)
	if os.Geteuid() != 0 {
		log.Error("run-now must run as root")
		return 2
	}
	spec, err := agent.ReadRunSpec(*specPath)
	if err != nil {
		log.Error("run-now", "err", err)
		return 2
	}
	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		return 1
	}
	if !cfg.AllowRunNow {
		log.Error("run now is disabled in the agent configuration")
		return 2
	}
	outbox, _ := agent.NewSpools(cfg.StateDir)
	w := &agent.Wrapper{JobKey: spec.JobKey, Manual: true, Client: agent.NewClient(cfg.ServerURL, cfg.APIKey), Fallback: outbox,
		Stdout: io.Discard, Stderr: io.Discard,
		Prepare: func(c *exec.Cmd) error { return agent.PrepareAs(c, spec.User, spec.Env) }}
	log.Info("running a job started from Croncrow", "job", spec.JobKey, "user", spec.User)
	return w.Run(spec.Args)
}

func daemon(args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", agent.DefaultConfigPath, "config file")
	debug := fs.Bool("debug", false, "verbose logging")
	_ = fs.Parse(args)

	log := newLogger(*debug)
	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		return 1
	}
	return runDaemon(cfg, *cfgPath, log)
}

func runDaemon(cfg *agent.Config, cfgPath string, log *slog.Logger) int {
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}
	if err := agent.PrepareStateDir(cfg.StateDir); err != nil {
		log.Error("cannot prepare state directory", "err", err)
		return 1
	}
	outbox, inbox := agent.NewSpools(cfg.StateDir)
	outbox.OnDrop = func(n int) {
		log.Warn("offline spool full: dropped the oldest batches (the server has been unreachable for long)", "batches", n)
	}
	a := &agent.Agent{
		Config: cfg,
		Client: agent.NewClient(cfg.ServerURL, cfg.APIKey),
		Outbox: outbox,
		Inbox:  inbox,
		Log:    log,
	}
	if cfg.Kubernetes.Enabled {
		// Cluster mode: the host is the cluster, nothing of the pod's own
		// machine is read, and nothing can be edited.
		kc, err := kube.InCluster()
		if err != nil {
			log.Error("cluster mode", "err", err)
			return 1
		}
		cfg.AllowCrontabEdits, cfg.AllowRunNow = false, false
		a.Host = agent.ClusterHostInfo(cfg, kc.Version)
		a.Sources = append(a.Sources, &kube.Source{Client: kc, Namespaces: cfg.Kubernetes.Namespaces, StateDir: cfg.StateDir})
	} else {
		bin, err := os.Executable()
		if err == nil {
			bin, _ = filepath.EvalSymlinks(bin)
		}
		a.Discoverer = newDiscoverer()
		a.Editor = &agent.Editor{Root: "/", StateDir: cfg.StateDir, Binary: bin, Crontab: agent.SystemCrontab{}}
		if cfg.AllowRunNow && os.Geteuid() == 0 {
			start := agent.DetachedStart
			if agent.HasSystemd() {
				start = agent.SystemdRun
			}
			a.RunNow = &agent.RunNow{StateDir: cfg.StateDir, Binary: bin, ConfigPath: cfgPath, Editor: a.Editor, Start: start}
		}
		a.Logs = agent.DetectLogSource(cfg.StateDir, a.Units)
	}
	if cfg.Docker.Enabled {
		a.Sources = append(a.Sources, &ofelia.Source{Docker: ofelia.NewDocker(cfg.Docker.Socket), StateDir: cfg.StateDir})
	}
	logs := agent.ClusterLogSource
	if a.Logs != nil {
		logs = a.Logs.Name()
	}
	log.Info("croncrow-agent started", "version", version.Version, "server", cfg.ServerURL, "logs", logs,
		"crontab_edits", cfg.AllowCrontabEdits, "run_now", a.RunNow != nil, "kubernetes", cfg.Kubernetes.Enabled, "docker", cfg.Docker.Enabled)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		log.Error("agent stopped", "err", err)
		return 1
	}
	return 0
}

// Cluster mode defaults: everything on one writable volume.
const (
	clusterConfigPath = "/var/lib/croncrow/agent.yml"
	clusterStateDir   = "/var/lib/croncrow/state"
)

// kubernetes runs the agent in cluster mode. At first start (no config
// file yet) it registers with the enrollment token and writes the config
// next to its state, on the pod's volume.
func kubernetes(args []string) int {
	fs := flag.NewFlagSet("kubernetes", flag.ExitOnError)
	cfgPath := fs.String("config", clusterConfigPath, "config file (written at first start)")
	server := fs.String("server", os.Getenv("CRONCROW_SERVER"), "server URL (or CRONCROW_SERVER), for the first start")
	tokenFile := fs.String("token-file", "", "file holding the enrollment token, instead of CRONCROW_TOKEN")
	name := fs.String("cluster-name", os.Getenv("CRONCROW_CLUSTER_NAME"), "name the cluster is shown under (or CRONCROW_CLUSTER_NAME)")
	namespaces := fs.String("namespaces", os.Getenv("CRONCROW_NAMESPACES"), "comma-separated namespaces to read, all when empty (or CRONCROW_NAMESPACES)")
	timezone := fs.String("timezone", agent.DefaultKubernetesZone, "time zone of the CronJobs without spec.timeZone")
	insecure := fs.Bool("insecure", false, "allow a plain http:// server URL")
	debug := fs.Bool("debug", false, "verbose logging")
	_ = fs.Parse(args)
	log := newLogger(*debug)

	cfg, err := agent.LoadConfig(*cfgPath)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		if cfg, err = registerCluster(*cfgPath, *server, *tokenFile, *name, *namespaces, *timezone, *insecure); err != nil {
			log.Error("registration failed", "err", err)
			return 1
		}
		log.Info("registered the cluster", "name", cfg.Hostname, "config", *cfgPath)
	default:
		log.Error("cannot load config", "err", err)
		return 1
	}
	cfg.Kubernetes.Enabled = true
	return runDaemon(cfg, *cfgPath, log)
}

func registerCluster(path, server, tokenFile, name, namespaces, timezone string, insecure bool) (*agent.Config, error) {
	if server == "" {
		return nil, errors.New("no config yet: --server (or CRONCROW_SERVER) is needed to register")
	}
	tok, err := agent.EnrollmentToken("", tokenFile, os.Getenv, os.Stdin)
	if err != nil {
		return nil, err
	}
	_ = os.Unsetenv(agent.TokenEnv)
	cfg := agent.DefaultConfig()
	cfg.ServerURL = strings.TrimRight(server, "/")
	cfg.Insecure = insecure
	cfg.AllowCrontabEdits = false
	cfg.StateDir = clusterStateDir
	cfg.Hostname = name
	if cfg.Hostname == "" {
		cfg.Hostname = agent.DefaultClusterName
	}
	cfg.Kubernetes = agent.KubernetesConfig{Enabled: true, Timezone: timezone}
	if namespaces != "" {
		for _, ns := range strings.Split(namespaces, ",") {
			if ns = strings.TrimSpace(ns); ns != "" {
				cfg.Kubernetes.Namespaces = append(cfg.Kubernetes.Namespaces, ns)
			}
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	var version func(context.Context) (string, error)
	if kc, err := kube.InCluster(); err == nil {
		version = kc.Version
	}
	host := agent.ClusterHostInfo(cfg, version)()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := agent.NewClient(cfg.ServerURL, "").Register(ctx, protocol.RegisterRequest{Token: tok, Hostname: host.Hostname, Host: host})
	if err != nil {
		return nil, err
	}
	cfg.APIKey = resp.APIKey
	if resp.HeartbeatInterval >= 10 {
		cfg.Interval = time.Duration(resp.HeartbeatInterval) * time.Second
	}
	if err := cfg.Save(path); err != nil {
		return nil, fmt.Errorf("cannot write config: %w", err)
	}
	return cfg, nil
}

func register(args []string) int {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	server := fs.String("server", "", "server URL, e.g. https://croncrow.example.com")
	token := fs.String("token", "", "enrollment token (prefer CRONCROW_TOKEN or --token-file: a command line is visible to every local user)")
	tokenFile := fs.String("token-file", "", "file holding the enrollment token, - for standard input")
	cfgPath := fs.String("config", agent.DefaultConfigPath, "config file to write")
	insecure := fs.Bool("insecure", false, "allow a plain http:// server URL")
	noEdits := fs.Bool("no-crontab-edits", false, "never let the server change crontabs (full tracking off)")
	hostname := fs.String("hostname", "", "name to report instead of the system hostname")
	_ = fs.Parse(args)
	if *server == "" {
		fmt.Fprint(os.Stderr, "register needs --server\n\n"+usage)
		return 2
	}
	tok, err := agent.EnrollmentToken(*token, *tokenFile, os.Getenv, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	_ = os.Unsetenv(agent.TokenEnv)
	cfg := agent.DefaultConfig()
	cfg.ServerURL = strings.TrimRight(*server, "/")
	cfg.Insecure = *insecure
	cfg.AllowCrontabEdits = !*noEdits
	cfg.Hostname = *hostname
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	host := agent.HostInfo("/", cfg.Hostname)
	host.AllowCrontabEdits = cfg.AllowCrontabEdits
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := agent.NewClient(cfg.ServerURL, "").Register(ctx, protocol.RegisterRequest{Token: tok, Hostname: host.Hostname, Host: host})
	if err != nil {
		fmt.Fprintln(os.Stderr, "registration failed:", err)
		return 1
	}
	cfg.APIKey = resp.APIKey
	if resp.HeartbeatInterval >= 10 {
		cfg.Interval = time.Duration(resp.HeartbeatInterval) * time.Second
	}
	if err := cfg.Save(*cfgPath); err != nil {
		fmt.Fprintln(os.Stderr, "cannot write config:", err)
		return 1
	}
	fmt.Printf("Registered %s as agent #%d. Configuration written to %s\n", host.Hostname, resp.AgentID, *cfgPath)
	return 0
}

// run is the full-tracking wrapper. It must never get in the way of the
// job: whatever happens with the server, the command runs and its exit
// code and output are passed through unchanged.
func run(args []string) int {
	job, cfgPath := "", agent.DefaultConfigPath
	i := 0
	for ; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			i++
			goto done
		case a == "--job" && i+1 < len(args):
			job = args[i+1]
			i++
		case strings.HasPrefix(a, "--job="):
			job = strings.TrimPrefix(a, "--job=")
		case a == "--config" && i+1 < len(args):
			cfgPath = args[i+1]
			i++
		default:
			goto done
		}
	}
done:
	cmdArgs := args[i:]
	if len(cmdArgs) == 0 {
		fmt.Fprint(os.Stderr, "run needs a command after --\n\n"+usage)
		return 2
	}
	w := &agent.Wrapper{JobKey: job, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	stateDir := agent.DefaultStateDir
	if cfg, err := agent.LoadConfig(cfgPath); err == nil {
		w.Client = agent.NewClient(cfg.ServerURL, cfg.APIKey)
		stateDir = cfg.StateDir
	}
	w.Inbox = &agent.Spool{Dir: filepath.Join(stateDir, agent.InboxDir)}
	if job == "" || !discovery.ValidKey(job) {
		w.Client, w.Inbox = nil, nil // nothing to report against
	}
	return w.Run(cmdArgs)
}

func discover() int {
	jobs, errs := newDiscoverer().Discover()
	for _, err := range errs {
		if !errors.Is(err, os.ErrPermission) {
			fmt.Fprintln(os.Stderr, "warning:", err)
		} else {
			fmt.Fprintln(os.Stderr, "warning: permission denied (run as root to see every crontab):", err)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(jobs); err != nil {
		return 1
	}
	return 0
}
