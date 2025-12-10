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
)

func main() {
	config, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	server := NewCacheServer(
		config.Token,
		config.MaxArtifactSize,
		config.CacheDir,
		config.MaxMemory,
	)

	// Initialize cache (list disk artifacts)
	if err := server.InitCache(); err != nil {
		log.Printf("Warning: failed to initialize cache: %v", err)
	}

	http.HandleFunc("PUT /v1/cache/", server.authMiddleware(server.handlePut))
	http.HandleFunc("GET /v1/cache/", server.authMiddleware(server.handleGet))

	addr := fmt.Sprintf(":%s", config.Port)
	srv := &http.Server{
		Addr:    addr,
		Handler: http.DefaultServeMux,
	}

	// Start server in goroutine
	go func() {
		log.Printf("Starting Portable Nx Cache server on %s", addr)
		log.Printf("Cache directory: %s", config.CacheDir)
		log.Printf("Max memory: %d MB", config.MaxMemory/(1024*1024))

		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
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

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("Server shutdown error: %v", err)
	}

	log.Println("Server stopped gracefully")
}
