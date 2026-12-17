"""Tier 3 management resource wire compatibility."""

import inspect
import json
from typing import Any

import pytest

from everstack import AsyncEverstack, Everstack, NotFoundError


async def call(method, *args, **kwargs):
    result = method(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.fixture(params=[Everstack, AsyncEverstack], ids=["sync", "async"])
async def client(request):
    instance = request.param("pk_test", base_url="https://instance.test")
    yield instance
    await call(instance.close)


def assert_request(httpx_mock, method, raw_path, body=None, content_type=None):
    request = httpx_mock.get_request()
    assert request.method == method
    assert request.url.raw_path.decode() == raw_path
    if body is None:
        assert request.content == b""
    elif isinstance(body, bytes):
        assert request.content == body
    else:
        assert json.loads(request.content) == body
    if content_type is not None:
        assert request.headers["content-type"] == content_type


async def test_identity_whoami(client, httpx_mock):
    response = {"user_id": "user-1", "org_slug": "acme"}
    httpx_mock.add_response(method="GET", url="https://instance.test/v1/cli/whoami", json=response)

    result = await call(client.identity.whoami)

    assert_request(httpx_mock, "GET", "/v1/cli/whoami")
    assert result == response


@pytest.mark.parametrize(
    "operation,args,kwargs,method,path,body,response",
    [
        (
            "create",
            (),
            {
                "tenant_id": "drop",
                "tenantId": "drop",
                "platform": "SLACK",
                "name": "alerts",
                "max_messages_per_minute": 0,
            },
            "POST",
            "/v1/channels",
            {"platform": "SLACK", "name": "alerts", "max_messages_per_minute": 0},
            {"channel": {"id": "channel-1"}},
        ),
        (
            "get",
            ("channel/id ?",),
            {},
            "GET",
            "/v1/channels/channel%2Fid%20%3F",
            None,
            {"channel": {"id": "channel/id ?"}},
        ),
        (
            "update",
            ("channel/id ?",),
            {"tenant_id": "drop", "name": "renamed", "enabled": False},
            "PATCH",
            "/v1/channels/channel%2Fid%20%3F",
            {"name": "renamed", "enabled": False},
            {"channel": {"name": "renamed"}},
        ),
        (
            "delete",
            ("channel/id ?",),
            {},
            "DELETE",
            "/v1/channels/channel%2Fid%20%3F",
            None,
            {},
        ),
        (
            "list",
            (),
            {"tenantId": "drop", "platform": 1, "enabled": False, "limit": 10, "offset": 0},
            "GET",
            "/v1/channels?platform=1&enabled=False&limit=10&offset=0",
            None,
            {"channels": [], "total": 0},
        ),
        (
            "test",
            ("channel/id ?",),
            {},
            "POST",
            "/v1/channels/channel%2Fid%20%3F/test",
            {},
            {"success": True},
        ),
        (
            "list_statuses",
            (),
            {},
            "GET",
            "/v1/channels/statuses",
            None,
            {"statuses": []},
        ),
        (
            "list_sessions",
            ("channel/id ?",),
            {"tenant_id": "drop", "limit": 5, "offset": 0},
            "GET",
            "/v1/channels/channel%2Fid%20%3F/sessions?limit=5&offset=0",
            None,
            {"sessions": [], "total": 0},
        ),
        (
            "list_platform_channels",
            ("config/id ?",),
            {},
            "GET",
            "/v1/channels/config%2Fid%20%3F/platform-channels",
            None,
            {"channels": []},
        ),
    ],
)
async def test_channels_methods(
    client, httpx_mock, operation, args, kwargs, method, path, body, response
):
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)

    result = await call(getattr(client.channels, operation), *args, **kwargs)

    assert_request(httpx_mock, method, path, body)
    assert result == response


@pytest.mark.parametrize(
    "operation,args,kwargs,method,path,body,response",
    [
        (
            "list",
            (),
            {"tenant_id": "drop", "status_filter": "OPEN", "query": "timeout", "limit": 10, "offset": 0},
            "GET",
            "/v1/issues?status_filter=OPEN&query=timeout&limit=10&offset=0",
            None,
            {"issues": [], "total": 0},
        ),
        (
            "get",
            ("finger/print ?",),
            {},
            "GET",
            "/v1/issues/finger%2Fprint%20%3F",
            None,
            {"issue": {"fingerprint": "finger/print ?"}},
        ),
        (
            "update_status",
            ("finger/print ?",),
            {
                "status": 2,
                "assignee": "user-1",
                "snooze_until": "2026-12-01T00:00:00Z",
                "signature": "timeout",
                "title": "Request timed out",
            },
            "POST",
            "/v1/issues/finger%2Fprint%20%3F/status",
            {
                "status": 2,
                "assignee": "user-1",
                "snooze_until": "2026-12-01T00:00:00Z",
                "signature": "timeout",
                "title": "Request timed out",
            },
            {"issue": {"status": 2}},
        ),
    ],
)
async def test_issues_methods(
    client, httpx_mock, operation, args, kwargs, method, path, body, response
):
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)

    result = await call(getattr(client.issues, operation), *args, **kwargs)

    assert_request(httpx_mock, method, path, body)
    assert result == response


