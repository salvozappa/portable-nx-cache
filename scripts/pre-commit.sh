#!/bin/bash
# Pre-commit hook for portable-nx-cache
# Runs go mod tidy, gofmt, go vet, and go test before allowing commit

set -e

echo "Running pre-commit checks..."

# --- 1. Run go mod tidy ---
echo "1. Running go mod tidy..."
go mod tidy

# Check which dependency files were modified and stage only those that exist
MODIFIED_DEPS=""
if [ -f "go.mod" ] && ! git diff --exit-code go.mod > /dev/null 2>&1; then
    MODIFIED_DEPS="go.mod"
fi
if [ -f "go.sum" ] && ! git diff --exit-code go.sum > /dev/null 2>&1; then
    MODIFIED_DEPS="$MODIFIED_DEPS go.sum"
fi

if [ -n "$MODIFIED_DEPS" ]; then
    echo "⚠ go mod tidy modified dependency files - automatically staging changes"
    git add $MODIFIED_DEPS
    echo "✓ go mod tidy passed (files staged)"
else
    echo "✓ go mod tidy passed"
fi

# --- 2. Run gofmt ---
echo "2. Running gofmt..."

# Capture the list of files that gofmt modifies
# -l lists files, -w writes changes
FORMATTED_FILES=$(gofmt -l -w .)

if [ -n "$FORMATTED_FILES" ]; then
    echo "⚠ gofmt formatted the following files - automatically staging changes:"
    echo "$FORMATTED_FILES"

    # Only stage the files that were actually formatted
    # This prevents accidentally staging other work-in-progress files
    echo "$FORMATTED_FILES" | xargs git add

    echo "✓ gofmt passed (files staged)"
else
    echo "✓ gofmt passed"
fi

# --- 3. Run go vet ---
echo "3. Running go vet..."
if ! go vet ./...; then
    echo "Error: go vet found issues"
    exit 1
fi
echo "✓ go vet passed"

# --- 4. Run tests ---
echo "4. Running tests..."
if ! go test -v ./...; then
    echo "Error: Tests failed"
    exit 1
fi
echo "✓ All tests passed"

echo ""
echo "All pre-commit checks passed! ✓"
