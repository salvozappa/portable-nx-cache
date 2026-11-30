# Changelog

All notable changes to this project are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-11-30

### Added

- Cache eviction: at startup, delete artifacts uploaded more than `PORTABLE_NX_CACHE_MAX_AGE_DAYS` days ago
  (default 7), then the oldest artifacts until the total is within `PORTABLE_NX_CACHE_MAX_DISK_SIZE`
  (default `500MB`). The size cap is also enforced after every upload. Artifacts are ordered by upload time
  (the file's modification time); reads don't change the order.
- Structured logging with `log/slog` (`key=value` lines on standard error) and levels, set with
  `PORTABLE_NX_CACHE_LOG_LEVEL` (`debug`, `info`, `warn` or `error`; default `info`). Tokens are never logged.
- `-version` flag, which prints the version and exits without needing a token. The startup log line includes
  the version.
- Releases: pushing a `vX.Y.Z` tag publishes a GitHub Release with binaries for `linux/amd64`, `linux/arm64`,
  `darwin/amd64`, `darwin/arm64` and `windows/amd64`, a `SHA256SUMS` file, and the notes from this file.
- `Content-Length` header on cache downloads.
- End-to-end test suite in Go (`make e2e`), covering Nx round trips, parallel uploads, size limits, invalid
  input, authentication, restarts after graceful and abrupt exits, and eviction.

### Fixed

- A failed or interrupted write no longer leaves a truncated artifact that is served from then on:
  artifacts are written to a temporary file and renamed. Temporary files left by a crash are deleted at
  startup.
- Parallel uploads of the same hash: one succeeds and the others get `409`, instead of all writing
  the same file. A download of a hash whose upload is in progress gets `404`.
- Invalid hashes get `400 Invalid hash format` instead of being stored under any name. A valid hash is 8 to
  128 hexadecimal characters, and the path must be exactly `/v1/cache/{hash}`. On Windows, a hash containing
  an escaped backslash (`%5C`) could point outside the cache directory; it is now rejected.
- Empty uploads get `400` instead of being stored.
- Upload read errors other than the size limit get `400` instead of `413`.
- Cache requests get `503 Service not ready` when the cache directory couldn't be opened, instead of being
  served.

### Changed

- **Possibly breaking:** `PORTABLE_NX_CACHE_MAX_DISK_SIZE` must be at least
  `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE`, or the server doesn't start. If you set
  `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE` above `500MB`, also set `PORTABLE_NX_CACHE_MAX_DISK_SIZE`.
- Existing cache directories are trimmed by the new eviction defaults at the first startup: artifacts older
  than 7 days, and the oldest artifacts beyond `500MB`, are deleted. Set `PORTABLE_NX_CACHE_MAX_AGE_DAYS` and
  `PORTABLE_NX_CACHE_MAX_DISK_SIZE` to keep more.
- The log format changed from free text to `key=value` lines.
- `make build` writes `bin/portable-nx-cache` instead of `bin/nx-cache-server`.
- Uploads whose `Content-Length` is above `PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE` get `413` before the body
  is read.
- Checking whether an artifact exists no longer reads the artifact, and cache misses no longer touch the
  disk.
- The README's GitLab CI example downloads a pinned release and verifies its checksum, and shows how to
  keep the version up to date with Renovate.
- The end-to-end fixture workspace uses Nx 22.7.12 (was 22.2.6). CI runs the unit tests on Linux, macOS
  and Windows.

[Unreleased]: https://github.com/salvozappa/portable-nx-cache/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/salvozappa/portable-nx-cache/releases/tag/v0.1.0
