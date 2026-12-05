"""Authenticated identity resource."""

from __future__ import annotations

from typing import Any, cast

from .._transport import AsyncTransport, Transport


class Identity:
    """Synchronous authenticated identity operations."""

    def __init__(self, transport: Transport) -> None:
        self._transport = transport

    def whoami(self) -> dict[str, Any]:
        """Return the authenticated user and organization."""
        return cast(
            dict[str, Any],
            self._transport.request("GET", "/v1/cli/whoami"),
        )


class AsyncIdentity:
    """Asynchronous authenticated identity operations."""

    def __init__(self, transport: AsyncTransport) -> None:
        self._transport = transport

    async def whoami(self) -> dict[str, Any]:
        """Return the authenticated user and organization."""
        return cast(
            dict[str, Any],
            await self._transport.request("GET", "/v1/cli/whoami"),
        )
