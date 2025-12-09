.PHONY: setup test build run clean

# Default target - run setup
setup:
	@echo "Setting up git hooks..."
	@mkdir -p .git/hooks
	@cp scripts/pre-commit .git/hooks/pre-commit
	@chmod +x .git/hooks/pre-commit
	@echo "✓ Git hooks installed"
	@echo ""
	@echo "Running go mod download..."
	@go mod download
	@echo "✓ Dependencies downloaded"
	@echo ""
	@echo "Setup complete! You're ready to develop."

test:
	@go test -v

build:
	@go build -o nx-cache-server

run:
	@./nx-cache-server

clean:
	@rm -f nx-cache-server