@pytest.mark.parametrize(
    "operation,args,kwargs,method,path,body,response",
    [
        (
            "list",
            ("sandbox/id ?",),
            {"path": "/work dir/file?"},
            "GET",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/list?path=%2Fwork%20dir%2Ffile%3F",
            None,
            {"path": "/work dir/file?", "files": []},
        ),
        (
            "mkdir",
            ("sandbox/id ?", "/work dir"),
            {"mode": "0755"},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/mkdir",
            {"path": "/work dir", "mode": "0755"},
            {"path": "/work dir"},
        ),
        (
            "delete",
            ("sandbox/id ?", "/work dir"),
            {"recursive": False},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/delete",
            {"path": "/work dir", "recursive": False},
            {"success": True},
        ),
        (
            "move",
            ("sandbox/id ?", "/from", "/to"),
            {},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/move",
            {"source": "/from", "destination": "/to"},
            {"success": True},
        ),
        (
            "set_permissions",
            ("sandbox/id ?", "/work dir"),
            {"mode": "0644", "owner": "1000", "group": "1000"},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/permissions",
            {"path": "/work dir", "mode": "0644", "owner": "1000", "group": "1000"},
            {"success": True},
        ),
    ],
)
async def test_sandbox_fs_json_methods(
    client, httpx_mock, operation, args, kwargs, method, path, body, response
):
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)

    result = await call(getattr(client.agents.sandboxes.fs, operation), *args, **kwargs)

    assert_request(httpx_mock, method, path, body)
    assert result == response


async def test_sandbox_fs_upload_raw_bytes(client, httpx_mock):
    path = "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/upload?path=%2Fwork%20dir%2Ffile.txt"
    response = {"path": "/work dir/file.txt", "size_bytes": 5}
    httpx_mock.add_response(method="POST", url="https://instance.test" + path, json=response)

    result = await call(
        client.agents.sandboxes.fs.upload,
        "sandbox/id ?",
        "/work dir/file.txt",
        "hello",
    )

    assert_request(httpx_mock, "POST", path, b"hello", "application/octet-stream")
    assert result == response


async def test_sandbox_fs_download_raw_bytes(client, httpx_mock):
    path = "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/download?path=%2Fwork%20dir%2Ffile.txt"
    httpx_mock.add_response(
        method="GET", url="https://instance.test" + path, content=b"raw-data"
    )

    result = await call(
        client.agents.sandboxes.fs.download,
        "sandbox/id ?",
        "/work dir/file.txt",
    )

    assert_request(httpx_mock, "GET", path)
    assert result == b"raw-data"


async def test_sandbox_fs_download_uses_normal_api_errors(client, httpx_mock):
    path = "/v1/sandbox/instances/sandbox%2Fid%20%3F/fs/download?path=%2Fmissing"
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test" + path,
        status_code=404,
        json={"code": 5, "message": "file not found"},
    )

    with pytest.raises(NotFoundError, match="file not found"):
        await call(client.agents.sandboxes.fs.download, "sandbox/id ?", "/missing")


@pytest.mark.parametrize(
    "operation,args,kwargs,method,path,body,response",
    [
        (
            "create_session",
            ("sandbox/id ?",),
            {"session_id": "session/id ?"},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions",
            {"session_id": "session/id ?"},
            {"session_id": "session/id ?"},
        ),
        (
            "list_sessions",
            ("sandbox/id ?",),
            {},
            "GET",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions",
            None,
            {"sessions": ["session/id ?"]},
        ),
        (
            "delete_session",
            ("sandbox/id ?", "session/id ?"),
            {},
            "DELETE",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions/session%2Fid%20%3F",
            None,
            {"success": True},
        ),
        (
            "execute_session_command",
            ("sandbox/id ?", "session/id ?", "pwd"),
            {"run_async": False, "timeout_seconds": 30, "env": {"A": "1"}, "cwd": "/work"},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions/session%2Fid%20%3F/exec",
            {
                "command": "pwd",
                "run_async": False,
                "timeout_seconds": 30,
                "env": {"A": "1"},
                "cwd": "/work",
            },
            {"command_id": "command/id ?", "exit_code": 0},
        ),
        (
            "get_command_status",
            ("sandbox/id ?", "session/id ?", "command/id ?"),
            {},
            "GET",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions/session%2Fid%20%3F/commands/command%2Fid%20%3F",
            None,
            {"command_id": "command/id ?", "status": "completed"},
        ),
    ],
)
async def test_sandbox_process_json_methods(
    client, httpx_mock, operation, args, kwargs, method, path, body, response
):
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)

    result = await call(getattr(client.agents.sandboxes.process, operation), *args, **kwargs)

    assert_request(httpx_mock, method, path, body)
    assert result == response


