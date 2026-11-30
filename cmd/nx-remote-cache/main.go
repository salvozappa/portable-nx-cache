package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/salvozappa/portable-nx-cache/internal/config"
	"github.com/salvozappa/portable-nx-cache/internal/server"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		// The logger depends on the configuration, so it doesn't exist yet.
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	logger.Info("server starting",
		"version", version,
		"port", cfg.Port,
		"cache_dir", cfg.CacheDir,
		"max_memory_bytes", cfg.MaxMemory,
		"max_artifact_bytes", cfg.MaxArtifactSize,
		"max_age_days", int(cfg.MaxAge/(24*time.Hour)),
		"max_disk_bytes", cfg.MaxDiskSize,
		"log_level", strings.ToLower(cfg.LogLevel.String()),
	)

	srv := server.NewCacheServer(server.Options{
		Token:           cfg.Token,
		MaxArtifactSize: cfg.MaxArtifactSize,
		CacheDir:        cfg.CacheDir,
		MaxMemory:       cfg.MaxMemory,
		MaxAge:          cfg.MaxAge,
		MaxDiskSize:     cfg.MaxDiskSize,
		Logger:          logger,
	})

	// Open the cache directory and evict. On failure, keep serving: /ready
	// and the cache routes answer 503.
	if err := srv.InitCache(); err != nil {
		logger.Error("failed to initialize cache; answering 503", "error", err)
	}

	httpServer := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: srv.Handler(),
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	sig := <-stop

	logger.Info("shutdown started", "signal", sig.String())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Error("shutdown error", "error", err)
	}

	logger.Info("server stopped", "signal", sig.String())
}
