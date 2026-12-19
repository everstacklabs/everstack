<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/everstack-app-cover-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="./assets/everstack-app-cover.png">
    <img src="./assets/everstack-app-cover.png" width="100%" alt="Everstack Community Edition — Stop stitching your AI stack together.">
  </picture>
</h1>

<p align="center">
  <strong><a href="#quickstart">Quickstart</a></strong> ·
  <a href="#sandboxes">Sandboxes</a> ·
  <a href="#model-gateway">Gateway</a> ·
  <a href="#traces">Traces</a> ·
  <a href="https://docs.everstack.ai/">Docs</a> ·
  <a href="https://github.com/everstacklabs/everstack/releases/latest">Latest release</a>
</p>

**Everstack** is an open-source platform for running AI applications on your
own infrastructure. One Go server gives you an OpenAI-compatible gateway, an
agent runtime and a dashboard where you can test workflows, run code in
sandboxes and trace requests.

## Quickstart

**Try a workflow without a model key.** You need Docker with Compose v2,
about 6 GB of memory for the first build and port `8089` free.

```bash
git clone https://github.com/everstacklabs/everstack.git
cd everstack
docker compose -f examples/quickstart/compose.yaml up -d --build
curl --fail --retry 30 --retry-delay 2 --retry-all-errors \
  http://localhost:8089/debug/healthz
```

