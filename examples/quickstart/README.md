# Run Everstack locally

The quickstart builds Community Edition from source and starts two containers.
The Everstack server includes the gateway, API and dashboard. PostgreSQL 16 with
pgvector stores accounts, workflows and projects. The server applies database
migrations when it starts.

You need Docker with Compose v2, about 6 GB of memory for the first build and
port `8089` available on `127.0.0.1`. The first build can take several minutes.

> [!IMPORTANT]
> Use this setup on your own machine only. It uses plain HTTP and example
> secrets. Keep the port bound to loopback. The first person to register owns
> the instance.

## Start

Run these commands from the repository root.

```bash
docker compose -f examples/quickstart/compose.yaml up -d --build
curl --fail --retry 30 --retry-delay 2 --retry-all-errors \
  http://localhost:8089/debug/healthz
```

Open [localhost:8089](http://localhost:8089) and create an account.
You can try Studio and save a sandbox project before you connect a model.

## Test a workflow

1. Open **Agents → Studio → New workflow** and choose **Triage a ticket**.
2. Once the draft is saved, select **Test example** (**Test** on smaller screens).
3. In **Tests**, run the **Invoice question** case with **Run case**.

The example pins a response on **Classify ticket**. Look for **Passed**, three
green checks and `billing · Duplicate charge`. Open **Case outputs** to see how
**Prepare handoff** turns the classification into a queue and subject.

Run the example when you first open it. If you reopen a saved graph without
the example's pin, start a new example to repeat the test without a provider.

## Sandboxes

Try the [ticket router](./sandbox/) locally with Python 3.
It uses only the standard library.

```bash
python3 -B examples/quickstart/sandbox/test.py
```

Expect `All 4 tickets routed correctly.` To save the same files in Everstack,
use the dashboard on a desktop.

1. Open **Sandboxes → Projects → New project**. On narrower screens, look for
   the folder icon labelled **Coding projects**.
2. Name the project and select **Python 3**. Before editing the starter, choose
   **Import files** and select [`triage.py`](./sandbox/triage.py) and
   [`test.py`](./sandbox/test.py) together from `examples/quickstart/sandbox/`.
3. Check that **Test entry** is `test.py` and choose **Save project**.
4. With a sandbox backend configured, choose **Tests only → Run tests**.
   Everstack runs the saved version in a fresh offline sandbox without a model
   call. You can review the result under **Tasks**.

The quickstart can store and version projects. It leaves sandbox execution and
isolated functions off. The Docker backend needs a Docker daemon and a guest
image. Keep the host Docker socket out of the quickstart. The default guest
images are built separately using the
[Dockerfiles in this repository](../../internal/sandbox/docker/).

**Coding agent** shares project content and your instructions with the selected
model. Use sample files without credentials or customer data. Review proposed
changes before accepting a new version. See [Sandbox projects](https://docs.everstack.ai/sandboxes/projects/).

## Connect a model

Under **Gateway → Providers**, connect a provider and enable a model. Create a
separate key under **Gateway → API keys** for your application. Store this
Everstack key in the `EVERSTACK_API_KEY` environment variable. Keep the provider
credential in the dashboard.

```bash
curl --fail-with-body http://localhost:8089/v1/models \
  -H "Authorization: Bearer $EVERSTACK_API_KEY"
```

Set `EVERSTACK_MODEL` in your shell to an `id` from the response. If the
list is empty, enable a model under **Gateway → Providers** first.

```bash
curl --fail-with-body http://localhost:8089/v1/chat/completions \
  -H "Authorization: Bearer $EVERSTACK_API_KEY" \
  -H 'Content-Type: application/json' \
  --data-binary @- <<JSON
{
  "model": "$EVERSTACK_MODEL",
  "messages": [{
    "role": "user",
    "content": "My invoice has two charges. Choose billing, access or help."
  }]
}
JSON
```

OpenAI-compatible clients can use `http://localhost:8089/v1` as the base URL
and the Everstack key as the API key. The gateway also accepts that key in
`x-evs-api-key`. With your own provider credentials, the provider bills
inference directly.

## Adding tracing

The quickstart uses PostgreSQL alone, an in-memory cache and
`EVS_TELEMETRY_ENABLED=false`. It does not start Redis or ClickHouse. Traces
and logs need ClickHouse, so the dashboard has no stored traces by default.

To ingest traces from an application, start a ClickHouse server reachable from
the gateway. Configure the `everstack` service for hybrid mode and supply a DSN
for your server. Replace the example values and keep credentials out of source
control.

```yaml
environment:
  EVS_DATABASE_MODE: hybrid
  EVS_CLICKHOUSE_DSN: clickhouse://USER:PASSWORD@clickhouse:9000/everstack
```

Restart the gateway so it can create its ClickHouse tables. Send OTLP/HTTP
traces to `http://localhost:8089/api/public/otel/v1/traces` with an
`Authorization: Bearer <Everstack API key>` header. Open **Observability → Traces**
to inspect the span waterfall. Send synthetic data while testing.

Collecting the gateway's own telemetry takes additional setup. The
[collector configuration](../../build/otel-collector-config.yaml) is a
reference. The quickstart does not configure or test that pipeline.

## Stop

```bash
docker compose -f examples/quickstart/compose.yaml down
```

This preserves the local volumes. Adding `--volumes` deletes the local
database and Everstack data.

## Troubleshooting

```bash
docker compose -f examples/quickstart/compose.yaml ps
docker compose -f examples/quickstart/compose.yaml logs -f everstack
```

- If the health check cannot connect, check for a port conflict or a failed build.
- If `GET /v1/models` returns an empty list or chat returns `404`, confirm that
  you connected a provider and selected a model it serves.
- If a project saves but cannot run, check the [sandbox requirements](#sandboxes).

## Before you run it anywhere else

Replace the example database password and API key hash secret. Keep
authentication enabled, use TLS and managed secrets, and set up backups
before exposing the service to a network.
