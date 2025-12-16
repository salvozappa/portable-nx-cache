<p align="center">
  <img src="./.github/assets/logo.png" alt="Portable Nx Cache Logo" />
</p>

# Portable Nx Cache

A 0-dependencies remote cache server implementation for Nx build system with lazy loading and LRU in-memory caching.

## Setup

After cloning the repository, run:

```bash
make
```

This will install git hooks.

## Test

```bash
make test
```

## Build

```bash
make build
```

## Run

```bash
export PORTABLE_NX_CACHE_TOKEN=your-secret-token
export PORTABLE_NX_CACHE_PORT=8080  # optional, defaults to 8080
export PORTABLE_NX_CACHE_DIR=./.portable-nx-cache  # optional, defaults to ./.portable-nx-cache
export PORTABLE_NX_CACHE_MAX_MEMORY=500MB  # optional, defaults to 500MB
make run
```

Or run the binary directly:

```bash
./bin/nx-cache-server
```

## Using with Nx

Once the cache server is running, configure your Nx workspace to use it by setting the following environment variables:

```bash
export NX_SELF_HOSTED_REMOTE_CACHE_SERVER=http://localhost:8080
export NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN=your-secret-token
```

Then run your Nx commands as usual:

```bash
npx nx build my-app
```

Nx will automatically store and retrieve build artifacts from your cache server.

### Nx Environment Variables

- **`NX_SELF_HOSTED_REMOTE_CACHE_SERVER`**: URL of the cache server (e.g., `http://localhost:8080`)
- **`NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN`**: The same token you configured in `PORTABLE_NX_CACHE_TOKEN`
- **`NODE_TLS_REJECT_UNAUTHORIZED`**: Set to `0` to disable TLS certificate validation (only for development/testing)

### Configuration

The server is configured via environment variables:

- **`PORTABLE_NX_CACHE_TOKEN`** (required): Authentication token for API access
- **`PORTABLE_NX_CACHE_PORT`** (optional): HTTP server port (default: `8080`)
- **`PORTABLE_NX_CACHE_DIR`** (optional): Cache directory path (default: `./.portable-nx-cache`)
- **`PORTABLE_NX_CACHE_MAX_MEMORY`** (optional): Maximum LRU cache size in memory (default: `500MB`)
  - Supports size suffixes: `B`, `KB`, `MB`, `GB`
  - Examples: `1GB`, `256MB`, `512MB`
- **`PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE`** (optional): Maximum size per artifact (default: `50MB`)
  - Supports size suffixes: `B`, `KB`, `MB`, `GB`

## Architecture

The cache server uses a two-tier storage system:

1. **LRU In-Memory Cache**: Recently accessed artifacts kept in memory
   - Configurable size limit (default: 500MB)
   - Fast access for hot data (sub-millisecond response time)
   - Automatic eviction of least recently used items when capacity exceeded

2. **Disk Storage**: All artifacts are persisted to disk in the cache directory
   - Each artifact is stored as a separate file named by its hash
   - Directory structure: `.portable-nx-cache/{hash}`
   - Write-through on PUT: artifacts immediately written to disk

## API Endpoints

- `PUT /v1/cache/{hash}` - Upload a cache artifact
- `GET /v1/cache/{hash}` - Download a cache artifact

Both endpoints require Bearer token authentication via the `Authorization` header.