async def test_sandbox_process_get_command_logs_returns_text(client, httpx_mock):
    path = (
        "/v1/sandbox/instances/sandbox%2Fid%20%3F/process/sessions/"
        "session%2Fid%20%3F/commands/command%2Fid%20%3F/logs"
    )
    httpx_mock.add_response(method="GET", url="https://instance.test" + path, text="one\ntwo\n")

    result = await call(
        client.agents.sandboxes.process.get_command_logs,
        "sandbox/id ?",
        "session/id ?",
        "command/id ?",
    )

    assert_request(httpx_mock, "GET", path)
    assert result == "one\ntwo\n"


def _comparable_signature(method: Any) -> inspect.Signature:
    """Signature with the async callback difference normalised.

    The checkpoint helpers take an ``action`` callback; the async client
    awaits it, so its annotation is ``Callable[[], Awaitable[T]]`` where the
    sync one is ``Callable[[], T]``. Every other part must match exactly.
    """
    signature = inspect.signature(method)
    action = signature.parameters.get("action")
    if action is None:
        return signature
    annotation = str(action.annotation).replace("Awaitable[T]", "T")
    return signature.replace(
        parameters=[
            parameter.replace(annotation=annotation) if parameter.name == "action" else parameter
            for parameter in signature.parameters.values()
        ]
    )


def test_every_sync_agent_subresource_method_has_async_signature():
    sync = Everstack("pk_test", base_url="https://instance.test")
    async_client = AsyncEverstack("pk_test", base_url="https://instance.test")
    try:
        for resource_name in (
            "sessions",
            "reviews",
            "sandboxes",
            "lifecycle",
            "memories",
            "deployments",
            "triggers",
            "links",
            "channels",
            "crons",
            "webhooks",
            "github",
            "ssh_keys",
        ):
            sync_resource = getattr(sync.agents, resource_name)
            async_resource = getattr(async_client.agents, resource_name)
            sync_methods = {
                name: member
                for name, member in inspect.getmembers(type(sync_resource), inspect.isfunction)
                if not name.startswith("_")
            }
            async_methods = {
                name: member
                for name, member in inspect.getmembers(type(async_resource), inspect.isfunction)
                if not name.startswith("_")
            }
            assert async_methods.keys() == sync_methods.keys()
            for name, sync_method in sync_methods.items():
                async_signature = _comparable_signature(async_methods[name])
                assert async_signature == _comparable_signature(sync_method)

        for resource_name in ("fs", "process"):
            sync_resource = getattr(sync.agents.sandboxes, resource_name)
            async_resource = getattr(async_client.agents.sandboxes, resource_name)
            sync_methods = {
                name: member
                for name, member in inspect.getmembers(type(sync_resource), inspect.isfunction)
                if not name.startswith("_")
            }
            async_methods = {
                name: member
                for name, member in inspect.getmembers(type(async_resource), inspect.isfunction)
                if not name.startswith("_")
            }
            assert async_methods.keys() == sync_methods.keys()
            for name, sync_method in sync_methods.items():
                assert inspect.signature(async_methods[name]) == inspect.signature(sync_method)
    finally:
        sync.close()


