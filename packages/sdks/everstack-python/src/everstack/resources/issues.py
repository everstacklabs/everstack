"""Issue tracking resource."""

from __future__ import annotations

from typing import Any, cast
from urllib.parse import quote

from .._transport import AsyncTransport, Transport


def _without_tenant_fields(values: dict[str, Any]) -> dict[str, Any]:
    return {
        key: value
        for key, value in values.items()
        if key not in {"tenant_id", "tenantId"}
    }


def _without_none(values: dict[str, Any]) -> dict[str, Any]:
    return {key: value for key, value in values.items() if value is not None}


def _as_dict(data: Any) -> dict[str, Any]:
    return cast(dict[str, Any], data)


def _issue_path(fingerprint: str) -> str:
    return f"/v1/issues/{quote(fingerprint, safe='')}"


class Issues:
    """Synchronous issue tracking operations."""

    def __init__(self, transport: Transport) -> None:
        self._transport = transport

    def list(self, **params: Any) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "GET",
                "/v1/issues",
                params=_without_tenant_fields(params),
            )
        )

    def get(self, fingerprint: str, **params: Any) -> dict[str, Any]:
        """Get one issue. ``params`` are the GetIssueRequest query fields
        (``to``, ``interval``; pass ``**{"from": ...}`` for ``from``)."""
        return _as_dict(
            self._transport.request(
                "GET", _issue_path(fingerprint), params=_without_tenant_fields(params)
            )
        )

    def update_status(
        self,
        fingerprint: str,
        *,
        status: Any,
        assignee: str | None = None,
        snooze_until: Any | None = None,
        signature: str | None = None,
        title: str | None = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {
                "status": status,
                "assignee": assignee,
                "snooze_until": snooze_until,
                "signature": signature,
                "title": title,
            }
        )
        return _as_dict(
            self._transport.request(
                "POST",
                f"{_issue_path(fingerprint)}/status",
                json_body=body,
            )
        )


class AsyncIssues:
    """Asynchronous issue tracking operations."""

    def __init__(self, transport: AsyncTransport) -> None:
        self._transport = transport

    async def list(self, **params: Any) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "GET",
                "/v1/issues",
                params=_without_tenant_fields(params),
            )
        )

    async def get(self, fingerprint: str, **params: Any) -> dict[str, Any]:
        """Get one issue. ``params`` are the GetIssueRequest query fields
        (``to``, ``interval``; pass ``**{"from": ...}`` for ``from``)."""
        return _as_dict(
            await self._transport.request(
                "GET", _issue_path(fingerprint), params=_without_tenant_fields(params)
            )
        )

    async def update_status(
        self,
        fingerprint: str,
        *,
        status: Any,
        assignee: str | None = None,
        snooze_until: Any | None = None,
        signature: str | None = None,
        title: str | None = None,
    ) -> dict[str, Any]:
        body = _without_none(
            {
                "status": status,
                "assignee": assignee,
                "snooze_until": snooze_until,
                "signature": signature,
                "title": title,
            }
        )
        return _as_dict(
            await self._transport.request(
                "POST",
                f"{_issue_path(fingerprint)}/status",
                json_body=body,
            )
        )
