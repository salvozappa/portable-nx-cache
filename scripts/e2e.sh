#!/bin/bash
set -e  # Exit on error

export CI=true
export PORTABLE_NX_CACHE_TOKEN=test-token
export PORTABLE_NX_CACHE_PORT=8080
export NX_SELF_HOSTED_REMOTE_CACHE_SERVER=http://localhost:8080
export NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN=test-token

# Cleanup function to stop the cache server
cleanup() {
    if [ -n "$SERVER_PID" ]; then
        echo "Stopping cache server (PID: $SERVER_PID)..."
        kill $SERVER_PID 2>/dev/null || true
        wait $SERVER_PID 2>/dev/null || true
    fi
}
trap cleanup EXIT

echo "Building cache server..."
make build

echo "Starting cache server..."
./bin/nx-cache-server &

SERVER_PID=$!
echo "Cache server started (PID: $SERVER_PID)"

echo "Waiting for server to be ready..."
sleep 2

# Run the Nx build with custom cache server
echo "Running Nx build in e2e/nx-workspace..."
cd e2e/nx-workspace
npx nx reset
npx nx run-many --target=build

echo ""
echo "E2E test completed successfully!"
