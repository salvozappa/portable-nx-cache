package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/salvozappa/portable-nx-cache/internal/config"
	"github.com/salvozappa/portable-nx-cache/internal/server"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	srv := server.NewCacheServer(server.Options{
		Token:           cfg.Token,
		MaxArtifactSize: cfg.MaxArtifactSize,
		CacheDir:        cfg.CacheDir,
		MaxMemory:       cfg.MaxMemory,
		MaxAge:          cfg.MaxAge,
		MaxDiskSize:     cfg.MaxDiskSize,
	})

	// Initialize cache (list disk artifacts)
	if err := srv.InitCache(); err != nil {
		log.Printf("Warning: failed to initialize cache: %v", err)
	}

	http.HandleFunc("PUT /v1/cache/", srv.AuthMiddleware(srv.HandlePut))
	http.HandleFunc("GET /v1/cache/", srv.AuthMiddleware(srv.HandleGet))
	http.HandleFunc("GET /ready", srv.HandleReady)

	addr := fmt.Sprintf(":%s", cfg.Port)
	httpServer := &http.Server{
		Addr:    addr,
		Handler: http.DefaultServeMux,
	}

	// Start server in goroutine
	go func() {
		log.Printf("Starting Portable Nx Cache server on %s", addr)
		log.Printf("Cache directory: %s", cfg.CacheDir)
		log.Printf("Max memory: %d MB", cfg.MaxMemory/(1024*1024))

		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	// Wait for shutdown signal
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop

	log.Println("Shutting down server...")

	// Graceful shutdown with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}

	log.Println("Server stopped gracefully")
}
