.PHONY: setup test build run clean

# Default target - run setup
setup:
	@echo "Setting up git hooks..."
	@mkdir -p .git/hooks
	@cp scripts/pre-commit.sh .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@echo "✓ Git hooks installed"
	@echo ""
	@echo "Running go mod download..."
	@go mod download
	@echo "✓ Dependencies downloaded"
	@echo ""
	@echo "Setup complete! You're ready to develop."

test:
	@go test -v ./...

build:
	@mkdir -p bin
	@go build -o bin/nx-cache-server ./cmd/nx-remote-cache

run:
	@./bin/nx-cache-server

clean:
	@rm -rf bin
