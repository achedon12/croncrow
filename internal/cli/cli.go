// Package cli is croncrow's command-line client: it lists jobs, runs and
// incidents, shows run output, acknowledges incidents, exports or
// imports the configuration and imports push checks from other services,
// through the API with an API token. The
// server binary runs it for these subcommands, and croncrow-cli is the
// same client on its own.
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// Exit codes.
const (
	ExitOK       = 0
	ExitError    = 1 // the server refused, or could not be reached
	ExitUsage    = 2 // wrong command line or configuration
	ExitAuth     = 3 // the token is missing, wrong, or lacks a scope (401, 403)
	ExitNotFound = 4 // no such job, run or incident (404)
	ExitChanges  = 5 // config diff --exit-code: the file differs from the server
	ExitAborted  = 130
)

// commands are the client's subcommands.
var commands = map[string]bool{"jobs": true, "runs": true, "logs": true, "ack": true, "incidents": true, "config": true, "import": true, "help": true}

// IsCommand reports whether name is a client subcommand (the server
// binary hands those over to Main).
func IsCommand(name string) bool { return commands[name] }

// Env is what a run of the client works with; tests replace it.
type Env struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) string
	// ConfigPath is the configuration file ("" for the default one).
	ConfigPath string
	// DefaultURL is used when nothing else names the server (the server
	// binary sets its own address).
	DefaultURL string
	HTTP       *http.Client
	// Location shows times; PollInterval paces logs --follow.
	Location     *time.Location
	PollInterval time.Duration
	// IsTerminal reports whether a writer is a terminal: logs escapes the
	// control characters of run output there (nil: never a terminal).
	IsTerminal func(io.Writer) bool
}

// Main runs the client with the process's environment, stops cleanly on
// Ctrl-C, and returns the exit code.
func Main(args []string, defaultURL string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return Run(ctx, args, &Env{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Getenv: os.Getenv, DefaultURL: defaultURL,
		HTTP: &http.Client{Timeout: 60 * time.Second}, Location: time.Local, PollInterval: 2 * time.Second, IsTerminal: isTerminal})
}

const usage = `croncrow: command-line client of a Croncrow server

Usage:
  croncrow jobs [--host NAME] [--tag TAG] [--status STATUS]
  croncrow runs JOB [--limit N]          JOB: a job id, or host/label
  croncrow logs RUN [--follow]
  croncrow incidents [--status active|open|acknowledged|resolved|all]
  croncrow ack INCIDENT [--note TEXT]
  croncrow config export                 the configuration, as YAML, on stdout
  croncrow config diff FILE [--prune] [--exit-code]
  croncrow config apply FILE [--prune] [--yes]
  croncrow import healthchecks --api-key-env VAR|--api-key-file FILE [--base-url URL] [--team ID] [--apply]
  croncrow import cronitor FILE [--team ID] [--apply]
                                         push checks from another service (a dry run without --apply)

Every command takes:
  --url URL        the server (or CRONCROW_URL, or url: in the config file)
  --token TOKEN    an API token (or CRONCROW_TOKEN, or token: in the config file)
  --json, -o json  JSON output, for scripts (-o table is the default)
  --config FILE    the config file (default ~/.config/croncrow/cli.yml)

Exit codes: 0 done, 1 error, 2 usage, 3 not allowed (token), 4 not found,
5 differences (config diff --exit-code), 130 interrupted.
`

// options are the flags every command takes.
type options struct {
	url, token, output, config string
	json                       bool
}

func (o *options) register(fs *flag.FlagSet) {
	fs.StringVar(&o.url, "url", o.url, "server URL")
	fs.StringVar(&o.token, "token", o.token, "API token")
	fs.StringVar(&o.output, "o", o.output, "output: table or json")
	fs.BoolVar(&o.json, "json", o.json, "JSON output")
	fs.StringVar(&o.config, "config", o.config, "config file")
}

// usageError is a wrong command line.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error { return usageError{fmt.Sprintf(format, args...)} }

// parse reads flags anywhere among the arguments, and returns the others.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return rest, nil
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// Run runs the client and returns the exit code.
func Run(ctx context.Context, args []string, env *Env) int {
	// Error messages come from the server: shown with their control
	// characters escaped.
	e := *env
	e.Stderr = escaper{env.Stderr}
	env = &e
	err := run(ctx, args, env)
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, flag.ErrHelp):
		return ExitOK
	case ctx.Err() != nil:
		fmt.Fprintln(env.Stderr, "croncrow: interrupted")
		return ExitAborted
	}
	var ue usageError
	if errors.As(err, &ue) {
		fmt.Fprintln(env.Stderr, "croncrow: "+ue.msg)
		fmt.Fprintln(env.Stderr, "Run 'croncrow help' for the commands.")
		return ExitUsage
	}
	var ae *apiError
	if errors.As(err, &ae) {
		fmt.Fprintln(env.Stderr, "croncrow: "+ae.Error())
		for _, p := range ae.problems {
			if p != ae.msg {
				fmt.Fprintln(env.Stderr, "  "+p)
			}
		}
		switch ae.status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return ExitAuth
		case http.StatusNotFound:
			return ExitNotFound
		}
		return ExitError
	}
	var ce codeError
	if errors.As(err, &ce) {
		if ce.msg != "" {
			fmt.Fprintln(env.Stderr, "croncrow: "+ce.msg)
		}
		return ce.code
	}
	fmt.Fprintln(env.Stderr, "croncrow: "+err.Error())
	return ExitError
}

