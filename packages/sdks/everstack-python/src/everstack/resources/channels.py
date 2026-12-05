"""Top-level channel binding resource."""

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


def _as_dict(data: Any) -> dict[str, Any]:
    return cast(dict[str, Any], data)


def _channel_path(channel_id: str) -> str:
    return f"/v1/channels/{quote(channel_id, safe='')}"


class Channels:
    """Synchronous top-level channel binding operations."""

    def __init__(self, transport: Transport) -> None:
        self._transport = transport

    def create(self, **kwargs: Any) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "POST",
                "/v1/channels",
                json_body=_without_tenant_fields(kwargs),
            )
        )

    def get(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(self._transport.request("GET", _channel_path(channel_id)))

    def update(self, channel_id: str, **kwargs: Any) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "PATCH",
                _channel_path(channel_id),
                json_body=_without_tenant_fields(kwargs),
            )
        )

    def delete(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(self._transport.request("DELETE", _channel_path(channel_id)))

    def list(self, **params: Any) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "GET",
                "/v1/channels",
                params=_without_tenant_fields(params),
            )
        )

    def test(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "POST",
                f"{_channel_path(channel_id)}/test",
                json_body={},
            )
        )

    def list_statuses(self) -> dict[str, Any]:
        return _as_dict(self._transport.request("GET", "/v1/channels/statuses"))

    def list_sessions(self, channel_id: str, **params: Any) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "GET",
                f"{_channel_path(channel_id)}/sessions",
                params=_without_tenant_fields(params),
            )
        )

    def list_platform_channels(self, channel_config_id: str) -> dict[str, Any]:
        return _as_dict(
            self._transport.request(
                "GET",
                f"{_channel_path(channel_config_id)}/platform-channels",
            )
        )


class AsyncChannels:
    """Asynchronous top-level channel binding operations."""

    def __init__(self, transport: AsyncTransport) -> None:
        self._transport = transport

    async def create(self, **kwargs: Any) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "POST",
                "/v1/channels",
                json_body=_without_tenant_fields(kwargs),
            )
        )

    async def get(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(await self._transport.request("GET", _channel_path(channel_id)))

    async def update(self, channel_id: str, **kwargs: Any) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "PATCH",
                _channel_path(channel_id),
                json_body=_without_tenant_fields(kwargs),
            )
        )

    async def delete(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request("DELETE", _channel_path(channel_id))
        )

    async def list(self, **params: Any) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "GET",
                "/v1/channels",
                params=_without_tenant_fields(params),
            )
        )

    async def test(self, channel_id: str) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "POST",
                f"{_channel_path(channel_id)}/test",
                json_body={},
            )
        )

    async def list_statuses(self) -> dict[str, Any]:
        return _as_dict(await self._transport.request("GET", "/v1/channels/statuses"))

    async def list_sessions(self, channel_id: str, **params: Any) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "GET",
                f"{_channel_path(channel_id)}/sessions",
                params=_without_tenant_fields(params),
            )
        )

    async def list_platform_channels(self, channel_config_id: str) -> dict[str, Any]:
        return _as_dict(
            await self._transport.request(
                "GET",
                f"{_channel_path(channel_config_id)}/platform-channels",
            )
        )
