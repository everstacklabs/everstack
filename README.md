# Everstack

Everstack is an open-source AI gateway and agent platform. It provides a unified API layer for routing, observing, and managing LLM traffic across multiple providers — with built-in support for agents, guardrails, semantic caching, and observability.

## Features

- **Unified LLM Gateway** — Single API endpoint supporting OpenAI, Anthropic, Google, Mistral, Cohere, and more
- **AI Agents** — Build, deploy, and manage autonomous agents with tool use and memory
- **Guardrails** — Content filtering, PII detection, and custom policy enforcement
- **Semantic Caching** — Reduce latency and cost with embedding-based response caching
- **Observability** — OpenTelemetry-native tracing, metrics, and logging for all LLM calls
- **Model Routing** — Load balancing, fallbacks, and A/B testing across providers
- **Rate Limiting** — Per-key and per-model rate limiting with configurable policies
- **Admin UI** — Built-in web dashboard for configuration and monitoring
- **Self-Hosted Auth** — Built-in authentication with API keys and JWT tokens

## Quick Start

### Using Docker Compose

```bash
git clone https://github.com/everstacklabs/everstack.git
cd everstack
docker compose -f examples/docker-compose/docker-compose.yml up
```

### Building from Source

**Prerequisites:** Go 1.25+, Node.js 20+, pnpm 9+, PostgreSQL 15+

```bash
# Build the binary
go build -o everstack ./cmd/main.go

# Build the admin UI
cd apps/admin && pnpm install && pnpm build && cd ../..

# Run with a config file
./everstack serve --config examples/config/gateway.yaml
```

### Configuration

Everstack uses YAML configuration files. See the [`examples/`](./examples/) directory for sample configurations:

- `examples/config/` — Gateway configuration examples
- `examples/docker-compose/` — Docker Compose setups
- `examples/docker-compose-with-otel/` — Docker Compose with OpenTelemetry

```yaml
# Minimal gateway configuration
server:
  port: 8080

providers:
  - name: openai
    type: openai
    api_key: ${OPENAI_API_KEY}

models:
  - name: gpt-4
    provider: openai
```

## Architecture

```
everstack
├── cmd/              # CLI commands (serve, migrate, version)
├── internal/         # Core packages (gateway, agents, auth, observability)
├── apps/admin/       # Admin dashboard (React/TypeScript)
├── apps/docs/        # Documentation site
├── packages/         # Shared TypeScript packages (@everstack/*)
├── pkg/              # Public Go packages
├── proto/            # Protobuf/ConnectRPC definitions
├── model-catalog/    # Provider and model definitions
├── examples/         # Example configurations and Docker Compose files
└── build/            # Dockerfiles
```

## Development

```bash
# Run Go tests
go test ./...

# Run frontend tests
cd apps/admin && pnpm test

# Lint
gofmt -l . && go vet ./...
```

See [CONTRIBUTING.md](./CONTRIBUTING.md) for detailed development setup and guidelines.

## Documentation

- [Configuration Guide](./apps/docs/) — Detailed configuration reference
- [API Reference](./proto/) — Protobuf/ConnectRPC API definitions
- [Examples](./examples/) — Sample configurations and deployment setups

## Security

See [SECURITY.md](./SECURITY.md) for our security policy and how to report vulnerabilities.



## Community

- [GitHub Issues](https://github.com/everstacklabs/everstack/issues) — Bug reports and feature requests
- [GitHub Discussions](https://github.com/everstacklabs/everstack/discussions) — Questions and community discussion