Open [localhost:8089](http://localhost:8089) and register the first account.
It becomes the instance owner. This setup runs Everstack and PostgreSQL with
example secrets over plain HTTP. Keep it on your machine.

1. In **Agents → Studio**, choose **New workflow → Triage a ticket**.
2. Once the draft saves, select **Test example** (**Test** on smaller screens).
3. In **Tests**, click **Run case**. All three checks should pass.

The ticket reads “My invoice has two charges.” Studio uses a pinned answer for
the classification step and runs the rest of the workflow. The result is
`billing · Duplicate charge`. Open **Case outputs** to inspect each step.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/studio-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="./assets/readme/studio.png">
  <img src="./assets/readme/studio.png" width="100%" alt="Studio shows the ticket workflow from Start to Response, with all three checks passing and the result billing · Duplicate charge.">
</picture>

[Testing workflows](https://docs.everstack.ai/getting-started/studio/testing/) ·
[Stop the stack](./examples/quickstart/README.md#stop) ·
[Troubleshooting](./examples/quickstart/README.md#troubleshooting)

## Sandboxes

Give an agent an isolated workspace for code, files and shell commands. In **Projects**
you can save a version, run its tests in isolation and review a coding
agent's proposed changes before accepting them.

Try routing the same ticket in Python. The [two-file example](./examples/quickstart/sandbox/)
uses only the standard library and checks four tickets.

```bash
python3 -B examples/quickstart/sandbox/test.py
```

You should see `All 4 tickets routed correctly.` In **Sandboxes → Projects**,
create a **Python 3** project. Choose **Import files**, select `triage.py` and
`test.py` together, set `test.py` as the test entry and save.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/sandboxes-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="./assets/readme/sandboxes.png">
  <img src="./assets/readme/sandboxes.png" width="100%" alt="A saved Python sandbox project showing triage.py beside the Tests only panel, ready to run python3 -B test.py.">
</picture>

The quickstart lets you save projects. **Running them needs a sandbox backend.**
With one configured, **Tests only → Run tests** runs the saved version in a
fresh offline sandbox without a model call. **Coding agent** sends your
instructions and project content to the model you choose.

[Project walkthrough](./examples/quickstart/README.md#sandboxes) ·
[Sandbox projects](https://docs.everstack.ai/sandboxes/projects/) ·
[Docker, Kubernetes and Firecracker backends](./internal/sandbox/)

## Model gateway

Connect a model under **Gateway → Providers**. Then create an Everstack key
under **Gateway → API keys**. Your application uses this key while the
provider credential stays in Everstack.

Set `EVERSTACK_API_KEY` in your shell. Choose a model from `GET /v1/models`
and substitute its ID below. Calls using your provider credentials are billed
by that provider.

```bash
curl --fail-with-body http://localhost:8089/v1/chat/completions \
  -H "Authorization: Bearer $EVERSTACK_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "gpt-4o-mini",
    "messages": [{
      "role": "user",
      "content": "My invoice has two charges. Choose billing, access or help."
    }]
  }'
```

For an existing OpenAI client, set the base URL to `http://localhost:8089/v1`
and pass the Everstack key as its API key.

[Connect a model](./examples/quickstart/README.md#connect-a-model) ·
[Routing and fallback](https://docs.everstack.ai/getting-started/gateway/overview/) ·
[Model catalog](./model-catalog/)

## Traces

In this sample request, the model spent **864 ms** classifying the ticket.
The entire request took **1.17 s**. Open **Observability → Traces** and select
a span to inspect its messages, token usage and estimated cost.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/traces-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="./assets/readme/traces.png">
  <img src="./assets/readme/traces.png" width="100%" alt="The five-span waterfall for a sample support ticket. Classify ticket accounts for 864 ms, and the output routes the duplicate charge to billing.">
</picture>

This example uses synthetic OpenTelemetry data. The quickstart leaves trace
storage off. [Add ClickHouse](./examples/quickstart/README.md#adding-tracing)
and send OTLP/HTTP traces to `/api/public/otel/v1/traces` to see your own
requests.

## Community Edition

| What you want to do | Documentation | Source |
| --- | --- | --- |
| Route model calls and switch providers | [Gateway](https://docs.everstack.ai/getting-started/gateway/overview/) | [Provider adapters](./internal/providers/) |
| Run agents with sessions, tools and approvals | [Agents](https://docs.everstack.ai/getting-started/agents/overview/) | [Runtime](./internal/agents/) |
| Compose and test multi-step workflows | [Studio](https://docs.everstack.ai/getting-started/studio/overview/) | [Workflow engine](./internal/workflows/) |
| Run code in an isolated workspace | [Sandboxes](https://docs.everstack.ai/sandboxes/) | [Backends](./internal/sandbox/) |
| Connect external tools and retrieve context | [MCP](https://docs.everstack.ai/getting-started/mcp/overview/) · [Memory](https://docs.everstack.ai/getting-started/memory/overview/) | [MCP](./internal/mcp/) · [Memory](./internal/memory/) |
| Investigate requests and evaluate results | [Observability](https://docs.everstack.ai/getting-started/observability/overview/) · [Evaluations](https://docs.everstack.ai/getting-started/evaluations/overview/) | [Telemetry](./internal/telemetry/) |

## Build from source

For the server, use Go 1.25 or later. For the embedded dashboard, add
Node.js 20+ and pnpm 10.5.2. See the [development setup](./CONTRIBUTING.md#development-requirements)
for dependencies and code generation.

```bash
make build        # Server at ./everstack
make build-local  # Server with the dashboard at ./dist/everstack
make test         # Community Edition Go tests
make validate     # Public repository checks and builds
```

For the [`evs` CLI](https://docs.everstack.ai/cli/), run
`brew install everstacklabs/tap/evs` or download a
[release binary](https://github.com/everstacklabs/everstack/releases/latest).

[Dashboard](./apps/admin/) · [CLI](./cmd/) · [API definitions](./proto/everstack/) ·
[SDKs](./packages/sdks/) · [Examples](./examples/)

## Community

Ask a question in [Discussions](https://github.com/everstacklabs/everstack/discussions),
[report a bug](https://github.com/everstacklabs/everstack/issues), or pick a
project from the [roadmap](./ROADMAP.md). See [Contributing](./CONTRIBUTING.md)
and the [code of conduct](./CODE_OF_CONDUCT.md) before opening a pull request.

The [commit history](https://github.com/everstacklabs/everstack/commits/master/)
includes public contributions and reviewed Community Edition updates.
[How synchronization works](./GOVERNANCE.md#repository-synchronization) ·
[Releases](https://github.com/everstacklabs/everstack/releases) ·
[Support](./SUPPORT.md)

## Security

[Report vulnerabilities privately](./SECURITY.md). Keep credentials, customer
data and private traces out of issues, logs and screenshots.

## Licence

Everstack Community Edition is available under the [Apache License 2.0](./LICENSE).
Third-party components retain their own licences. See [NOTICE](./NOTICE).
Everstack Cloud and Enterprise are separate commercial offerings. See
[Edition differences](./EDITIONS.md) and [licensing terms](./LICENSING.md).
