#!/bin/bash
set -e  # Exit on error

export CI=true
export PORTABLE_NX_CACHE_TOKEN=test-token
export PORTABLE_NX_CACHE_PORT=8080
export NX_SELF_HOSTED_REMOTE_CACHE_SERVER=http://localhost:8080
export NX_SELF_HOSTED_REMOTE_CACHE_ACCESS_TOKEN=test-token
export PORTABLE_NX_CACHE_DIR=/tmp/portable-nx-cache-e2e

cleanup() {
    # Stop the cache server
    if [ -n "$SERVER_PID" ]; then
        echo "Stopping cache server (PID: $SERVER_PID)..."
        kill $SERVER_PID 2>/dev/null || true
        wait $SERVER_PID 2>/dev/null || true
    fi
    # Clean up cache directory
    rm -rf "$PORTABLE_NX_CACHE_DIR"
}
trap cleanup EXIT

# Clean cache directory before starting
echo "Cleaning cache directory..."
rm -rf "$PORTABLE_NX_CACHE_DIR"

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

# First run - should NOT use cache (cache is empty)
echo ""
echo "===== First build (no cache expected) ====="
npx nx reset
BUILD_OUTPUT_1=$(npx nx run-many --target=build 2>&1)
echo "$BUILD_OUTPUT_1"

if echo "$BUILD_OUTPUT_1" | grep -q "Nx read the output from the cache"; then
    echo ""
    echo "ERROR: First build unexpectedly used cache"
    exit 1
fi
echo ""
echo "OK: First build completed without cache (as expected)"

# Second run - should use cache
echo ""
echo "===== Second build (cache expected) ====="
npx nx reset
BUILD_OUTPUT_2=$(npx nx run-many --target=build 2>&1)
echo "$BUILD_OUTPUT_2"

if ! echo "$BUILD_OUTPUT_2" | grep -q "Nx read the output from the cache"; then
    echo ""
    echo "ERROR: Second build did not use cache"
    exit 1
fi
echo ""
echo "OK: Second build used cache successfully"

echo ""
echo "===== E2E test completed successfully! ====="
