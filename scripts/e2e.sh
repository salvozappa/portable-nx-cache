#!/usr/bin/env bash
# Runs the end-to-end test suite in e2e/e2e_test.go.
#
# Installs the Nx fixture's dependencies if they are missing, then runs the
# Go tests, which build the server, start it and run Nx against it.
#
# Environment variables read by the tests:
#   E2E_SKIP_NX=1     skip the Nx tests (no npm install needed)
#   E2E_SERVER_BIN    test this server binary instead of building one
#   E2E_LOG_DIR       keep each test's server log in $E2E_LOG_DIR/<TestName>/
set -euo pipefail

cd "$(dirname "$0")/.."

if [ "${E2E_SKIP_NX:-}" != "1" ] && [ ! -d e2e/nx-workspace/node_modules ]; then
    echo "Installing e2e/nx-workspace dependencies..."
    npm ci --prefix e2e/nx-workspace
fi

exec go test -tags e2e -count=1 -timeout 15m -v ./e2e/ "$@"
