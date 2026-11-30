<p align="center">
  <img src="./.github/assets/logo.png" alt="Portable Nx Cache Logo" />
</p>

# Portable Nx Cache

A 0-dependencies remote cache server implementation for Nx build system with lazy loading and LRU in-memory caching.

```mermaid
flowchart TB
    Store[("CI cache storage")]
    subgraph Job ["CI job"]
        direction TB
        subgraph Local ["localhost"]
            direction LR
            Nx["Nx CLI<br/>(nx affected)"]
            Server["Portable Nx Cache<br/>(single binary)<br/>port 8080"]
        end
        Dir[(".portable-nx-cache/<br/>one file per artifact")]
    end
    Store -- "1. Restore cache" --> Dir
    Nx <-- "2. HTTP GET/PUT /v1/cache/{hash}" --> Server
    Server <-- "3. Read/write files" --> Dir
    Dir -- "4. Save cache" --> Store
```

## Setup

After cloning the repository, run:

```bash
make
```

This will install git hooks.

## Development

### Running Tests

```bash
# Run all tests
make test

# Test specific package
go test -v ./internal/cache

# Test specific function
go test -v ./internal/server -run TestHandlePut
```

### End-to-End Testing

The end-to-end suite (`e2e/e2e_test.go`, build tag `e2e`) builds the server, runs it as a separate process and tests it over HTTP and with real Nx builds. Run it with:

```bash
make e2e
```

The Nx tests need the dependencies of the fixture workspace, installed with `npm ci` in `e2e/nx-workspace`. `make e2e` (which runs `scripts/e2e.sh`) installs them if `e2e/nx-workspace/node_modules` is missing.

The suite covers:
- an Nx build that uploads its outputs and reads them back after `nx reset`
- a parallel Nx run on a generated 20-project workspace, first with an empty cache and then entirely from the remote cache
- parallel uploads of different hashes, and of one hash (one `200`, the rest `409`)
- a 16 MiB artifact, and the size limit with and without `Content-Length`
- invalid hashes, empty uploads and authentication
- graceful and abrupt exits (`SIGTERM`, `SIGKILL` during and after an upload), with restarts on the same cache directory
- eviction by age at startup, and the disk size cap at startup and after an upload

Run a single test:

```bash
go test -tags e2e -count=1 -run TestE12 ./e2e/
```

Environment variables:
- **`E2E_SKIP_NX=1`**: skip the tests that run Nx, so `npm ci` isn't needed
- **`E2E_SERVER_BIN`**: test this server binary instead of building one
- **`E2E_LOG_DIR`**: keep each test's server log in `$E2E_LOG_DIR/<TestName>/server.log`

The suite doesn't run on Windows. CI runs the unit tests on Linux, macOS and Windows, and the end-to-end suite on Linux.

### Pre-Commit Hooks

After running `make`, git hooks will automatically run these checks on each commit:
- `go mod tidy` - Ensures dependencies are clean
- `gofmt` - Formats all Go files (changes auto-staged)
- `go vet` - Checks for suspicious constructs (must pass)
- `go test` - Runs all tests (must pass)

## Build

```bash
make build
```

This builds `bin/portable-nx-cache`, with the version from `git describe --tags --always --dirty`. Print it with:

```bash
./bin/portable-nx-cache -version
```

`-version` doesn't need `PORTABLE_NX_CACHE_TOKEN`.

## Download

