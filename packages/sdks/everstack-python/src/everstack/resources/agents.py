"""Agents resource for the full lifecycle, sessions, sandboxes, and deployments.

This resource wraps the REST API directly, forwarding request/response dicts
to keep it thin and maintenance-free as new fields are added to the proto.
"""

# The public signatures intentionally match the existing Python 3.9 SDK API.
# ruff: noqa: UP006, UP007, UP035, UP045
# mypy: disable-error-code="no-any-return,misc"

from __future__ import annotations

import asyncio
import time
from typing import Any, Awaitable, Callable, Dict, Iterator, Optional, TypeVar, Union, cast
from urllib.parse import quote

from .._transport import AsyncTransport, Transport

T = TypeVar("T")


def _q(value: Any) -> str:
    """Escape one path segment. Ids may be ints (ports, GitHub installation
    ids), which f-string paths always accepted, so stringify first."""
    return quote(str(value), safe="")


def _without_tenant_fields(values: dict[str, Any]) -> dict[str, Any]:
    return {
        key: value
        for key, value in values.items()
        if key not in {"tenant_id", "tenantId"}
    }


# ---------------------------------------------------------------------------
# Sub-resources
# ---------------------------------------------------------------------------

class _Sessions:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/agents/sessions", json_body=kwargs)

    def get(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/agents/sessions/{_q(session_id)}"
        )

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/agents/sessions", params=kwargs)

    def run_turn(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/turns",
            json_body=kwargs,
        )

    def run_turn_stream(self, session_id: str, **kwargs: Any) -> Iterator[Dict[str, Any]]:
        return self._t.stream(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/turns/stream",
            json_body=kwargs,
        )

    def steer(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/steer",
            json_body=kwargs,
        )

    def cancel(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/cancel",
            json_body={},
        )

    def complete(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/complete",
            json_body={},
        )


class _Reviews:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def submit(self, review_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/reviews/{_q(review_id)}/submit",
            json_body=kwargs,
        )

    def get(self, review_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/agents/reviews/{_q(review_id)}"
        )

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/agents/reviews", params=kwargs)


def _sandbox_instance_path(sandbox_id: str) -> str:
    return f"/v1/sandbox/instances/{_q(sandbox_id)}"



# The gateway answers a synchronous exec only when the command ends. It runs a
# command for timeout_seconds (60 s when unset, at most an hour), so the HTTP
# read timeout must cover that plus a margin for the round trip.
_EXEC_DEFAULT_SECONDS = 60
_EXEC_MAX_SECONDS = 3600
_EXEC_GRACE_SECONDS = 60


def _exec_read_timeout(timeout_seconds: Optional[int]) -> float:
    seconds = timeout_seconds if timeout_seconds and timeout_seconds > 0 else _EXEC_DEFAULT_SECONDS
    return float(min(seconds, _EXEC_MAX_SECONDS) + _EXEC_GRACE_SECONDS)

def _sandbox_session_path(sandbox_id: str, session_id: str) -> str:
    return (
        f"{_sandbox_instance_path(sandbox_id)}/process/sessions/"
        f"{_q(session_id)}"
    )


def _without_none(values: dict[str, Any]) -> dict[str, Any]:
    return {key: value for key, value in values.items() if value is not None}


class _SandboxFS:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def list(self, sandbox_id: str, path: Optional[str] = None) -> dict[str, Any]:
        request_path = f"{_sandbox_instance_path(sandbox_id)}/fs/list"
        if path:
            request_path = f"{request_path}?path={_q(path)}"
        return cast(dict[str, Any], self._t.request("GET", request_path))

    def upload(
        self,
        sandbox_id: str,
        path: str,
        content: Union[bytes, str],
    ) -> dict[str, Any]:
        raw_body = content.encode("utf-8") if isinstance(content, str) else content
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/upload?path={_q(path)}",
                raw_body=raw_body,
            ),
        )

    def download(self, sandbox_id: str, path: str) -> bytes:
        return self._t._request_bytes(
            "GET",
            f"{_sandbox_instance_path(sandbox_id)}/fs/download?path={_q(path)}",
        )

    def mkdir(
        self,
        sandbox_id: str,
        path: str,
        mode: Optional[str] = None,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/mkdir",
                json_body=_without_none({"path": path, "mode": mode}),
            ),
        )

    def delete(
        self,
        sandbox_id: str,
        path: str,
        recursive: bool = False,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/delete",
                json_body={"path": path, "recursive": recursive},
            ),
        )

    def move(
        self,
        sandbox_id: str,
        source: str,
        destination: str,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/move",
                json_body={"source": source, "destination": destination},
            ),
        )

    def set_permissions(
        self,
        sandbox_id: str,
        path: str,
        *,
        mode: Optional[str] = None,
        owner: Optional[str] = None,
        group: Optional[str] = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {"path": path, "mode": mode, "owner": owner, "group": group}
        )
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/permissions",
                json_body=body,
            ),
        )


