// Command croncrow is the Croncrow server: API, embedded UI and monitor.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // schedules use IANA zones even in a scratch image

	"github.com/achedon12/croncrow/internal/api"
	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/cli"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/otel"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
	"github.com/achedon12/croncrow/scripts"
	"github.com/achedon12/croncrow/web"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		os.Stdout.WriteString(version.Version + "\n")
		return
	}
	// The command-line client: "croncrow jobs", "croncrow config apply"...
	// talk to this server (or the one CRONCROW_URL names).
	if len(os.Args) > 1 && cli.IsCommand(os.Args[1]) {
		os.Exit(cli.Main(os.Args[1:], localURL(os.Getenv("CRONCROW_ADDR"))))
	}
	if err := run(); err != nil {
		slog.Error("croncrow stopped", "err", err)
		os.Exit(1)
	}
}

// localURL is the address of a server listening on addr, from this
// machine (or container).
func localURL(addr string) string {
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func run() error {
	cfg, err := api.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	otelCfg, err := otel.FromEnv(os.Getenv)
	if err != nil {
		return err
	}

	sender := notify.NewSender(cfg.Notify)
	sender.SMTP = cfg.SMTP
	sender.Log = log
	sender.Store = st
	sender.TicketAllowPrivate = cfg.TicketAllowPrivate()
	mon := &monitor.Monitor{
		Store: st, Sender: sender, Log: log,
		Defaults: monitor.Defaults{RetentionDays: cfg.RetentionDays, GraceMinutes: cfg.GraceMinutes, PublicURL: cfg.PublicURL,
			AuditRetentionDays: cfg.AuditRetentionDays, BackupIntervalHours: cfg.BackupIntervalHours, BackupKeep: cfg.BackupKeep},
		Backups:  &backup.Manager{Store: st, Dir: filepath.Join(cfg.DataDir, backup.DirName), Log: log},
		Throttle: time.Duration(cfg.AlertThrottleMinutes) * time.Minute,
	}
	sender.WebPush = notify.NewWebPush(st, func(ctx context.Context) string {
		return api.VAPIDSubject(cfg.WebPushSubject, mon.Settings(ctx).PublicURL)
	})
	srv := api.New(cfg, st, mon, log)
	srv.InstallScript = scripts.InstallSh
	srv.InstallScriptWindows = scripts.InstallWindowsPs1
	srv.Backups = mon.Backups
	if ui, ok := web.Dist(); ok {
		srv.UI = ui
	} else {
		log.Warn("web UI not built into this binary: serving a placeholder page")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	token, needed, err := srv.PrepareSetup(ctx)
	if err != nil {
		return err
	}
	if needed {
		srv.AnnounceSetup(ctx, os.Stderr, token)
	}
	var exporterDone chan struct{}
	observers := monitor.RunObservers{srv.Exporter()}
	if otelCfg != nil {
		exp := otel.New(*otelCfg, nil, log)
		observers = append(observers, exp)
		exporterDone = make(chan struct{})
		go func() {
			defer close(exporterDone)
			exp.Run(ctx)
		}()
		log.Info("OpenTelemetry export on", "endpoint", otelCfg.Endpoint, "interval", otelCfg.Interval)
	}
	mon.Telemetry = observers
	exportDone := make(chan struct{})
	go func() {
		srv.RunExport(ctx)
		close(exportDone)
	}()
	go mon.Run(ctx)
	sshDone := make(chan struct{})
	go func() {
		srv.RunSSH(ctx)
		close(sshDone)
	}()
	githubDone := make(chan struct{})
	go func() {
		srv.RunGitHub(ctx)
		close(githubDone)
	}()
	gitlabDone := make(chan struct{})
	go func() {
		srv.RunGitLab(ctx)
		close(gitlabDone)
	}()
	giteaDone := make(chan struct{})
	go func() {
		srv.RunGitea(ctx)
		close(giteaDone)
	}()
	srv.Stats.Announce(ctx)
	go srv.Stats.Run(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("croncrow listening", "addr", cfg.Addr, "version", version.Version, "data", cfg.DataDir)
		errc <- httpSrv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdown)
	stop() // ends the SSH, GitHub, GitLab and Gitea polls
	<-sshDone
	<-githubDone
	<-gitlabDone
	<-giteaDone
	mon.Wait()
	<-exportDone // its last delivery, for export.ShutdownTimeout at most
	if exporterDone != nil {
		stop()
		<-exporterDone
	}
	return nil
}
