# Portable Nx Cache

A simple in-memory remote cache server implementation for Nx build system.

## Setup

After cloning the repository, run:

```bash
make
```

This will install git hooks and download dependencies.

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
make run
```

Or run the binary directly:

```bash
./nx-cache-server
```

## API Endpoints

- `PUT /v1/cache/{hash}` - Upload a cache artifact
- `GET /v1/cache/{hash}` - Download a cache artifact

Both endpoints require Bearer token authentication via the `Authorization` header.
