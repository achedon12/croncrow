// Command croncrow-agent discovers the scheduled jobs of a Linux host and
// reports them, with their runs, to a Croncrow server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

const usage = `Usage:
  croncrow-agent [daemon] [--config PATH]      run the agent (default)
  croncrow-agent register --server URL [--token-file PATH|-] [--config PATH] [--insecure] [--no-crontab-edits]
                       (token from CRONCROW_TOKEN, --token-file, or --token TOKEN, which
                       other local users can see in the process list)
  croncrow-agent run --job KEY [--config PATH] -- COMMAND [ARGS...]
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

func daemon(args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", agent.DefaultConfigPath, "config file")
	debug := fs.Bool("debug", false, "verbose logging")
	_ = fs.Parse(args)

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := agent.LoadConfig(*cfgPath)
	if err != nil {
		log.Error("cannot load config", "err", err)
		return 1
	}
	if err := agent.PrepareStateDir(cfg.StateDir); err != nil {
		log.Error("cannot prepare state directory", "err", err)
		return 1
	}
	bin, err := os.Executable()
	if err == nil {
		bin, _ = filepath.EvalSymlinks(bin)
	}
	outbox, inbox := agent.NewSpools(cfg.StateDir)
	outbox.OnDrop = func(n int) {
		log.Warn("offline spool full: dropped the oldest batches (the server has been unreachable for long)", "batches", n)
	}
	a := &agent.Agent{
		Config:     cfg,
		Client:     agent.NewClient(cfg.ServerURL, cfg.APIKey),
		Discoverer: newDiscoverer(),
		Editor:     &agent.Editor{Root: "/", StateDir: cfg.StateDir, Binary: bin, Crontab: agent.SystemCrontab{}},
		Outbox:     outbox,
		Inbox:      inbox,
		Log:        log,
	}
	a.Logs = agent.DetectLogSource(cfg.StateDir, a.Units)
	log.Info("croncrow-agent started", "version", version.Version, "server", cfg.ServerURL, "logs", a.Logs.Name(), "crontab_edits", cfg.AllowCrontabEdits)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		log.Error("agent stopped", "err", err)
		return 1
	}
	return 0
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