class _SandboxProcess:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create_session(
        self,
        sandbox_id: str,
        session_id: Optional[str] = None,
    ) -> dict[str, Any]:
        body = {"session_id": session_id} if session_id else {}
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/process/sessions",
                json_body=body,
            ),
        )

    def list_sessions(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "GET",
                f"{_sandbox_instance_path(sandbox_id)}/process/sessions",
            ),
        )

    def delete_session(self, sandbox_id: str, session_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "DELETE",
                _sandbox_session_path(sandbox_id, session_id),
            ),
        )

    def execute_session_command(
        self,
        sandbox_id: str,
        session_id: str,
        command: str,
        *,
        run_async: bool = False,
        timeout_seconds: Optional[int] = None,
        env: Optional[dict[str, str]] = None,
        cwd: Optional[str] = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {
                "command": command,
                "run_async": run_async,
                "timeout_seconds": timeout_seconds,
                "env": env,
                "cwd": cwd,
            }
        )
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"{_sandbox_session_path(sandbox_id, session_id)}/exec",
                json_body=body,
                read_timeout=None if run_async else _exec_read_timeout(timeout_seconds),
            ),
        )

    def get_command_status(
        self,
        sandbox_id: str,
        session_id: str,
        command_id: str,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "GET",
                f"{_sandbox_session_path(sandbox_id, session_id)}/commands/"
                f"{_q(command_id)}",
            ),
        )

    def get_command_logs(
        self,
        sandbox_id: str,
        session_id: str,
        command_id: str,
    ) -> str:
        return self._t._request_text(
            "GET",
            f"{_sandbox_session_path(sandbox_id, session_id)}/commands/"
            f"{_q(command_id)}/logs",
        )


