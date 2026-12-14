// Shrinkfin converts Jellyfin movies and episodes into compact, good-looking
// MKV files to watch offline.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"shrinkfin/internal/config"
	"shrinkfin/internal/encode"
	"shrinkfin/internal/jellyfin"
	"shrinkfin/internal/queue"
	"shrinkfin/internal/server"
	"shrinkfin/internal/store"
	"shrinkfin/web"
)

func main() {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration error", "err", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		slog.Error("cannot create the data folder: it must be writable by the user Shrinkfin runs as",
			"err", err, "dir", cfg.OutputDir, "uid", os.Getuid(), "gid", os.Getgid())
		os.Exit(1)
	}
	slog.Info("starting Shrinkfin", "version", server.Version, "output", cfg.OutputDir, "retention_days", cfg.RetentionDays, "jellyfin", cfg.JellyfinURL)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	caps := encode.DetectCaps(ctx, cfg.FFmpegPath, cfg.FFprobePath, cfg.VAAPIDevice)
	caps.Log()

	jf := jellyfin.New(cfg.JellyfinURL, cfg.JellyfinAPIKey)
	pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
	if info, err := jf.Ping(pctx); err != nil {
		slog.Warn("Jellyfin is not reachable right now (outputs still work)", "err", err)
	} else {
		slog.Info("connected to Jellyfin", "server", info.ServerName, "version", info.Version)
	}
	pcancel()

	hub := server.NewHub()
	st, err := store.Open(cfg.OutputDir, hub.Publish)
	if err != nil {
		slog.Error("cannot open state: the data folder must be writable by the user Shrinkfin runs as",
			"err", err, "dir", cfg.OutputDir, "uid", os.Getuid(), "gid", os.Getgid())
		os.Exit(1)
	}
	hub.SetSnapshot(func(kind string) any {
		if kind == "jobs" {
			return st.Jobs()
		}
		return map[string]any{"changed": true}
	})

	mgr := queue.New(cfg, jf, st, caps)
	mgr.Start(ctx)
	go func() {
		mctx, mcancel := context.WithTimeout(ctx, 10*time.Second)
		defer mcancel()
		mgr.LogMediaCheck(mctx)
	}()

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           server.New(cfg, jf, st, mgr, hub, web.Dist()).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		slog.Warn("HTTP server did not shut down cleanly", "err", err)
	}
	// Give a running ffmpeg a moment to receive its cancel signal.
	time.Sleep(500 * time.Millisecond)
}
