# Contributing to Portable Nx Cache

Thank you for your interest in contributing to Portable Nx Cache.

This project is provided "as is". I'm unlikely to implement feature requests, but you're welcome to submit comprehensive pull requests as feature suggestions. Be aware that features may not be accepted. If your needs diverge from the project direction, feel free to fork.

## Getting Started

Follow the setup, build, and test instructions in the [README](README.md)

## Development Workflow

1. Create a feature branch (see [Branch Naming](#branch-naming) below)
2. Make your changes
3. Run tests and E2E tests (see [README](README.md#development))
4. Commit your changes (pre-commit hooks will run build&test)
5. Push and create a pull request

## Zero-Dependency Philosophy

This project maintains a strict zero-dependency policy, using only Go's standard library.

**Why?**
- Minimal attack surface and supply chain risk
- Simplified deployment and distribution
- Faster builds and startup times
- Long-term maintainability

When proposing changes, ensure no external dependencies are introduced.

## Code Standards

- **Formatting**: Enforced via `gofmt` (automatic through pre-commit hook)
- **Static Analysis**: All code must pass `go vet`
- **Documentation**: Add godoc comments for all exported types and functions
- **Error Handling**: Wrap errors with context using `fmt.Errorf`
- **Testing**: Add tests for all new functionality; use table-driven tests and `t.TempDir()` for file system tests

## Submitting Changes

### Branch Naming

Use descriptive branch names with prefixes:
- `feature/` - New features
- `fix/` - Bug fixes
- `docs/` - Documentation updates
- `refactor/` - Code refactoring
- `test/` - Test additions/improvements

### Commit Messages

Write clear, descriptive commit messages in the imperative mood:

```
Add cache statistics endpoint
Fix race condition in LRU eviction
Update README with configuration examples
```

For commits that fix issues:
```
Fix concurrent write race in LRU cache

Added mutex protection for concurrent Put operations.
Fixes #42
```

### Pull Request Process

1. Ensure all tests pass (see [README](README.md#development))
2. Update documentation if needed, and add an entry under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md)
3. Create a pull request with a clear description:
   - What problem does this solve?
   - How does it solve it?
   - Any breaking changes?
   - Testing performed

## Releasing

Releases are built and published by `.github/workflows/release.yml` when a version tag is pushed.

1. In `CHANGELOG.md`, move the `[Unreleased]` entries to a new `## [X.Y.Z] - YYYY-MM-DD` section, and merge that change.
2. Tag the merge commit and push the tag:
   ```bash
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
3. Check the release page: one binary per platform, `SHA256SUMS`, and the notes from the changelog.

The workflow fails if `CHANGELOG.md` has no section for the version. A tag with a suffix, such as `v0.1.0-rc.1`, is published as a pre-release and needs a matching `## [0.1.0-rc.1]` section.

## Getting Help

- Open an issue for bugs or feature requests
- Ask questions in pull requests
