package main

import (
	"fmt"
	"os"
)

type Config struct {
	Token string
	Port  string
}

func LoadConfig() (*Config, error) {
	token := os.Getenv("PORTABLE_NX_CACHE_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("PORTABLE_NX_CACHE_TOKEN environment variable is required")
	}

	port := os.Getenv("PORTABLE_NX_CACHE_PORT")
	if port == "" {
		port = "8080"
	}

	return &Config{
		Token: token,
		Port:  port,
	}, nil
}