class _Sandboxes:
    fs: _SandboxFS
    process: _SandboxProcess

    def __init__(self, transport: Transport) -> None:
        self._t = transport
        self.fs = _SandboxFS(transport)
        self.process = _SandboxProcess(transport)

    def with_backup_policy(self, sandbox_id: str, idempotency_key: str, action: Callable[[], T]) -> Dict[str, Any]:
        settings = self.get_backup_settings(sandbox_id)
        policy = settings.get("policy", {})
        protection, reason = "skipped", None
        if policy.get("enabled") and (policy.get("before_risky_action") or policy.get("beforeRiskyAction")):
            try:
                self.with_checkpoint(sandbox_id, idempotency_key, lambda: None)
                protection = "durable"
            except Exception as error:
                if policy.get("required"):
                    raise
                protection, reason = "failed", str(error)
        # The action is outside the protection try/except: never replay it.
        return {"result": action(), "protection": protection, "protection_error": reason}

    def fork(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", f'/v1/sandbox/{quote(sandbox_id, safe="")}/fork', json_body=kwargs)

    def capture_checkpoint(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", f'/v1/sandbox/{quote(sandbox_id, safe="")}/checkpoints', json_body=kwargs)

    def restore_checkpoint(self, checkpoint_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", f'/v1/sandbox-recovery/checkpoints/{quote(checkpoint_id, safe="")}/restore', json_body=kwargs)

    def delete_checkpoint(self, checkpoint_id: str) -> Dict[str, Any]:
        return self._t.request("DELETE", f'/v1/sandbox-recovery/checkpoints/{quote(checkpoint_id, safe="")}')

    def get_recovery_operation(self, operation_id: str) -> Dict[str, Any]:
        return self._t.request("GET", f'/v1/sandbox-recovery/operations/{quote(operation_id, safe="")}')

    def get_backup_settings(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request("GET", f'/v1/sandbox/{quote(sandbox_id, safe="")}/backup-settings')

    def update_backup_policy(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("PUT", f'/v1/sandbox/{quote(sandbox_id, safe="")}/backup-policy', json_body=kwargs)

    def list_checkpoints(self, sandbox_id: str = "") -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox-recovery/checkpoints", params={"sandbox_id": sandbox_id})

    def estimate_recovery_cost(self) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox-recovery/estimate")

    def with_checkpoint(self, sandbox_id: str, idempotency_key: str, action: Callable[[], T], *, timeout: float = 600, retention_seconds: int = 0) -> T:
        """Run action only after a durable filesystem checkpoint. Fail closed."""
        operation = self.capture_checkpoint(sandbox_id, idempotency_key=idempotency_key, retention_seconds=retention_seconds)
        deadline = time.monotonic() + timeout
        while operation.get("state") != "completed":
            if operation.get("state") in ("failed", "error", "terminated"):
                raise RuntimeError("Checkpoint protection failed")
            if time.monotonic() >= deadline:
                raise TimeoutError("Checkpoint protection timed out")
            time.sleep(1)
            operation = self.get_recovery_operation(operation.get("operation_id") or operation["operationId"])
        if not (operation.get("checkpoint_id") or operation.get("checkpointId")):
            raise RuntimeError("Completed operation has no checkpoint")
        return action()

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/sandbox", json_body=kwargs)

    def get_overview(self) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox/overview")

    def list_instances(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox/instances", params=kwargs)

    def get_instance(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request("GET", _sandbox_instance_path(sandbox_id))

    def destroy(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/sandbox/{_q(session_id)}"
        )

    def recreate(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/sandbox/recreate", json_body=kwargs)

    def get_stats(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/stats"
        )

    def list_executions(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/sandbox/{_q(sandbox_id)}/executions",
            params=kwargs,
        )

    def list_events(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/sandbox/{_q(sandbox_id)}/events",
            params=kwargs,
        )

    def stop(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST", f"/v1/sandbox/{_q(sandbox_id)}/stop", json_body={}
        )

    def revive(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST", f"/v1/sandbox/{_q(sandbox_id)}/revive", json_body={}
        )

    def terminate(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/terminate",
            json_body={},
        )

    def list_templates(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox/templates", params=kwargs)

    def get_template(self, template_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/sandbox/templates/{_q(template_id)}"
        )

    def expose_port(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/sandbox/{_q(session_id)}/ports",
            json_body=kwargs,
        )

    def unexpose_port(self, session_id: str, port: int) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/sandbox/{_q(session_id)}/ports/{port}"
        )

    def list_exposed_ports(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/ports"
        )

    def detect_listening_ports(self, session_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/ports/detect"
        )

    def get_spawn_tree(self, tree_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "GET", f"/v1/agents/spawn-trees/{_q(tree_id)}"
            ),
        )

    def list_spawn_nodes(self, session_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "GET",
                f"/v1/agents/sessions/{_q(session_id)}/spawn-nodes",
                params=_without_tenant_fields(kwargs),
            ),
        )

    def update_auto_intervals(self, sandbox_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"/v1/sandbox/instances/{_q(sandbox_id)}/auto-intervals",
                json_body=_without_tenant_fields(kwargs),
            ),
        )

    def start(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST", f"/v1/sandbox/instances/{_q(sandbox_id)}/start"
            ),
        )

    def archive(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST", f"/v1/sandbox/instances/{_q(sandbox_id)}/archive"
            ),
        )

    def delete(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "DELETE", f"/v1/sandbox/instances/{_q(sandbox_id)}"
            ),
        )

    def recover(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST", f"/v1/sandbox/instances/{_q(sandbox_id)}/recover"
            ),
        )


class _Lifecycle:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def provision(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/provision",
            json_body=kwargs,
        )

    def sleep(self, agent_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/sleep", json_body={}
        )

    def wake(self, agent_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/wake", json_body={}
        )


class _Memories:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def setup(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/agents/memory/setup", json_body=kwargs)

    def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/memories",
            params=kwargs,
        )

    def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/memories",
            json_body=kwargs,
        )

    def update(self, memory_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "PATCH",
            f"/v1/agents/memories/{_q(memory_id)}",
            json_body=kwargs,
        )

    def deactivate(self, memory_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/memories/{_q(memory_id)}/deactivate",
            json_body={},
        )

    def delete(self, memory_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/agents/memories/{_q(memory_id)}"
        )


class _Deployments:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/deploy",
            json_body=kwargs,
        )

    def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/deployments",
            params=kwargs,
        )

    def get(self, deployment_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/deployments/{_q(deployment_id)}"
        )

    def update(self, deployment_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "PATCH",
            f"/v1/deployments/{_q(deployment_id)}",
            json_body=kwargs,
        )

    def create_key(self, deployment_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/deployments/{_q(deployment_id)}/keys",
            json_body=kwargs,
        )

    def list_keys(self, deployment_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/deployments/{_q(deployment_id)}/keys"
        )

    def revoke_key(self, key_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/deployments/keys/{_q(key_id)}"
        )

    def list_invocations(self, deployment_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/deployments/{_q(deployment_id)}/invocations",
            params=kwargs,
        )


class _Triggers:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/triggers",
            json_body=kwargs,
        )

    def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/triggers",
            params=kwargs,
        )

    def get(self, trigger_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/agent-triggers/{_q(trigger_id)}"
        )

    def update(self, trigger_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "PATCH",
            f"/v1/agent-triggers/{_q(trigger_id)}",
            json_body=kwargs,
        )

    def delete(self, trigger_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/agent-triggers/{_q(trigger_id)}"
        )

    def test(self, trigger_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agent-triggers/{_q(trigger_id)}/test",
            json_body=kwargs,
        )

    def list_executions(self, trigger_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/agent-triggers/{_q(trigger_id)}/executions",
            params=kwargs,
        )