@pytest.mark.parametrize(
    "resource_name,operation,args,kwargs,method,path,body,response",
    [
        ("sessions", "get", ("id/ ?",), {}, "GET", "/v1/agents/sessions/id%2F%20%3F", None, {"id": "1"}),
        ("reviews", "get", ("id/ ?",), {}, "GET", "/v1/agents/reviews/id%2F%20%3F", None, {"id": "1"}),
        ("sandboxes", "get_instance", ("id/ ?",), {}, "GET", "/v1/sandbox/instances/id%2F%20%3F", None, {"id": "1"}),
        ("lifecycle", "provision", ("id/ ?",), {"region": "us"}, "POST", "/v1/agents/id%2F%20%3F/provision", {"region": "us"}, {"status": "ok"}),
        ("memories", "update", ("id/ ?",), {"content": "new"}, "PATCH", "/v1/agents/memories/id%2F%20%3F", {"content": "new"}, {"id": "1"}),
        ("deployments", "get", ("id/ ?",), {}, "GET", "/v1/deployments/id%2F%20%3F", None, {"id": "1"}),
        ("triggers", "get", ("id/ ?",), {}, "GET", "/v1/agent-triggers/id%2F%20%3F", None, {"id": "1"}),
        ("links", "delete", ("id/ ?",), {}, "DELETE", "/v1/agent-links/id%2F%20%3F", None, {}),
        ("channels", "unbind", ("agent/ ?", "config/ ?"), {}, "DELETE", "/v1/agents/agent%2F%20%3F/channels/config%2F%20%3F", None, {}),
        ("crons", "update", ("id/ ?",), {"enabled": False}, "PATCH", "/v1/sandbox/crons/id%2F%20%3F", {"enabled": False}, {"id": "1"}),
        ("webhooks", "delete", ("id/ ?",), {}, "DELETE", "/v1/sandbox/webhooks/id%2F%20%3F", None, {}),
        ("github", "list_repositories", ("id/ ?",), {}, "GET", "/v1/integrations/github/installations/id%2F%20%3F/repos", None, {"repositories": []}),
        ("ssh_keys", "revoke_sandbox_access", ("sandbox/ ?", "user/ ?"), {}, "DELETE", "/v1/sandbox/sandbox%2F%20%3F/ssh/access/user%2F%20%3F", None, {}),
    ],
)
async def test_async_agent_subresource_representatives(
    httpx_mock, resource_name, operation, args, kwargs, method, path, body, response
):
    client = AsyncEverstack("pk_test", base_url="https://instance.test")
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)
    try:
        result = await call(
            getattr(getattr(client.agents, resource_name), operation),
            *args,
            **kwargs,
        )
    finally:
        await client.close()

    assert_request(httpx_mock, method, path, body)
    assert result == response


async def test_nested_tenant_keys_in_caller_data_are_kept(client, httpx_mock):
    # Only top-level tenant selectors are dropped. A tenant_id inside caller
    # data (here collection metadata) is the caller's own field and must reach
    # the server untouched.
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/memory/collections",
        json={"collection": {"name": "docs"}},
    )

    await call(
        client.memory.collections.create,
        name="docs",
        metadata={"tenant_id": "acme-42", "tenantId": "acme-42"},
    )

    sent = json.loads(httpx_mock.get_request().content)
    assert sent["metadata"] == {"tenant_id": "acme-42", "tenantId": "acme-42"}
    assert "tenant_id" not in sent and "tenantId" not in sent


async def test_int_path_ids_are_accepted(client, httpx_mock):
    httpx_mock.add_response(
        method="DELETE",
        url="https://instance.test/v1/integrations/github/installations/12345",
        json={"success": True},
    )

    await call(client.agents.github.remove_installation, 12345)

    assert_request(httpx_mock, "DELETE", "/v1/integrations/github/installations/12345")


async def test_issue_get_forwards_query_fields(client, httpx_mock):
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test/v1/issues/fp%2F1?from=2026-11-01&interval=1h",
        json={"issue": {"fingerprint": "fp/1"}},
    )

    result = await call(client.issues.get, "fp/1", interval="1h", **{"from": "2026-11-01", "tenant_id": "x"})

    assert_request(httpx_mock, "GET", "/v1/issues/fp%2F1?interval=1h&from=2026-11-01")
    assert result == {"issue": {"fingerprint": "fp/1"}}


EXEC_URL = "https://instance.test/v1/sandbox/instances/sbx_1/process/sessions/ps_1/exec"


@pytest.mark.parametrize(
    ("kwargs", "read"),
    [
        ({"timeout_seconds": 1200}, 1260.0),  # a 20 minute command, plus a minute for the round trip
        ({"timeout_seconds": 7200}, 3660.0),  # the gateway runs a command for an hour at most
        ({}, 120.0),  # the gateway's 60 s default, plus the margin
        ({"run_async": True, "timeout_seconds": 1200}, 60.0),  # async returns at once: client default
    ],
)
async def test_sync_exec_read_timeout_outlasts_the_command(client, httpx_mock, kwargs, read):
    httpx_mock.add_response(method="POST", url=EXEC_URL, json={"exit_code": 0})
    await call(client.agents.sandboxes.process.execute_session_command, "sbx_1", "ps_1", "make", **kwargs)
    timeout = httpx_mock.get_request().extensions["timeout"]
    assert timeout["read"] == read
    assert timeout["connect"] == 60.0
