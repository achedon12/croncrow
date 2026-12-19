// Command croncrow-agent discovers the scheduled jobs of a Linux host (or
// the tasks of a Windows host's Task Scheduler) and reports them, with
// their runs, to a Croncrow server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/agent"
	"github.com/achedon12/croncrow/internal/kube"
	"github.com/achedon12/croncrow/internal/nomad"
	"github.com/achedon12/croncrow/internal/ofelia"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/selfupdate"
	"github.com/achedon12/croncrow/internal/version"
)

const usage = `Usage:
  croncrow-agent [daemon] [--config PATH]      run the agent (default)
  croncrow-agent register --server URL [--token-file PATH|-] [--config PATH] [--insecure] [--no-crontab-edits] [--self-update]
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
	if code, ok := runService(); ok {
		os.Exit(code)
	}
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

func newLogger(debug bool) *slog.Logger {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// daemonFlags reads the daemon's options.
func daemonFlags(args []string) (cfgPath string, debug bool) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	path := fs.String("config", agent.DefaultConfigPath, "config file")
	dbg := fs.Bool("debug", false, "verbose logging")
	_ = fs.Parse(args)
	return *path, *dbg
}

func daemon(args []string) int {
	cfgPath, debug := daemonFlags(args)
	log := newLogger(debug)
	cfg, err := agent.LoadConfig(cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runDaemon(ctx, cfg, cfgPath, log)
}

func runDaemon(ctx context.Context, cfg *agent.Config, cfgPath string, log *slog.Logger) int {
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}
	bin, err := os.Executable()
	if err == nil {
		bin, err = filepath.EvalSymlinks(bin)
	}
	if err != nil {
		bin = ""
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
		setupLocal(a, cfg, cfgPath, bin, log)
	}
	if cfg.Docker.Enabled {
		a.Sources = append(a.Sources, &ofelia.Source{Docker: ofelia.NewDocker(cfg.Docker.Socket), StateDir: cfg.StateDir})
	}
	if n := cfg.Nomad; n.Enabled {
		nc, err := nomad.New(n.Address, n.TokenFile, n.Region, nomad.TLS{CAFile: n.CAFile, CertFile: n.CertFile, KeyFile: n.KeyFile, ServerName: n.ServerName})
		if err != nil {
			log.Error("nomad", "err", err)
			return 1
		}
		a.Sources = append(a.Sources, &nomad.Source{Client: nc, Namespace: n.Namespace, StateDir: cfg.StateDir})
	}
	if cfg.SelfUpdate {
		a.Updater = newUpdater(a, cfg, bin, log)
	}
	logs := agent.ClusterLogSource
	switch {
	case a.Logs != nil:
		logs = a.Logs.Name()
	case a.Host != nil && !cfg.Kubernetes.Enabled:
		logs = a.Host().LogSource
	}
	log.Info("croncrow-agent started", "version", version.Version, "server", cfg.ServerURL, "logs", logs,
		"crontab_edits", cfg.AllowCrontabEdits, "run_now", a.RunNow != nil, "kubernetes", cfg.Kubernetes.Enabled,
		"docker", cfg.Docker.Enabled, "nomad", cfg.Nomad.Enabled, "self_update", cfg.SelfUpdate)

	err = a.Run(ctx)
	switch {
	case errors.Is(err, agent.ErrRestart):
		log.Info("restarting with the updated binary", "binary", bin)
		return restart(bin, log)
	case err != nil:
		log.Error("agent stopped", "err", err)
		return 1
	}
	return 0
}

// newUpdater sets up self-updates. They are refused, with the reason
// reported to the server, in cluster mode (the image is updated instead)
// and for a binary a package manager owns.
func newUpdater(a *agent.Agent, cfg *agent.Config, bin string, log *slog.Logger) *selfupdate.Updater {
	u := &selfupdate.Updater{Exe: bin, StateDir: cfg.StateDir, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Current: version.Version,
		Verifier: &selfupdate.Sigstore{CacheDir: cfg.StateDir}, Restart: a.RequestRestart, Log: log}
	switch {
	case cfg.Kubernetes.Enabled:
		u.Refuse = "the agent does not update itself in cluster mode: change the image of its deployment"
	case bin == "":
		u.Refuse = "the agent cannot find its own binary"
	default:
		u.Refuse = selfupdate.ManagedBy(bin)
	}
	u.Load()
	return u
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
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runDaemon(ctx, cfg, *cfgPath, log)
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
	selfUpdate := fs.Bool("self-update", false, "let admins update the agent from Croncrow (self_update: true)")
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
	cfg.AllowCrontabEdits = !*noEdits && runtime.GOOS != "windows"
	cfg.SelfUpdate = *selfUpdate
	cfg.Hostname = *hostname
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	host := agent.HostInfo("/", cfg.Hostname)
	host.AllowCrontabEdits = cfg.AllowCrontabEdits
	host.SelfUpdate = cfg.SelfUpdate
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