Each release on the [Releases page](https://github.com/salvozappa/portable-nx-cache/releases) has prebuilt binaries named `portable-nx-cache_<tag>_<os>_<arch>` (with `.exe` on Windows) for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64` and `windows/amd64`, and a `SHA256SUMS` file. Changes between versions are listed in [CHANGELOG.md](CHANGELOG.md).

## Run

```bash
export PORTABLE_NX_CACHE_TOKEN=your-secret-token
export PORTABLE_NX_CACHE_PORT=8080  # optional, defaults to 8080
export PORTABLE_NX_CACHE_DIR=./.portable-nx-cache  # optional, defaults to ./.portable-nx-cache
export PORTABLE_NX_CACHE_MAX_MEMORY=500MB  # optional, defaults to 500MB
export PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE=50MB  # optional, defaults to 50MB
export PORTABLE_NX_CACHE_MAX_AGE_DAYS=7  # optional, defaults to 7
export PORTABLE_NX_CACHE_MAX_DISK_SIZE=500MB  # optional, defaults to 500MB
export PORTABLE_NX_CACHE_LOG_LEVEL=info  # optional, defaults to info
make run
```

Or run the binary directly:

```bash
./bin/portable-nx-cache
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

| Variable | Default | Description |
|---|---|---|
| `PORTABLE_NX_CACHE_TOKEN` | (required) | Authentication token for API access. Never logged. |
| `PORTABLE_NX_CACHE_PORT` | `8080` | HTTP server port |
| `PORTABLE_NX_CACHE_DIR` | `./.portable-nx-cache` | Cache directory. Only one server process may use a cache directory at a time. |
| `PORTABLE_NX_CACHE_MAX_MEMORY` | `500MB` | Maximum size of the LRU cache in memory (size) |
| `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE` | `50MB` | Maximum size per artifact (size). Larger uploads get `413`. The server holds each upload in memory while it receives it, so uploads can use up to (number of parallel uploads) × this limit, on top of `PORTABLE_NX_CACHE_MAX_MEMORY`. |
| `PORTABLE_NX_CACHE_MAX_AGE_DAYS` | `7` | At startup, delete artifacts uploaded more than this many days ago (positive whole number). See [Cache Eviction](#cache-eviction). |
| `PORTABLE_NX_CACHE_MAX_DISK_SIZE` | `500MB` | Maximum total size of the artifacts on disk (size), enforced at startup and after every upload. Must be at least `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE`. See [Cache Eviction](#cache-eviction). |
| `PORTABLE_NX_CACHE_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`, in any case. See [Logging](#logging). |

Sizes are a whole number with an optional suffix `B`, `KB`, `MB` or `GB` (for example `1GB`, `256MB`), in any case. The units are binary: `1KB` is 1024 bytes and `1MB` is 1024 × 1024 bytes. A number without a suffix is in bytes.

An invalid value stops the server at startup with an error that names the variable.

### Cache Eviction

The server deletes old artifacts so that the cache directory doesn't grow without limit.

At startup, before `/ready` answers `200`, it:
1. deletes every artifact uploaded more than `PORTABLE_NX_CACHE_MAX_AGE_DAYS` days ago;
2. then, if the total size is still above `PORTABLE_NX_CACHE_MAX_DISK_SIZE`, deletes the oldest artifacts until it isn't.

After every upload, if the total size is above `PORTABLE_NX_CACHE_MAX_DISK_SIZE`, it deletes the oldest artifacts until it isn't. The artifact just uploaded is never deleted by its own upload. The age limit is applied only at startup, not while the server runs.

Artifacts are ordered by upload time, oldest first (by hash for equal times). Reading an artifact doesn't change its place: an artifact that is still in use is deleted once it is older than the age limit, and the next build that needs it uploads it again. Deleted artifacts are also removed from memory, so they aren't served afterwards.

The upload time is the artifact file's modification time. The age limit therefore relies on your CI cache keeping modification times when it saves and restores the cache directory. GitLab Runner keeps them, with both its default cache archiver and `FF_USE_FASTZIP` (checked with GitLab Runner 19.6.1). If your CI cache sets every file's modification time to the time of the restore, every artifact looks new at startup and the age limit deletes nothing; the size cap still applies. The `oldest_artifact_age` field of the `cache directory opened` log line shows which case you are in.

Files in the cache directory that aren't artifacts (names that aren't valid hashes, and subdirectories) are neither counted nor deleted.

Each eviction is logged with the number of artifacts deleted; see [Logging](#logging).

### Logging

The server logs to standard error, one line per event, as `key=value` pairs (Go's `log/slog` text format):

```
time=2026-11-30T17:50:45.970Z level=INFO msg="cache directory opened" entries=0 bytes=0 temp_files_removed=0 ignored_files=0 oldest_artifact_age=0s
time=2026-11-30T17:50:45.992Z level=WARN msg="upload rejected" hash=1234567890 status=409 reason=exists
time=2026-11-30T17:50:45.992Z level=INFO msg=request method=PUT path=/v1/cache/1234567890 hash=1234567890 status=409 bytes_in=3 bytes_out=35 duration_ms=0 remote_addr=[::1]:49273
```

`PORTABLE_NX_CACHE_LOG_LEVEL` sets the lowest level that is logged. The events:

| Level | `msg` | Fields |
|---|---|---|
| `info` | `server starting` | `version`, `port`, `cache_dir`, `max_memory_bytes`, `max_artifact_bytes`, `max_age_days`, `max_disk_bytes`, `log_level` |
| `info` | `cache directory opened` | `entries`, `bytes`, `temp_files_removed`, `ignored_files`, `oldest_artifact_age` |
| `info` | `startup eviction finished` | `entries_before`, `entries_after`, `bytes_before`, `bytes_after`, `age_deleted`, `size_deleted`, `delete_failures`, `duration_ms` |
| `info` | `eviction after upload` (only when something was deleted) | `hash` (the upload), `size_deleted`, `bytes_after`, `delete_failures` |
| `info` | `request` (every request except `/ready`) | `method`, `path`, `hash`, `status`, `bytes_in` (the `Content-Length`, `-1` if unknown), `bytes_out`, `duration_ms`, `remote_addr` |
| `debug` | `request` for `/ready` | same fields |
| `debug` | `artifact read`, `artifact not found`, `artifact written` | `hash`, `source` (`memory` or `disk`, reads only), `bytes` |
| `warn` | `authentication failed` | `reason` (`missing`, `format`, `invalid`), `method`, `path`, `remote_addr` |
| `warn` | `upload rejected`, `download rejected` | `hash` (uploads only), `status`, `reason` (`invalid_hash`, `exists`, `too_large`, `empty`, `read_error`), `error` (for `read_error`) |
| `warn` | `eviction failed to delete artifact` | `hash`, `error` |
| `error` | `saving artifact failed`, `loading artifact failed` (answered `500`) | `hash`, `error` |
| `error` | `failed to initialize cache; answering 503` | `error` |
| `info` | `shutdown started`, `server stopped` | `signal` |

A rejected upload logs both a `request` line and an `upload rejected` line that says why. Configuration errors are printed as `Error: ...` before the logger starts, and the server exits with status 1.

The token and the `Authorization` header are never logged, at any level.

To debug the cache in a CI job, set `PORTABLE_NX_CACHE_LOG_LEVEL=debug` for that job.

### Using with Nx in GitLab CI

You can run _Portable Nx Cache_ as a local service in your GitLab CI pipeline. This approach persists the cache directory across jobs using GitLab's cache mechanism. Because the server evicts old artifacts at startup and caps their total size (see [Cache Eviction](#cache-eviction)), the GitLab cache doesn't grow without limit.

The following is a working example of how to set it up. It downloads a pinned release and checks it against the release's `SHA256SUMS`:

```yaml
#################################################
# Portable Nx Cache Setup
#################################################

variables:
  # renovate: datasource=github-releases depName=salvozappa/portable-nx-cache
  PORTABLE_NX_CACHE_VERSION: "v0.1.0"
  PORTABLE_NX_CACHE_PORT: "8080"
  # This token is required by Nx and must match NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN
  PORTABLE_NX_CACHE_TOKEN: "portable-nx-cache"
  NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN: "portable-nx-cache"
  NX_SELF_HOSTED_REMOTE_CACHE_SERVER: "http://localhost:$PORTABLE_NX_CACHE_PORT"
  # Optional: debug, info (default), warn or error
  # PORTABLE_NX_CACHE_LOG_LEVEL: "debug"


.portable-nx-cache:
  before_script:
    # Download the pinned release and verify its checksum
    # (use linux_arm64 on ARM runners)
    - file="portable-nx-cache_${PORTABLE_NX_CACHE_VERSION}_linux_amd64"
    - base="https://github.com/salvozappa/portable-nx-cache/releases/download/${PORTABLE_NX_CACHE_VERSION}"
    - curl -fsSLO "$base/$file"
    - curl -fsSLO "$base/SHA256SUMS"
    - grep " ${file}\$" SHA256SUMS | sha256sum -c -
    - chmod +x "$file" && mv "$file" ./portable-nx-cache
    - ./portable-nx-cache > portable-nx-cache.log 2>&1 &
    # Wait for the cache service to be ready before continuing
    - sh -c "until curl --output /dev/null --silent --head --fail http://localhost:$PORTABLE_NX_CACHE_PORT/ready; do sleep 1; done"
  artifacts:
    paths:
      - portable-nx-cache.log
  cache:
    - key: portable-nx-cache
      paths:
        - .portable-nx-cache


#################################################
# Example of Nx command using the cache
#################################################

build:
  stage: build
  extends:
    - .portable-nx-cache
  rules:
    - if: $CI_PIPELINE_SOURCE == 'merge_request_event'
  script:
    # The cache URL and Token are now auto-injected from 'variables', so Nx will
    # use the Portable Nx Cache server locally
    - nx affected --base=$BASE_SHA --head=$HEAD_SHA --target=build
```

The `grep ... | sha256sum -c -` form also works with BusyBox `sha256sum` on Alpine images. To avoid the download in every job, you can also cache the binary, with a cache key that includes `PORTABLE_NX_CACHE_VERSION`.

Similar setups can be achieved in other CI/CD platforms such as GitHub Actions, Jenkins, etc.

#### Updating with Renovate

The `# renovate:` comment above `PORTABLE_NX_CACHE_VERSION` lets [Renovate](https://docs.renovatebot.com/) propose an update when a new version is released. Enable Renovate's preset for these comments in GitLab CI files:

```json
{
  "extends": ["customManagers:gitlabPipelineVersions"]
}
```

The preset reads files matching `**/*.gitlab-ci.{yml,yaml}`, which includes `.gitlab-ci.yml`, and needs the comment on the line directly above a variable whose name ends in `_VERSION`. For a CI file with another name, add a [regex custom manager](https://docs.renovatebot.com/modules/manager/regex/) with your own `managerFilePatterns`.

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
   - Each artifact is written to a temporary file (`.upload-*`) and then renamed, so a file under a hash's name is always complete. A write that fails leaves nothing behind; temporary files left by a crash are deleted at the next startup.
   - An in-memory index of the artifact files, built at startup, answers cache misses without disk access
   - Parallel uploads of one hash: one succeeds, the others get `409`. A `GET` for a hash whose upload is still in progress gets `404`.
   - One server process per cache directory: the bookkeeping for uploads in progress lives in memory, so two processes sharing a directory aren't supported
   - Old artifacts are deleted by [Cache Eviction](#cache-eviction)

## API Behavior

The server implements the Nx self-hosted remote cache API: `PUT /v1/cache/{hash}` stores an artifact and `GET /v1/cache/{hash}` returns it. Both need the header `Authorization: Bearer <token>`. `GET /ready` needs no token.

| Status | When | Body |
|---|---|---|
| `200` | `PUT`: artifact stored. `GET`: artifact found, with `Content-Type: application/octet-stream` and `Content-Length`. `/ready`: the cache directory is open. | |
| `400` | Invalid hash | `Invalid hash format` |
| `400` | `PUT` with an empty body | `Request body cannot be empty` |
| `400` | `PUT` whose body couldn't be read, usually because the client disconnected | `Failed to read request body` |
| `401` | Token missing, malformed or wrong | `Missing authentication token`, `Invalid authentication token format`, `Invalid authentication token` |
| `404` | `GET` for a hash that isn't stored, or whose upload is still in progress | `The record was not found` |
| `409` | `PUT` for a hash that is already stored or being uploaded | `Cannot override an existing record` |
| `413` | `PUT` larger than `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE`, rejected before reading the body when `Content-Length` says so | `Artifact size exceeds maximum allowed size` |
| `500` | Writing or reading the artifact file failed | `Failed to save artifact`, `Error reading cache` |
| `503` | The cache directory isn't open yet, or couldn't be opened (see the `failed to initialize cache` log line) | `Service not ready` |

Authentication is checked first, so a request without a valid token gets `401` whatever its hash.

**Hash format:** a hash is 8 to 128 hexadecimal characters (`0-9`, `a-f`, `A-F`), in a path of exactly `/v1/cache/{hash}` (one trailing slash is accepted). Nx's hashes are decimal digits, which are valid. Upper-case and lower-case hashes are both accepted and stored as given, so on a case-insensitive file system (the default on macOS and Windows) `ABCDEF12` and `abcdef12` are the same file. This doesn't happen with Nx's hashes.

## Project Structure

```
portable-nx-cache/
├── cmd/
│   └── nx-remote-cache/     # Application entry point
├── internal/
│   ├── cache/               # LRU cache, disk storage and eviction
│   ├── config/              # Environment-based configuration
│   └── server/              # HTTP server, authentication and logging
├── e2e/
│   ├── e2e_test.go          # End-to-end test suite
│   └── nx-workspace/        # End-to-end test fixtures
├── scripts/
│   ├── pre-commit.sh        # Pre-commit git hook
│   └── e2e.sh               # Runs the end-to-end test suite
├── .portable-nx-cache/      # Cached artifacts (gitignored)
├── CHANGELOG.md             # Changes per version
└── Makefile                 # Build automation
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines on how to contribute to this project, including the release process.
