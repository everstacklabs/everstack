# Everstack Python SDK

The official Python SDK for the [Everstack](https://everstack.ai) AI platform.
Requires Python 3.9 or later. Uses HTTP with httpx and Pydantic v2 response models.

## Installation

```bash
pip install everstack
```

## Configuration

Set your gateway instance URL and API key before running the examples:

```bash
export EVERSTACK_BASE_URL="https://<instance>.<region>.everstack.ai"
export EVERSTACK_API_KEY="your-api-key"
```

```python
from everstack import Everstack

client = Everstack()  # Reads the environment variables above.
# Or pass explicit values, with api_key as the first positional argument:
client.close()
client = Everstack("your-api-key", base_url="http://localhost:8089")
client.close()
```

Both `Everstack` and `AsyncEverstack` resolve `base_url` in this order:
explicit `base_url`, `EVERSTACK_BASE_URL`, then `EVERSTACK_GATEWAY_URL`.
Trailing slashes and one trailing `/openai/v1` or `/v1` are removed.
There is no default gateway URL. Without a configured URL, construction raises
`ValueError` with this message:

```text
everstack: no base URL configured. Pass base_url or set EVERSTACK_BASE_URL to your gateway URL, e.g. https://<instance>.<region>.everstack.ai
```

The API key resolves from the explicit `api_key` or `EVERSTACK_API_KEY` and is
sent as `x-evs-api-key`. An empty key is allowed, for example when using
`Everstack(base_url="https://example.test", access_token="user-access-token")`
for OpenAI Agents. `access_token` adds an Authorization Bearer header.
Optional constructor settings are `provider`, `org_id`, `user_id`, `headers`,
and `timeout` (seconds, default 60). Use `with` or `async with`, or call
`close()` (await it for the async client), to release HTTP connections.

## Synchronous chat

```python
from everstack import Everstack

with Everstack() as client:
    response = client.chat.completions.create(
        model="gpt-5.5",
        messages=[{"role": "user", "content": "Hello!"}],
    )
    print(response.choices[0].message.content)

    for chunk in client.chat.completions.create(
        model="gpt-5.5",
        messages=[{"role": "user", "content": "Tell me a short joke"}],
        stream=True,
    ):
        for choice in chunk.choices:
            print(choice.delta.content or "", end="", flush=True)
```

Chat calls use `/openai/v1/chat/completions`. Streaming accepts SSE or JSON
lines. If the gateway returns a single completion when SSE is disabled, the
SDK yields it as one `ChatCompletionChunk`.

## Asynchronous chat

```python
import asyncio
from everstack import AsyncEverstack

async def main():
    async with AsyncEverstack() as client:
        response = await client.chat.completions.create(
            model="gpt-5.5",
            messages=[{"role": "user", "content": "Hello!"}],
        )
        print(response.choices[0].message.content)

        stream = await client.chat.completions.create(
            model="gpt-5.5",
            messages=[{"role": "user", "content": "Tell me a short joke"}],
            stream=True,
        )
        async for chunk in stream:
            for choice in chunk.choices:
                print(choice.delta.content or "", end="", flush=True)

asyncio.run(main())
```

## Embeddings and models

```python
from everstack import Everstack

with Everstack() as client:
    embeddings = client.embeddings.create(
        model="text-embedding-3-small", input="Hello world",
    )
    print(embeddings.data[0].embedding)
    models = client.models.list()
    for model in models.data:
        print(model.id, model.owned_by)
```

These calls use `/openai/v1/embeddings` and `/openai/v1/models` and return
`EmbeddingsResponse` and `ModelsListResponse`. Access fields as attributes,
or use `.model_dump()` for a dictionary. With `AsyncEverstack`, await
`client.embeddings.create(...)` and `client.models.list()`.

## Responses

```python
from everstack import Everstack

with Everstack() as client:
    response = client.responses.create(
        model="gpt-5.5",
        input=[{"role": "user", "content": "Hello!"}],
    )
    print(response.id, response.status)
    for item in response.output:
        print(item.content)
```

Non-streaming creation uses `/v1/responses` and returns a `ResponseObject`
from the final snapshot in the gateway's NDJSON response. A single JSON object
also works. Errors in any frame raise `APIError`, and an empty stream raises
`APIError("empty response stream", status_code=200)`.
`responses.get(response_id)`, `cancel(response_id)`, `delete(response_id)` and
`list(limit=10)` are also available. Await the same calls on `AsyncEverstack`.
For async streaming, await `client.responses.create(..., stream=True)` and
iterate the returned stream with `async for`.

## Memory

```python
from everstack import Everstack

with Everstack() as client:
    collection = client.memory.collections.create(
        name="product-docs",
        description="Product documentation",
    )
    added = client.memory.collections.add_documents(
        "product-docs",
        documents=[
            {
                "content": "Everstack routes requests across model providers.",
                "metadata": {"section": "gateway"},
                "source": "overview.md",
            }
        ],
    )
    matches = client.memory.collections.query(
        "product-docs",
        query="How are model requests routed?",
        top_k=5,
    )
    print(collection["name"], added["document_ids"], matches["results"])
    client.memory.collections.delete("product-docs")
```

Memory calls use `/v1/memory/collections` and return plain dictionaries.
With `AsyncEverstack`, use the same resource and method names with `await`.

## Identity, channels, and issues

`client.identity.whoami()` returns the authenticated user and organization.
`client.channels` provides `create`, `get`, `update`, `delete`, `list`, `test`,
`list_statuses`, `list_sessions`, and `list_platform_channels`. `client.issues`
provides `list`, `get`, and `update_status`. The same resources and method names
are available on `AsyncEverstack` and are awaitable.

## Agent sandbox files and processes

`client.agents.sandboxes.fs` provides `list`, `upload`, `download`, `mkdir`,
`delete`, `move`, and `set_permissions`. Upload accepts `bytes` or `str`, and
download returns `bytes`. `client.agents.sandboxes.process` provides
`create_session`, `list_sessions`, `delete_session`, `execute_session_command`,
`get_command_status`, and `get_command_logs`. Every sync agent sub-resource is
also available under `AsyncEverstack.agents` with the same names and signatures.

## Streaming responses

`client.responses.create(..., stream=True)` yields the gateway's stream
frames as dicts, each wrapped as `{"result": {...}}`:

- a snapshot of the whole response (`status: "in_progress"` and the full
  `output`) whenever its structure changes: a new output item or content part;
- a delta frame, with no `status` and no `output`, carrying only what one item
  grew by. `result.delta.item_id` names the item, and
  `result.delta.content_delta` (message text) or
  `result.delta.arguments_delta` (function call arguments) is the fragment to
  append. `output_index` and `content_index` locate the item and its content
  part; like every zero-valued field they are omitted when 0;
- the final, full response (`status: "completed"`, `"failed"` or
  `"incomplete"`).

To rebuild the output as it arrives, replace each item with a snapshot's
version and append each delta's fragment:

```python
items = {}
for frame in client.responses.create(model="gpt-5.5", input=[...], stream=True):
    res = frame.get("result", {})
    delta = res.get("delta")
    if delta:
        item = items.setdefault(delta["item_id"], {"text": "", "arguments": ""})
        item["text"] += delta.get("content_delta", "")
        item["arguments"] += delta.get("arguments_delta", "")
        continue
    for out in res.get("output", []):
        text = "".join(p.get("text", "") for p in out.get("content", []))
        items[out["id"]] = {"text": text, "arguments": out.get("arguments", "")}
```

## Errors

```python
from everstack import APIError, Everstack, RateLimitError

with Everstack() as client:
    try:
        client.models.list()
    except RateLimitError as error:
        print(error.message, error.retry_after)
    except APIError as error:
        print(error.status_code, error.code, error.message)
```

All SDK errors inherit from `EverstackError`. HTTP API errors expose
`status_code`, `code`, `param`, and `message`. HTTP status mapping:

| Status | Exception |
| --- | --- |
| 401 | `AuthenticationError` |
| 403 | `PermissionDeniedError` |
| 404 | `NotFoundError` |
| 429 | `RateLimitError` |
| 500 | `InternalServerError` |
| 503 | `ServiceUnavailableError` |
| Other HTTP errors | `APIError` |

`RateLimitError.retry_after` is a float in seconds when a numeric `Retry-After`
header is present, otherwise `None`. Errors inside successful response frames
raise `APIError`. Network timeouts raise `everstack.TimeoutError`, and
connection failures raise `everstack.ConnectionError`. `InvalidModelError`
is also exported for model validation errors.

## Client resources

Both clients expose these resources. Several management resources have different
sync and async method layouts; the examples below show the existing sync API.

| Resource | Synchronous API examples |
| --- | --- |
| `chat` | `chat.completions.create(...)` |
| `embeddings` | `embeddings.create(...)` |
| `models` | `models.list()` |
| `audio` | `audio.transcriptions.create(...)`, `audio.translations.create(...)`, `audio.speech.create(...)` |
| `images` | `images.generate(...)`, `images.edit(...)`, `images.create_variation(...)` |
| `moderations` | `moderations.create(...)` |
| `decisions` | `decisions.create(...)` |
| `rerank` | `rerank.create(...)` |
| `responses` | `responses.create(...)`, `get(...)`, `cancel(...)`, `delete(...)`, `list(...)` |
| `agents` | `agents.create(...)`, `agents.sessions.run_turn(session_id, user_input="Hello")`, `agents.memories.list(agent_id)` |
| `datasets` | `datasets.create(...)`, `datasets.items.create_batch(...)` |
| `evaluations` | `evaluations.runs.create(...)`, `evaluations.schedules.create(...)`, `evaluations.score(...)` |
| `observability` | `observability.metrics.get_dashboard(...)`, `observability.sessions.list(...)` |
| `traces` | `traces.get(trace_id=...)`, `traces.span(...)`, `traces.capture_exception(...)` |
| `memory` | `memory.collections.create(...)`, `memory.collections.add_documents(...)`, `memory.collections.query(...)` |
| `openai_agents` | `openai_agents.connections.create(...)`, `openai_agents.sessions.create(...)` |
| `identity` | `identity.whoami()` |
| `channels` | `channels.create(...)`, `channels.list(...)`, `channels.test(...)` |
| `issues` | `issues.list(...)`, `issues.get(fingerprint)`, `issues.update_status(...)` |

For example, async agent management supports both the existing flat helpers,
such as `await client.agents.create_session(...)`, and matching sub-resources,
such as `await client.agents.sessions.run_turn(session_id, user_input="Hello")`;
async observability uses `await client.observability.get_metrics_dashboard(...)`.
`client.capture_exception(...)` and `client.capture_message(...)` delegate to
`traces` (await these on the async client). Most management calls return plain
dictionaries; chat, embeddings, models and Responses return Pydantic models.
The package also exports `everstack.evals` helpers for pytest evaluation gating
and generated model aliases under `everstack.generated.models`.

## Sampling rules and scorer generation

Use `client.evaluations.sampling_rules` to create, get, update, delete, list,
and run online evaluation sampling rules. Use
`client.evaluations.generate_scorer(...)` to draft a scorer from an intent,
optional data type, and examples. The same methods are available on
`AsyncEverstack` and are awaitable.

## Examples and development

The `examples/` directory contains sync chat, async chat, agents, Responses,
evaluation gating and a live gateway smoke script. All use environment-based
configuration. Run `python scripts/check_examples.py` to check syntax, imports,
client construction and resource attribute chains without making gateway calls.

```bash
pytest -q tests
ruff check src/
mypy src/everstack/ --ignore-missing-imports
python scripts/generate_models.py
```

## Documentation

See [docs.everstack.ai/sdks/python](https://docs.everstack.ai/sdks/python).