class _Links:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, source_agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(source_agent_id)}/links",
            json_body=kwargs,
        )

    def list(self, agent_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}/links"
        )

    def delete(self, link_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/agent-links/{_q(link_id)}"
        )


class _Channels:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def bind(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/channels",
            json_body=kwargs,
        )

    def unbind(self, agent_id: str, channel_config_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE",
            f"/v1/agents/{_q(agent_id)}/channels/"
            f"{_q(channel_config_id)}",
        )

    def list(self, agent_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}/channels"
        )


class _Crons:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/sandbox/crons", json_body=kwargs)

    def update(self, cron_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "PATCH",
            f"/v1/sandbox/crons/{_q(cron_id)}",
            json_body=kwargs,
        )

    def delete(self, cron_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/sandbox/crons/{_q(cron_id)}"
        )

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox/crons", params=kwargs)


class _Webhooks:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/sandbox/webhooks", json_body=kwargs)

    def delete(self, webhook_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/sandbox/webhooks/{_q(webhook_id)}"
        )

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/sandbox/webhooks", params=kwargs)

    def list_trigger_history(self, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "GET",
                "/v1/sandbox/triggers",
                params=_without_tenant_fields(kwargs),
            ),
        )


class _GitHub:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def list_installations(self) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/integrations/github/installations")

    def remove_installation(self, installation_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE",
            f"/v1/integrations/github/installations/{_q(installation_id)}",
        )

    def link_installation(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST", "/v1/integrations/github/installations/link", json_body=kwargs
        )

    def list_repositories(self, installation_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/integrations/github/installations/"
            f"{_q(installation_id)}/repos",
        )

    def list_branches(
        self, installation_id: str, owner: str, repo: str
    ) -> Dict[str, Any]:
        return self._t.request(
            "GET",
            f"/v1/integrations/github/installations/"
            f"{_q(installation_id)}/repos/{_q(owner)}/"
            f"{_q(repo)}/branches",
        )


class _SSHKeys:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def add(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/settings/ssh-keys", json_body=kwargs)

    def list(self) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/settings/ssh-keys")

    def delete(self, key_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE", f"/v1/settings/ssh-keys/{_q(key_id)}"
        )

    def grant_sandbox_access(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/ssh/access",
            json_body=kwargs,
        )

    def revoke_sandbox_access(self, sandbox_id: str, user_id: str) -> Dict[str, Any]:
        return self._t.request(
            "DELETE",
            f"/v1/sandbox/{_q(sandbox_id)}/ssh/access/"
            f"{_q(user_id)}",
        )

    def get_sandbox_info(self, sandbox_id: str) -> Dict[str, Any]:
        return self._t.request(
            "GET", f"/v1/sandbox/{_q(sandbox_id)}/ssh/info"
        )


# ---------------------------------------------------------------------------
# Async sub-resources
# ---------------------------------------------------------------------------

class _AsyncSessions:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/agents/sessions",
            json_body=_without_tenant_fields(kwargs),
        )

    async def get(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agents/sessions/{_q(session_id)}"
        )

    async def list(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            "/v1/agents/sessions",
            params=_without_tenant_fields(kwargs),
        )

    async def run_turn(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/turns",
            json_body=_without_tenant_fields(kwargs),
        )

    async def run_turn_stream(
        self, session_id: str, **kwargs: Any
    ) -> Iterator[Dict[str, Any]]:
        async for event in self._t.stream(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/turns/stream",
            json_body=_without_tenant_fields(kwargs),
        ):
            yield event

    async def steer(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/steer",
            json_body=_without_tenant_fields(kwargs),
        )

    async def cancel(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/cancel",
            json_body={},
        )

    async def complete(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/complete",
            json_body={},
        )


class _AsyncReviews:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def submit(self, review_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/reviews/{_q(review_id)}/submit",
            json_body=_without_tenant_fields(kwargs),
        )

    async def get(self, review_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agents/reviews/{_q(review_id)}"
        )

    async def list(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            "/v1/agents/reviews",
            params=_without_tenant_fields(kwargs),
        )


