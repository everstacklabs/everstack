"""Gateway wire compatibility, shared by the sync and async clients."""

import inspect
import json

import pytest

from everstack import APIError, AsyncEverstack, Everstack, RateLimitError
from everstack._transport import _resolve_base_url


@pytest.fixture(params=[Everstack, AsyncEverstack], ids=["sync", "async"])
def client_class(request):
    return request.param


async def call(method, *args, **kwargs):
    result = method(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


async def collect(stream):
    if hasattr(stream, "__aiter__"):
        return [frame async for frame in stream]
    return list(stream)


@pytest.fixture
async def client(client_class):
    instance = client_class("pk_test", base_url="https://instance.test")
    yield instance
    await call(instance.close)


@pytest.fixture
def clean_env(monkeypatch):
    for name in ("EVERSTACK_BASE_URL", "EVERSTACK_GATEWAY_URL", "EVERSTACK_API_KEY"):
        monkeypatch.delenv(name, raising=False)


@pytest.mark.parametrize("suffix", ["", "/", "/v1", "/v1/", "/openai/v1", "/openai/v1///"])
def test_base_url_suffix(suffix):
    assert _resolve_base_url("https://instance.test" + suffix) == "https://instance.test"


async def test_configuration_resolution(client_class, clean_env, monkeypatch):
    message = (
        "everstack: no base URL configured. Pass base_url or set EVERSTACK_BASE_URL "
        "to your gateway URL, e.g. https://<instance>.<region>.everstack.ai"
    )
    with pytest.raises(ValueError) as error:
        client_class()
    assert str(error.value) == message

    monkeypatch.setenv("EVERSTACK_GATEWAY_URL", "https://legacy.test/v1")
    monkeypatch.setenv("EVERSTACK_API_KEY", "env_key")
    instance = client_class()
    assert instance._transport._base_url == "https://legacy.test"
    assert instance._api_key == "env_key"
    assert instance._transport._client.headers["x-evs-api-key"] == "env_key"
    await call(instance.close)

    monkeypatch.setenv("EVERSTACK_BASE_URL", "https://env.test/openai/v1/")
    instance = client_class()
    assert instance._transport._base_url == "https://env.test"
    await call(instance.close)

    instance = client_class("explicit_key", base_url="https://explicit.test/")
    assert instance._transport._base_url == "https://explicit.test"
    assert instance._api_key == "explicit_key"
    await call(instance.close)


async def test_missing_key_allowed(client_class, clean_env):
    instance = client_class(base_url="http://localhost:8089", access_token="access")
    assert instance._api_key == ""
    assert instance._transport._client.headers["Authorization"] == "Bearer access"
    await call(instance.close)


COMPLETION = {
    "id": "chat_1",
    "object": "chat.completion",
    "created": 123,
    "model": "gpt-test",
    "choices": [
        {"index": 0, "message": {"role": "assistant", "content": "Hello"}, "finish_reason": "stop"}
    ],
    "usage": {"prompt_tokens": 1, "completion_tokens": 2, "total_tokens": 3},
}
CHUNK = {
    **COMPLETION,
    "object": "chat.completion.chunk",
    "choices": [
        {"index": 0, "delta": {"role": "assistant", "content": "Hello"}, "finish_reason": "stop"}
    ],
}


@pytest.mark.parametrize("wrapped", [False, True])
async def test_chat_non_stream(client, httpx_mock, wrapped):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/openai/v1/chat/completions",
        json={"result": COMPLETION} if wrapped else COMPLETION,
    )
    response = await call(client.chat.completions.create, model="gpt-test", messages=[])
    assert response.choices[0].message.content == "Hello"
    assert response.created == 123
    request = httpx_mock.get_request()
    assert request.headers["x-evs-api-key"] == "pk_test"
    assert json.loads(request.content) == {"model": "gpt-test", "messages": [], "stream": False}


