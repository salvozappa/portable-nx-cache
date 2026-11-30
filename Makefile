.PHONY: setup test build run clean e2e

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# Default target - run setup
setup:
	@echo "Setting up git hooks..."
	@mkdir -p .git/hooks
	@cp scripts/pre-commit.sh .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@echo "✓ Git hooks installed"
	@echo ""
	@echo "Setup complete! You're ready to develop."

test:
	@go test -v ./...

build:
	@mkdir -p bin
	@CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/portable-nx-cache ./cmd/nx-remote-cache

run:
	@./bin/portable-nx-cache

e2e:
	@./scripts/e2e.sh

clean:
	@rm -rf bin