class _AsyncSandboxFS:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def list(
        self, sandbox_id: str, path: Optional[str] = None
    ) -> dict[str, Any]:
        request_path = f"{_sandbox_instance_path(sandbox_id)}/fs/list"
        if path:
            request_path = f"{request_path}?path={_q(path)}"
        return cast(dict[str, Any], await self._t.request("GET", request_path))

    async def upload(
        self,
        sandbox_id: str,
        path: str,
        content: Union[bytes, str],
    ) -> dict[str, Any]:
        raw_body = content.encode("utf-8") if isinstance(content, str) else content
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/upload?path={_q(path)}",
                raw_body=raw_body,
            ),
        )

    async def download(self, sandbox_id: str, path: str) -> bytes:
        return await self._t._request_bytes(
            "GET",
            f"{_sandbox_instance_path(sandbox_id)}/fs/download?path={_q(path)}",
        )

    async def mkdir(
        self,
        sandbox_id: str,
        path: str,
        mode: Optional[str] = None,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/mkdir",
                json_body=_without_none({"path": path, "mode": mode}),
            ),
        )

    async def delete(
        self,
        sandbox_id: str,
        path: str,
        recursive: bool = False,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/delete",
                json_body={"path": path, "recursive": recursive},
            ),
        )

    async def move(
        self,
        sandbox_id: str,
        source: str,
        destination: str,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/move",
                json_body={"source": source, "destination": destination},
            ),
        )

    async def set_permissions(
        self,
        sandbox_id: str,
        path: str,
        *,
        mode: Optional[str] = None,
        owner: Optional[str] = None,
        group: Optional[str] = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {"path": path, "mode": mode, "owner": owner, "group": group}
        )
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/fs/permissions",
                json_body=body,
            ),
        )


class _AsyncSandboxProcess:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create_session(
        self,
        sandbox_id: str,
        session_id: Optional[str] = None,
    ) -> dict[str, Any]:
        body = {"session_id": session_id} if session_id else {}
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/process/sessions",
                json_body=body,
            ),
        )

    async def list_sessions(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET",
                f"{_sandbox_instance_path(sandbox_id)}/process/sessions",
            ),
        )

    async def delete_session(
        self, sandbox_id: str, session_id: str
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "DELETE",
                _sandbox_session_path(sandbox_id, session_id),
            ),
        )

    async def execute_session_command(
        self,
        sandbox_id: str,
        session_id: str,
        command: str,
        *,
        run_async: bool = False,
        timeout_seconds: Optional[int] = None,
        env: Optional[dict[str, str]] = None,
        cwd: Optional[str] = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {
                "command": command,
                "run_async": run_async,
                "timeout_seconds": timeout_seconds,
                "env": env,
                "cwd": cwd,
            }
        )
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_session_path(sandbox_id, session_id)}/exec",
                json_body=body,
                read_timeout=None if run_async else _exec_read_timeout(timeout_seconds),
            ),
        )

    async def get_command_status(
        self,
        sandbox_id: str,
        session_id: str,
        command_id: str,
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET",
                f"{_sandbox_session_path(sandbox_id, session_id)}/commands/"
                f"{_q(command_id)}",
            ),
        )

    async def get_command_logs(
        self,
        sandbox_id: str,
        session_id: str,
        command_id: str,
    ) -> str:
        return await self._t._request_text(
            "GET",
            f"{_sandbox_session_path(sandbox_id, session_id)}/commands/"
            f"{_q(command_id)}/logs",
        )