@pytest.mark.parametrize(
    "body",
    [
        "event: completion\nid: 2\nretry: 1000\n: comment\ndata:"
        + json.dumps({"result": CHUNK})
        + '\n\ndata: [DONE]\n\ndata: {"error":{"message":"must not read"}}\n',
        json.dumps(COMPLETION),
        "data: " + json.dumps(COMPLETION) + "\n\ndata:[DONE]\n",
        json.dumps({"result": CHUNK}) + "\n",
    ],
)
async def test_chat_stream(client, httpx_mock, body):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/openai/v1/chat/completions",
        text=body,
    )
    stream = await call(client.chat.completions.create, model="gpt-test", messages=[], stream=True)
    chunks = await collect(stream)
    assert len(chunks) == 1
    assert chunks[0].model_dump() == {
        **CHUNK,
        "choices": [
            {
                **CHUNK["choices"][0],
                "delta": {
                    "role": "assistant",
                    "content": "Hello",
                    "tool_calls": None,
                },
                "logprobs": None,
            }
        ],
    }


@pytest.mark.parametrize("wrapped", [False, True])
async def test_models_and_embeddings(client, httpx_mock, wrapped):
    models = {
        "object": "list",
        "data": [
            {"id": "gpt-test", "object": "model", "created": 123, "owned_by": "openai"},
        ],
    }
    embedding = {
        "object": "list",
        "model": "embed",
        "data": [
            {"object": "embedding", "index": 0, "embedding": [0.1, 0.2]},
        ],
        "usage": {"prompt_tokens": 1, "total_tokens": 1},
    }
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test/openai/v1/models",
        json={"result": models} if wrapped else models,
    )
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/openai/v1/embeddings",
        json={"result": embedding} if wrapped else embedding,
    )
    response = await call(client.models.list)
    assert response.model_dump() == models
    response = await call(client.embeddings.create, model="embed", input="Hello")
    assert response.model_dump() == embedding
    assert json.loads(httpx_mock.get_requests()[1].content) == {"model": "embed", "input": "Hello"}


SNAPSHOTS = [
    {"result": {"id": "resp_1", "status": "in_progress", "output": []}},
    {"result": {"id": "resp_1", "status": "in_progress", "output": []}},
    {
        "result": {
            "id": "resp_1",
            "status": "completed",
            "output": [
                {
                    "id": "msg_1",
                    "type": "message",
                    "role": 3,
                    "content": [{"type": "text", "text": "Hello"}],
                },
            ],
        }
    },
]


@pytest.mark.parametrize(
    "body",
    [
        "\n".join(json.dumps(frame) for frame in SNAPSHOTS) + "\n",
        json.dumps(SNAPSHOTS[-1]),
        json.dumps({**SNAPSHOTS[-1], "metadata": {"trace": "t"}}),
        json.dumps(SNAPSHOTS[-1]["result"], indent=2),
    ],
)
async def test_response_snapshots(client, httpx_mock, body):
    httpx_mock.add_response(method="POST", url="https://instance.test/v1/responses", text=body)
    response = await call(client.responses.create, model="gpt-test", input=[])
    assert response.id == "resp_1"
    assert response.status == "completed"
    assert response.output[0].content == [{"type": "text", "text": "Hello"}]


@pytest.mark.parametrize(
    "body",
    [
        "\n".join(json.dumps(frame) for frame in SNAPSHOTS),
        "event: snapshot\nid: 1\nretry: 1000\n: keepalive\n"
        + "\n".join("data:" + json.dumps(frame) + "\n" for frame in SNAPSHOTS)
        + "data:[DONE]\n",
    ],
)
async def test_responses_stream_preserves_envelopes(client, httpx_mock, body):
    httpx_mock.add_response(method="POST", url="https://instance.test/v1/responses", text=body)
    stream = await call(client.responses.create, model="gpt-test", input=[], stream=True)
    assert await collect(stream) == SNAPSHOTS


@pytest.mark.parametrize("stream", [False, True])
@pytest.mark.parametrize("resource", ["chat", "responses"])
async def test_error_frames(client, httpx_mock, resource, stream):
    path = "/openai/v1/chat/completions" if resource == "chat" else "/v1/responses"
    error = {"error": {"code": 9, "message": "gateway failure"}}
    body = json.dumps(error)
    if stream:
        body = "event: error\ndata:" + body + "\n"
    elif resource == "responses":
        # The error must be detected even when a later frame is successful.
        body = json.dumps(SNAPSHOTS[0]) + "\n" + body + "\n" + json.dumps(SNAPSHOTS[-1])
    httpx_mock.add_response(method="POST", url="https://instance.test" + path, text=body)
    method = client.chat.completions.create if resource == "chat" else client.responses.create
    kwargs = {"messages": []} if resource == "chat" else {"input": []}
    with pytest.raises(APIError, match="gateway failure"):
        result = await call(method, model="gpt-test", stream=stream, **kwargs)
        if stream:
            await collect(result)


