package main

import (
	"fmt"
	"log"
	"net/http"
)

func main() {
	config, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	server := NewCacheServer(config.Token, config.MaxArtifactSize)

	http.HandleFunc("PUT /v1/cache/", server.authMiddleware(server.handlePut))
	http.HandleFunc("GET /v1/cache/", server.authMiddleware(server.handleGet))

	addr := fmt.Sprintf(":%s", config.Port)
	log.Printf("Starting Portable Nx Cache server on %s", addr)
	log.Printf("Cache storage: in-memory (no persistence)")

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