class _AsyncSandboxes:
    fs: _AsyncSandboxFS
    process: _AsyncSandboxProcess

    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport
        self.fs = _AsyncSandboxFS(transport)
        self.process = _AsyncSandboxProcess(transport)

    async def with_backup_policy(self, sandbox_id: str, idempotency_key: str, action: Callable[[], Awaitable[T]]) -> Dict[str, Any]:
        settings = await self.get_backup_settings(sandbox_id)
        policy = settings.get("policy", {})
        protection, reason = "skipped", None
        if policy.get("enabled") and (policy.get("before_risky_action") or policy.get("beforeRiskyAction")):
            try:
                async def protected() -> None:
                    return None
                await self.with_checkpoint(sandbox_id, idempotency_key, protected)
                protection = "durable"
            except Exception as error:
                if policy.get("required"):
                    raise
                protection, reason = "failed", str(error)
        # The action is outside the protection try/except: never replay it.
        return {"result": await action(), "protection": protection, "protection_error": reason}

    async def fork(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", f'/v1/sandbox/{quote(sandbox_id, safe="")}/fork', json_body=kwargs)

    async def capture_checkpoint(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", f'/v1/sandbox/{quote(sandbox_id, safe="")}/checkpoints', json_body=kwargs)

    async def restore_checkpoint(self, checkpoint_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", f'/v1/sandbox-recovery/checkpoints/{quote(checkpoint_id, safe="")}/restore', json_body=kwargs)

    async def delete_checkpoint(self, checkpoint_id: str) -> Dict[str, Any]:
        return await self._t.request("DELETE", f'/v1/sandbox-recovery/checkpoints/{quote(checkpoint_id, safe="")}')

    async def get_recovery_operation(self, operation_id: str) -> Dict[str, Any]:
        return await self._t.request("GET", f'/v1/sandbox-recovery/operations/{quote(operation_id, safe="")}')

    async def get_backup_settings(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request("GET", f'/v1/sandbox/{quote(sandbox_id, safe="")}/backup-settings')

    async def update_backup_policy(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("PUT", f'/v1/sandbox/{quote(sandbox_id, safe="")}/backup-policy', json_body=kwargs)

    async def list_checkpoints(self, sandbox_id: str = "") -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/sandbox-recovery/checkpoints", params={"sandbox_id": sandbox_id})

    async def estimate_recovery_cost(self) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/sandbox-recovery/estimate")

    async def with_checkpoint(self, sandbox_id: str, idempotency_key: str, action: Callable[[], Awaitable[T]], *, timeout: float = 600, retention_seconds: int = 0) -> T:
        """Run action only after a durable filesystem checkpoint. Fail closed."""
        operation = await self.capture_checkpoint(sandbox_id, idempotency_key=idempotency_key, retention_seconds=retention_seconds)
        deadline = time.monotonic() + timeout
        while operation.get("state") != "completed":
            if operation.get("state") in ("failed", "error", "terminated"):
                raise RuntimeError("Checkpoint protection failed")
            if time.monotonic() >= deadline:
                raise TimeoutError("Checkpoint protection timed out")
            await asyncio.sleep(1)
            operation = await self.get_recovery_operation(operation.get("operation_id") or operation["operationId"])
        if not (operation.get("checkpoint_id") or operation.get("checkpointId")):
            raise RuntimeError("Completed operation has no checkpoint")
        return await action()

    async def create(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST", "/v1/sandbox", json_body=_without_tenant_fields(kwargs)
        )

    async def get_overview(self) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/sandbox/overview")

    async def list_instances(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET", "/v1/sandbox/instances", params=_without_tenant_fields(kwargs)
        )

    async def get_instance(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request("GET", _sandbox_instance_path(sandbox_id))

    async def destroy(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/sandbox/{_q(session_id)}"
        )

    async def recreate(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/sandbox/recreate",
            json_body=_without_tenant_fields(kwargs),
        )

    async def get_stats(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/stats"
        )

    async def list_executions(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/sandbox/{_q(sandbox_id)}/executions",
            params=_without_tenant_fields(kwargs),
        )

    async def list_events(self, sandbox_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/sandbox/{_q(sandbox_id)}/events",
            params=_without_tenant_fields(kwargs),
        )

    async def stop(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/stop",
            json_body={},
        )

    async def revive(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/revive",
            json_body={},
        )

    async def terminate(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/terminate",
            json_body={},
        )

    async def list_templates(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET", "/v1/sandbox/templates", params=_without_tenant_fields(kwargs)
        )

    async def get_template(self, template_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/sandbox/templates/{_q(template_id)}"
        )

    async def expose_port(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/sandbox/{_q(session_id)}/ports",
            json_body=_without_tenant_fields(kwargs),
        )

    async def unexpose_port(self, session_id: str, port: int) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/sandbox/{_q(session_id)}/ports/{port}"
        )

    async def list_exposed_ports(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/ports"
        )

    async def detect_listening_ports(self, session_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/sandbox/{_q(session_id)}/ports/detect"
        )

    async def get_spawn_tree(self, tree_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET", f"/v1/agents/spawn-trees/{_q(tree_id)}"
            ),
        )

    async def list_spawn_nodes(self, session_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET",
                f"/v1/agents/sessions/{_q(session_id)}/spawn-nodes",
                params=_without_tenant_fields(kwargs),
            ),
        )

    async def update_auto_intervals(
        self, sandbox_id: str, **kwargs: Any
    ) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"{_sandbox_instance_path(sandbox_id)}/auto-intervals",
                json_body=_without_tenant_fields(kwargs),
            ),
        )

    async def start(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request("POST", f"{_sandbox_instance_path(sandbox_id)}/start"),
        )

    async def archive(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST", f"{_sandbox_instance_path(sandbox_id)}/archive"
            ),
        )

    async def delete(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request("DELETE", _sandbox_instance_path(sandbox_id)),
        )

    async def recover(self, sandbox_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST", f"{_sandbox_instance_path(sandbox_id)}/recover"
            ),
        )


class _AsyncLifecycle:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def provision(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/provision",
            json_body=_without_tenant_fields(kwargs),
        )

    async def sleep(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/sleep", json_body={}
        )

    async def wake(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/wake", json_body={}
        )