@pytest.mark.parametrize("body", ["", "\n  \n", "{}\n{}\n"])
async def test_empty_response_stream(client, httpx_mock, body):
    httpx_mock.add_response(method="POST", url="https://instance.test/v1/responses", text=body)
    with pytest.raises(APIError, match="empty response stream"):
        await call(client.responses.create, model="gpt-test", input=[])


@pytest.mark.parametrize(
    "operation,method,path,body",
    [
        ("get", "GET", "/v1/responses/resp_1", {"id": "resp_1"}),
        ("cancel", "POST", "/v1/responses/resp_1/cancel", {"id": "resp_1"}),
        ("delete", "DELETE", "/v1/responses/resp_1", {"id": "resp_1", "deleted": True}),
        ("list", "GET", "/v1/responses", {"data": [{"id": "resp_1"}]}),
    ],
)
async def test_responses_unary_unwrap(client, httpx_mock, operation, method, path, body):
    httpx_mock.add_response(
        method=method, url="https://instance.test" + path, json={"result": body}
    )
    args = [] if operation == "list" else ["resp_1"]
    result = await call(getattr(client.responses, operation), *args)
    assert result.data[0].id == "resp_1" if operation == "list" else result.id == "resp_1"


@pytest.mark.parametrize("stream", [False, True])
@pytest.mark.parametrize("header,expected", [("2.5", 2.5), ("invalid", None), (None, None)])
async def test_retry_after(client, httpx_mock, stream, header, expected):
    httpx_mock.add_response(
        status_code=429,
        json={"error": {"message": "slow down"}},
        headers={"Retry-After": header} if header is not None else {},
    )
    with pytest.raises(RateLimitError, match="slow down") as error:
        result = await call(
            client.chat.completions.create, model="gpt-test", messages=[], stream=stream
        )
        if stream:
            await collect(result)
    assert error.value.retry_after == expected


async def test_chat_degrade_preserves_tool_calls_and_choices(client, httpx_mock):
    tool_calls = [
        {"id": "call_1", "type": "function", "function": {"name": "lookup", "arguments": "{}"}}
    ]
    body = {
        **COMPLETION,
        "choices": [
            {
                "index": 2,
                "message": {"role": "assistant", "tool_calls": tool_calls},
                "finish_reason": "tool_calls",
            },
            {
                "index": 3,
                "message": {"role": "assistant", "content": "Alternative"},
                "finish_reason": "stop",
            },
        ],
    }
    httpx_mock.add_response(json=body)
    stream = await call(client.chat.completions.create, model="gpt-test", messages=[], stream=True)
    (chunk,) = await collect(stream)
    assert chunk.choices[0].index == 2
    assert chunk.choices[0].delta.tool_calls == tool_calls
    assert chunk.choices[0].finish_reason == "tool_calls"
    assert chunk.choices[1].index == 3
    assert chunk.choices[1].delta.content == "Alternative"
    assert chunk.choices[1].finish_reason == "stop"


FAILED_TURN = {
    "id": "resp_failed",
    "object": "response",
    "status": "failed",
    "error": {"code": "chat_error", "message": "upstream 500"},
    "output": [],
}


@pytest.mark.parametrize(
    "body",
    [
        json.dumps({"result": {**FAILED_TURN, "status": "in_progress", "error": None}})
        + "\n"
        + json.dumps({"result": FAILED_TURN})
        + "\n",
        json.dumps(FAILED_TURN),
    ],
)
async def test_failed_turn_is_returned_not_raised(client, httpx_mock, body):
    httpx_mock.add_response(method="POST", url="https://instance.test/v1/responses", text=body)
    response = await call(client.responses.create, model="gpt-test", input=[])
    assert response.id == "resp_failed"
    assert response.status == "failed"


async def test_stored_failed_response_is_returned(client, httpx_mock):
    httpx_mock.add_response(
        method="GET", url="https://instance.test/v1/responses/resp_failed", json=FAILED_TURN
    )
    response = await call(client.responses.get, "resp_failed")
    assert response.status == "failed"


async def test_non_json_frames_raise_api_error(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/responses",
        text="<html>\n<body>bad gateway</body>\n</html>\n",
    )
    with pytest.raises(APIError):
        await call(client.responses.create, model="gpt-test", input=[])
