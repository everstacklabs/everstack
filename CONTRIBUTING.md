# Contributing to Everstack

Thank you for your interest in contributing to Everstack! This document provides guidelines and instructions for contributing.

## Getting Started

1. Fork the repository
2. Clone your fork: `git clone https://github.com/YOUR_USERNAME/everstack.git`
3. Create a feature branch: `git checkout -b feature/my-feature`
4. Make your changes
5. Run tests: `go test ./...`
6. Commit and push: `git push origin feature/my-feature`
7. Open a Pull Request

## Development Setup

### Prerequisites

- Go 1.25+
- Node.js 20+ and pnpm 9+
- PostgreSQL 15+
- Docker (optional, for containerized development)

### Building

```bash
# Build the gateway binary
go build -o everstack ./cmd/main.go

# Build the admin UI
cd apps/admin && pnpm install && pnpm build

# Run with a config file
./everstack serve --config examples/gateway.yaml
```

### Running Tests

```bash
# Go tests
go test ./...

# Frontend tests
cd apps/admin && pnpm test
```

## Code Style

- Go: Follow standard Go conventions. Run `gofmt` and `go vet`.
- TypeScript: Follow the existing ESLint configuration.
- Keep changes focused and minimal.
- Write tests for new functionality.

## Pull Request Guidelines

- Keep PRs small and focused on a single change
- Include a clear description of what changed and why
- Ensure all tests pass
- Update documentation if needed

## Reporting Issues

Use GitHub Issues to report bugs or request features. Include:
- Steps to reproduce (for bugs)
- Expected vs actual behavior
- Environment details (OS, Go version, etc.)