class _AsyncMemories:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def setup(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/agents/memory/setup",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/memories",
            params=_without_tenant_fields(kwargs),
        )

    async def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/memories",
            json_body=_without_tenant_fields(kwargs),
        )

    async def update(self, memory_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "PATCH",
            f"/v1/agents/memories/{_q(memory_id)}",
            json_body=_without_tenant_fields(kwargs),
        )

    async def deactivate(self, memory_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/memories/{_q(memory_id)}/deactivate",
            json_body={},
        )

    async def delete(self, memory_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/agents/memories/{_q(memory_id)}"
        )


class _AsyncDeployments:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/deploy",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/deployments",
            params=_without_tenant_fields(kwargs),
        )

    async def get(self, deployment_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/deployments/{_q(deployment_id)}"
        )

    async def update(self, deployment_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "PATCH",
            f"/v1/deployments/{_q(deployment_id)}",
            json_body=_without_tenant_fields(kwargs),
        )

    async def create_key(self, deployment_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/deployments/{_q(deployment_id)}/keys",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list_keys(self, deployment_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/deployments/{_q(deployment_id)}/keys"
        )

    async def revoke_key(self, key_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/deployments/keys/{_q(key_id)}"
        )

    async def list_invocations(
        self, deployment_id: str, **kwargs: Any
    ) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/deployments/{_q(deployment_id)}/invocations",
            params=_without_tenant_fields(kwargs),
        )


class _AsyncTriggers:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/triggers",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/agents/{_q(agent_id)}/triggers",
            params=_without_tenant_fields(kwargs),
        )

    async def get(self, trigger_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agent-triggers/{_q(trigger_id)}"
        )

    async def update(self, trigger_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "PATCH",
            f"/v1/agent-triggers/{_q(trigger_id)}",
            json_body=_without_tenant_fields(kwargs),
        )

    async def delete(self, trigger_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/agent-triggers/{_q(trigger_id)}"
        )

    async def test(self, trigger_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agent-triggers/{_q(trigger_id)}/test",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list_executions(
        self, trigger_id: str, **kwargs: Any
    ) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/agent-triggers/{_q(trigger_id)}/executions",
            params=_without_tenant_fields(kwargs),
        )


class _AsyncLinks:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, source_agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(source_agent_id)}/links",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}/links"
        )

    async def delete(self, link_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/agent-links/{_q(link_id)}"
        )


class _AsyncChannels:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def bind(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/channels",
            json_body=_without_tenant_fields(kwargs),
        )

    async def unbind(
        self, agent_id: str, channel_config_id: str
    ) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE",
            f"/v1/agents/{_q(agent_id)}/channels/"
            f"{_q(channel_config_id)}",
        )

    async def list(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}/channels"
        )


class _AsyncCrons:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/sandbox/crons",
            json_body=_without_tenant_fields(kwargs),
        )

    async def update(self, cron_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "PATCH",
            f"/v1/sandbox/crons/{_q(cron_id)}",
            json_body=_without_tenant_fields(kwargs),
        )

    async def delete(self, cron_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/sandbox/crons/{_q(cron_id)}"
        )

    async def list(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET", "/v1/sandbox/crons", params=_without_tenant_fields(kwargs)
        )


class _AsyncWebhooks:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/sandbox/webhooks",
            json_body=_without_tenant_fields(kwargs),
        )

    async def delete(self, webhook_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/sandbox/webhooks/{_q(webhook_id)}"
        )

    async def list(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "GET", "/v1/sandbox/webhooks", params=_without_tenant_fields(kwargs)
        )

    async def list_trigger_history(self, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET",
                "/v1/sandbox/triggers",
                params=_without_tenant_fields(kwargs),
            ),
        )


class _AsyncGitHub:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def list_installations(self) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/integrations/github/installations")

    async def remove_installation(self, installation_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE",
            f"/v1/integrations/github/installations/{_q(installation_id)}",
        )

    async def link_installation(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/integrations/github/installations/link",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list_repositories(self, installation_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/integrations/github/installations/"
            f"{_q(installation_id)}/repos",
        )

    async def list_branches(
        self, installation_id: str, owner: str, repo: str
    ) -> Dict[str, Any]:
        return await self._t.request(
            "GET",
            f"/v1/integrations/github/installations/"
            f"{_q(installation_id)}/repos/{_q(owner)}/"
            f"{_q(repo)}/branches",
        )


class _AsyncSSHKeys:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def add(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/settings/ssh-keys",
            json_body=_without_tenant_fields(kwargs),
        )

    async def list(self) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/settings/ssh-keys")

    async def delete(self, key_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/settings/ssh-keys/{_q(key_id)}"
        )

    async def grant_sandbox_access(
        self, sandbox_id: str, **kwargs: Any
    ) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/sandbox/{_q(sandbox_id)}/ssh/access",
            json_body=_without_tenant_fields(kwargs),
        )

    async def revoke_sandbox_access(
        self, sandbox_id: str, user_id: str
    ) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE",
            f"/v1/sandbox/{_q(sandbox_id)}/ssh/access/"
            f"{_q(user_id)}",
        )

    async def get_sandbox_info(self, sandbox_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/sandbox/{_q(sandbox_id)}/ssh/info"
        )