// codeError ends a command with a given exit code.
type codeError struct {
	code int
	msg  string
}

func (e codeError) Error() string { return e.msg }

func run(ctx context.Context, args []string, env *Env) error {
	// The common flags may come before the command too.
	var o options
	if len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" && args[0] != "--version" {
		global := flag.NewFlagSet("croncrow", flag.ContinueOnError)
		global.SetOutput(io.Discard)
		o.register(global)
		if err := global.Parse(args); err != nil {
			return usageError{err.Error()}
		}
		args = global.Args()
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(env.Stdout, usage)
		return nil
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(env.Stdout, version.Version)
		return nil
	}
	cmd, args := args[0], args[1:]
	if cmd == "config" {
		if len(args) == 0 {
			return usagef("config needs export, diff or apply")
		}
		cmd, args = "config "+args[0], args[1:]
	}
	if cmd == "import" {
		if len(args) == 0 {
			return usagef("import needs healthchecks or cronitor")
		}
		cmd, args = "import "+args[0], args[1:]
	}
	c, ok := commandTable[cmd]
	if !ok {
		return usagef("unknown command %q", cmd)
	}
	fs := flag.NewFlagSet("croncrow "+cmd, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	o.register(fs)
	flags := c.flags(fs)
	fs.Usage = func() {
		fmt.Fprintf(env.Stderr, "Usage: croncrow %s %s\n\n%s\n\nFlags:\n", cmd, c.args, c.help)
		fs.PrintDefaults()
	}
	rest, err := parse(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err.Error()}
	}
	if len(rest) != c.nargs {
		return usagef("%s takes %s", cmd, map[bool]string{true: "no argument", false: c.args}[c.nargs == 0])
	}
	if o.output != "" && o.output != "json" && o.output != "table" {
		return usagef("-o must be table or json")
	}
	client, err := newClient(env, &o)
	if err != nil {
		return err
	}
	client.json = o.json || o.output == "json"
	return c.run(ctx, client, flags, rest)
}

// command is one subcommand.
type command struct {
	args  string
	help  string
	nargs int
	// flags registers the command's own flags; run gets what it returned.
	flags func(*flag.FlagSet) any
	run   func(ctx context.Context, c *client, flags any, args []string) error
}

// --- configuration ------------------------------------------------------------------

// defaultConfigPath is ~/.config/croncrow/cli.yml ($XDG_CONFIG_HOME, and
// %AppData% on Windows).
func defaultConfigPath(getenv func(string) string) string {
	if runtime.GOOS == "windows" {
		if dir := getenv("AppData"); dir != "" {
			return filepath.Join(dir, "croncrow", "cli.yml")
		}
	}
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "croncrow", "cli.yml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "croncrow", "cli.yml")
}

// readConfigFile reads the flat "key: value" file. It refuses a file that
// others than its owner can read: it holds a token.
func readConfigFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other users: chmod 600 it first", path)
	}
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if !ok || (k != "url" && k != "token") {
			return nil, fmt.Errorf("%s:%d: expected a url or token key", path, n)
		}
		out[k] = v
	}
	return out, sc.Err()
}

// loopback reports whether a host is this machine.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newClient(env *Env, o *options) (*client, error) {
	path := o.config
	if path == "" {
		path = env.ConfigPath
	}
	if path == "" {
		path = defaultConfigPath(env.Getenv)
	}
	file := map[string]string{}
	if path != "" {
		var err error
		if file, err = readConfigFile(path); err != nil {
			return nil, usageError{err.Error()}
		}
	}
	pick := func(vals ...string) string {
		for _, v := range vals {
			if v != "" {
				return v
			}
		}
		return ""
	}
	base := pick(o.url, env.Getenv("CRONCROW_URL"), file["url"], env.DefaultURL)
	token := pick(o.token, env.Getenv("CRONCROW_TOKEN"), file["token"])
	if base == "" {
		return nil, usagef("no server: give --url, CRONCROW_URL or url: in %s", path)
	}
	if token == "" {
		return nil, usagef("no API token: give --token, CRONCROW_TOKEN or token: in %s", path)
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, usagef("the server URL must be an http(s) URL")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		fmt.Fprintf(env.Stderr, "croncrow: warning: %s is plain HTTP: the token travels in clear, use https\n", u.Host)
	}
	hc := env.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	loc := env.Location
	if loc == nil {
		loc = time.Local
	}
	poll := env.PollInterval
	if poll <= 0 {
		poll = 2 * time.Second
	}
	tty := env.IsTerminal != nil && env.IsTerminal(env.Stdout)
	return &client{base: u.String(), token: token, http: hc, out: env.Stdout, errOut: env.Stderr, in: env.Stdin, loc: loc, poll: poll, tty: tty, getenv: env.Getenv}, nil
}
