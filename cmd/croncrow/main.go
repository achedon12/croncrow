// Command croncrow is the Croncrow server: API, embedded UI and monitor.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // schedules use IANA zones even in a scratch image

	"github.com/achedon12/croncrow/internal/api"
	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/notify"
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
	if err := run(); err != nil {
		slog.Error("croncrow stopped", "err", err)
		os.Exit(1)
	}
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

	sender := notify.NewSender(cfg.Notify)
	sender.SMTP = cfg.SMTP
	sender.Log = log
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
	go mon.Run(ctx)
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
	mon.Wait()
	return nil
}