# ---------------------------------------------------------------------------
# Main agents resource
# ---------------------------------------------------------------------------

class Agents:
    """Sync agents resource."""

    sessions: _Sessions
    reviews: _Reviews
    sandboxes: _Sandboxes
    lifecycle: _Lifecycle
    memories: _Memories
    deployments: _Deployments
    triggers: _Triggers
    links: _Links
    channels: _Channels
    crons: _Crons
    webhooks: _Webhooks
    github: _GitHub
    ssh_keys: _SSHKeys

    def __init__(self, transport: Transport) -> None:
        self._t = transport
        self.sessions = _Sessions(transport)
        self.reviews = _Reviews(transport)
        self.sandboxes = _Sandboxes(transport)
        self.lifecycle = _Lifecycle(transport)
        self.memories = _Memories(transport)
        self.deployments = _Deployments(transport)
        self.triggers = _Triggers(transport)
        self.links = _Links(transport)
        self.channels = _Channels(transport)
        self.crons = _Crons(transport)
        self.webhooks = _Webhooks(transport)
        self.github = _GitHub(transport)
        self.ssh_keys = _SSHKeys(transport)

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        """Create an agent."""
        return self._t.request("POST", "/v1/agents", json_body=kwargs)

    def get(self, agent_id: str) -> Dict[str, Any]:
        """Get an agent by ID."""
        return self._t.request("GET", f"/v1/agents/{_q(agent_id)}")

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        """List agents."""
        return self._t.request("GET", "/v1/agents", params=kwargs)

    def update(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        """Update an agent."""
        return self._t.request(
            "PATCH", f"/v1/agents/{_q(agent_id)}", json_body=kwargs
        )

    def delete(self, agent_id: str) -> Dict[str, Any]:
        """Delete an agent."""
        return self._t.request(
            "DELETE", f"/v1/agents/{_q(agent_id)}"
        )

    def import_from_opencode(self, **kwargs: Any) -> Dict[str, Any]:
        """Import an agent from Opencode format."""
        return self._t.request("POST", "/v1/agents/import/opencode", json_body=kwargs)

    def export_to_opencode(self, agent_id: str) -> Dict[str, Any]:
        """Export an agent to Opencode format."""
        return self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}/export/opencode"
        )


# ---------------------------------------------------------------------------
# Async variant using the same pattern with the async transport.
# ---------------------------------------------------------------------------

class AsyncAgents:
    """Async agents resource.

    Mirrors the sync API. Sub-resources return raw dicts (same as sync).
    """

    sessions: _AsyncSessions
    reviews: _AsyncReviews
    sandboxes: _AsyncSandboxes
    lifecycle: _AsyncLifecycle
    memories: _AsyncMemories
    deployments: _AsyncDeployments
    triggers: _AsyncTriggers
    links: _AsyncLinks
    channels: _AsyncChannels
    crons: _AsyncCrons
    webhooks: _AsyncWebhooks
    github: _AsyncGitHub
    ssh_keys: _AsyncSSHKeys

    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport
        self.sessions = _AsyncSessions(transport)
        self.reviews = _AsyncReviews(transport)
        self.sandboxes = _AsyncSandboxes(transport)
        self.lifecycle = _AsyncLifecycle(transport)
        self.memories = _AsyncMemories(transport)
        self.deployments = _AsyncDeployments(transport)
        self.triggers = _AsyncTriggers(transport)
        self.links = _AsyncLinks(transport)
        self.channels = _AsyncChannels(transport)
        self.crons = _AsyncCrons(transport)
        self.webhooks = _AsyncWebhooks(transport)
        self.github = _AsyncGitHub(transport)
        self.ssh_keys = _AsyncSSHKeys(transport)

    async def create(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/agents", json_body=kwargs)

    async def get(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "GET", f"/v1/agents/{_q(agent_id)}"
        )

    async def list(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/agents", params=kwargs)

    async def update(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "PATCH", f"/v1/agents/{_q(agent_id)}", json_body=kwargs
        )

    async def delete(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "DELETE", f"/v1/agents/{_q(agent_id)}"
        )

    async def create_session(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/agents/sessions", json_body=kwargs)

    async def run_turn(self, session_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/sessions/{_q(session_id)}/turns",
            json_body=kwargs,
        )

    async def provision(self, agent_id: str, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            f"/v1/agents/{_q(agent_id)}/provision",
            json_body=kwargs,
        )

    async def sleep(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/sleep", json_body={}
        )

    async def wake(self, agent_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST", f"/v1/agents/{_q(agent_id)}/wake", json_body={}
        )
