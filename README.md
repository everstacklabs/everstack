<div align="center">
  <a href="https://github.com/everstacklabs/everstack">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="static/dark.svg">
      <source media="(prefers-color-scheme: light)" srcset="static/light.svg">
      <img alt="Everstack Logo" src="static/dark.svg" width="35%">
    </picture>
  </a>
</div>

<div align="center">
  <h3>Open-source AI infrastructure for building, deploying, and managing production AI applications.</h3>
</div>


<br>



> [!NOTE]
> Start with the **[Docker Compose quickstart](./examples/docker-compose/DOCKER_COMPOSE_QUICKSTART.md)** for a local stack, or use [`examples/gateway_hybrid.yaml`](./examples/gateway_hybrid.yaml) as the full reference config.

---

## Architecture

Every AI platform team ends up building the same seven layers. Here's how Everstack handles each one and why it's designed the way it is:

### 1. Gateway — Unified Provider Routing

The gateway exposes an OpenAI-compatible API and routes inference traffic across 17+ providers through a single control plane. Your application makes one call; Everstack handles provider selection, failover, key rotation, rate limiting, and semantic caching.

```yaml
providers:
  - name: openai
    type: openai
    api_key: ${OPENAI_API_KEY}
  - name: anthropic
    type: anthropic
    api_key: ${ANTHROPIC_API_KEY}

models:
  - name: gpt-4o
    provider: openai
  - name: claude-sonnet
    provider: anthropic
```

Provider adapters are self-contained modules under [`internal/providers/`](./internal/providers/) — OpenAI, Anthropic, Google, Cohere, Ollama, Mistral, DeepSeek, and 10+ more. A config-driven model catalog ([`model-catalog/`](./model-catalog/)) decouples the model names your application uses from provider-specific identifiers. Your app calls `gpt-4o`; the catalog decides which provider and variant to route to.

### 2. Agent Runtime & Sandboxes — Build and Ship AI Agents

Everstack includes a full agent runtime for building and operating AI agents in production. Every agent task runs in an **isolated sandbox** — a remote environment with full shell access, filesystem, and network egress controls. The sandbox is the blast-radius boundary: agents get full permissions inside it, nothing outside.

**Agent capabilities:**

- **Lifecycle** — Create, configure, deploy, sleep, wake, and destroy agents via API or admin UI.
- **Sessions** — Persistent conversation history and state across interactions.
- **Spawn trees** — Agents spawn child agents for parallel subtasks, each in its own sandbox.
- **Deployments** — Turn any agent into a callable API endpoint with its own keys and triggers (webhooks, cron, events).
- **Channels** — Bind agents to messaging channels for Slack/Discord-style invocation.
- **Skills** — Reusable agent capabilities with guardrails and approval gates.

**Sandbox backends:**

- **Docker** — Local development and simple deployments.
- **Firecracker microVMs** — Production-grade isolation via lightweight VMs. Remote hosts managed by [`services/firecracker-agent`](./services/firecracker-agent/) over gRPC.
- **Kubernetes** — Pod-based sandboxes for orchestrated environments.

Sandboxes persist across agent follow-up messages, auto-recreate if they become unreachable, and support exec, file read/write, port exposure, browser sidecar, and cron scheduling.

### 3. Memory & Context — Vector Storage for Agents

Everstack has built-in vector memory for giving agents persistent, searchable context. Memory collections store documents with vector embeddings and support semantic search across multiple backends:

- **PgVector** — PostgreSQL-based, no extra infrastructure.
- **Qdrant** — Dedicated vector DB for high-performance workloads.
- **Pinecone** — Managed cloud vector service.
- **Weaviate** — Open-source vector search engine.

Embedding generation is built in. Agents access memory through the API or the agent runtime's native memory tools.

### 4. Workflows & MCP — Compose, Discover, Execute

**Studio** lets you build visual workflow pipelines as DAGs (directed acyclic graphs). Workflows compose agents, tools, and API calls into multi-step automations that can be triggered on demand, by schedule, or by events.

**MCP integration** implements the Model Context Protocol for tool discovery and federation. Register MCP servers, discover their tools, and call them from agents or the gateway — all through a unified interface.

**Functions** let you deploy serverless code in isolated containers, callable as agent tools or workflow steps.

### 5. Observability — Traces, Logs, Metrics, and Alerts

Observability is built into every layer, not bolted on. Everstack emits **OpenTelemetry-native telemetry** for gateway requests, agent sessions, provider calls, retries, streaming chunks, and sandbox execution.

- Tune tracing granularity from minimal (production) to detailed (debugging).
- Export through OTLP collectors or direct pipelines to ClickHouse.
- Built-in traces, logs, metrics, and alerts dashboards in the admin UI.

Detailed guides under [`docs/telemetry/`](./docs/telemetry/).


The platform ships its own identity and commerce layer — not a third-party integration:


The **control plane** manages multiple gateway instances across tenants — provisioning, config push, lifecycle management, and schema-per-tenant PostgreSQL isolation for cloud deployments.

### 7. Configuration & Admin UI — One Binary, One Dashboard

**Configuration** is layered so the same binary runs across local, staging, and production:

| Layer                               | Mechanism                | Example                                                          |
| ----------------------------------- | ------------------------ | ---------------------------------------------------------------- |
| **Environment variables** (highest) | `MF_` prefix             | `MF_SERVER_PORT=8089`                                            |
| **Config file**                     | YAML via `--config` flag | `gateway_hybrid.yaml`                                            |
| **Embedded defaults** (lowest)      | Shipped in binary        | [`cmd/config/gateway/defaults/`](./cmd/config/gateway/defaults/) |

**Admin UI** is embedded directly into the gateway binary. No separate frontend to deploy. The dashboard covers the full platform surface:


### 8. API Surface — Connect/gRPC with Generated Clients

All services communicate via **Connect RPC** (gRPC-compatible, also supports HTTP/1.1 and JSON). Proto definitions in [`proto/everstack/`](./proto/) — 63 proto files across 26 service domains — are the source of truth. `make core_api_dev` generates Go server stubs and TypeScript clients automatically. Multi-language SDKs available for Go, Node, and Python.

---

## Comparison


---

## Features


---

## Getting Started

- **[Docker Compose quickstart](./examples/docker-compose/DOCKER_COMPOSE_QUICKSTART.md)** — Fastest local setup
- **[`examples/gateway_hybrid.yaml`](./examples/gateway_hybrid.yaml)** — Full gateway config reference
- **[`CONTRIBUTING.md`](./CONTRIBUTING.md)** — Local development workflow
- **[`SECURITY.md`](./SECURITY.md)** — Vulnerability reporting

For local development:

```bash
pnpm install
make core_api_dev
air serve --config ./examples/gateway_hybrid.yaml
make core_apps
```

To build a local binary with the embedded admin UI:

```bash
make build-local
```


Apache 2.0
