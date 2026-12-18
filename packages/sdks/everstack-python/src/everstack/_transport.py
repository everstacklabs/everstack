"""HTTP transport layer for the Everstack SDK."""

from __future__ import annotations

import json
import os
from typing import Any, AsyncIterator, Dict, Iterator, Optional

import httpx

from ._errors import (
    APIError,
    ConnectionError,
    TimeoutError,
    _raise_for_status,
)

# Deprecated: admin-only host; not reachable for customers.
GATEWAY_URL = "https://gateway.everstack.ai"

# Header names matching the Node SDK transport
_HEADER_API_KEY = "x-evs-api-key"
_HEADER_PROVIDER = "x-evs-provider"
_HEADER_ORG_ID = "x-evs-org-id"
_HEADER_USER_ID = "x-evs-user-id"



def _request_timeout(default: float, read_timeout: Optional[float]) -> Any:
    """The client's timeout, with the read timeout raised for one call when it needs longer.

    A synchronous sandbox command sends nothing back until it ends, so the read
    timeout has to outlast the command's own timeout.
    """
    if read_timeout is None or read_timeout <= default:
        return httpx.USE_CLIENT_DEFAULT
    return httpx.Timeout(default, read=read_timeout)

class Transport:
    """Sync HTTP transport backed by httpx."""

    def __init__(
        self,
        *,
        base_url: str,
        api_key: str,
        provider: Optional[str] = None,
        org_id: Optional[str] = None,
        user_id: Optional[str] = None,
        headers: Optional[Dict[str, str]] = None,
        timeout: float = 60.0,
    ) -> None:
        self._base_url = base_url.rstrip("/")
        self._timeout = timeout

        default_headers: Dict[str, str] = {
            _HEADER_API_KEY: api_key,
            "Content-Type": "application/json",
        }
        if provider:
            default_headers[_HEADER_PROVIDER] = provider
        if org_id:
            default_headers[_HEADER_ORG_ID] = org_id
        if user_id:
            default_headers[_HEADER_USER_ID] = user_id
        if headers:
            default_headers.update(headers)

        self._client = httpx.Client(
            base_url=self._base_url,
            headers=default_headers,
            timeout=httpx.Timeout(timeout),
        )

    def request(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
        raw_body: Optional[bytes] = None,
        params: Optional[Dict[str, Any]] = None,
        read_timeout: Optional[float] = None,
    ) -> Any:
        """Make a synchronous HTTP request and return the parsed JSON body."""
        response = self._request_raw(
            method,
            path,
            json_body=json_body,
            raw_body=raw_body,
            params=params,
            read_timeout=read_timeout,
        )
        return _decode_response(response, method, path)

    def _request_raw(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
        raw_body: Optional[bytes] = None,
        params: Optional[Dict[str, Any]] = None,
        read_timeout: Optional[float] = None,
    ) -> httpx.Response:
        """Make a synchronous request and return the checked raw response."""
        headers = None
        if raw_body is not None:
            headers = {"Content-Type": "application/octet-stream"}
        try:
            response = self._client.request(
                method,
                path,
                json=_clean_request_body(json_body) if raw_body is None else None,
                content=raw_body,
                params=_clean_params(params),
                headers=headers,
                timeout=_request_timeout(self._timeout, read_timeout),
            )
        except httpx.TimeoutException as exc:
            raise TimeoutError(str(exc)) from exc
        except httpx.ConnectError as exc:
            raise ConnectionError(str(exc)) from exc

        _check_status(response)
        return response

    def _request_bytes(
        self,
        method: str,
        path: str,
        *,
        params: Optional[Dict[str, Any]] = None,
    ) -> bytes:
        """Make a synchronous request and return raw response bytes."""
        return self._request_raw(method, path, params=params).content

    def _request_text(
        self,
        method: str,
        path: str,
        *,
        params: Optional[Dict[str, Any]] = None,
    ) -> str:
        """Make a synchronous request and return response text."""
        return self._request_raw(method, path, params=params).text

    def stream(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
    ) -> Iterator[Dict[str, Any]]:
        """Make a streaming request and yield parsed SSE/JSON-line events."""
        try:
            with self._client.stream(
                method, path, json=_clean_request_body(json_body)
            ) as response:
                if response.status_code >= 400:
                    response.read()
                    _check_status(response)

                for line in response.iter_lines():
                    done, frame = _decode_stream_line(line, path)
                    if done:
                        break
                    if frame is not None:
                        yield frame
        except httpx.TimeoutException as exc:
            raise TimeoutError(str(exc)) from exc
        except httpx.ConnectError as exc:
            raise ConnectionError(str(exc)) from exc

    def close(self) -> None:
        self._client.close()


class AsyncTransport:
    """Async HTTP transport backed by httpx."""

    def __init__(
        self,
        *,
        base_url: str,
        api_key: str,
        provider: Optional[str] = None,
        org_id: Optional[str] = None,
        user_id: Optional[str] = None,
        headers: Optional[Dict[str, str]] = None,
        timeout: float = 60.0,
    ) -> None:
        self._base_url = base_url.rstrip("/")
        self._timeout = timeout

        default_headers: Dict[str, str] = {
            _HEADER_API_KEY: api_key,
            "Content-Type": "application/json",
        }
        if provider:
            default_headers[_HEADER_PROVIDER] = provider
        if org_id:
            default_headers[_HEADER_ORG_ID] = org_id
        if user_id:
            default_headers[_HEADER_USER_ID] = user_id
        if headers:
            default_headers.update(headers)

        self._client = httpx.AsyncClient(
            base_url=self._base_url,
            headers=default_headers,
            timeout=httpx.Timeout(timeout),
        )

    async def request(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
        raw_body: Optional[bytes] = None,
        params: Optional[Dict[str, Any]] = None,
        read_timeout: Optional[float] = None,
    ) -> Any:
        """Make an async HTTP request and return the parsed JSON body."""
        response = await self._request_raw(
            method,
            path,
            json_body=json_body,
            raw_body=raw_body,
            params=params,
            read_timeout=read_timeout,
        )
        return _decode_response(response, method, path)

    async def _request_raw(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
        raw_body: Optional[bytes] = None,
        params: Optional[Dict[str, Any]] = None,
        read_timeout: Optional[float] = None,
    ) -> httpx.Response:
        """Make an async request and return the checked raw response."""
        headers = None
        if raw_body is not None:
            headers = {"Content-Type": "application/octet-stream"}
        try:
            response = await self._client.request(
                method,
                path,
                json=_clean_request_body(json_body) if raw_body is None else None,
                content=raw_body,
                params=_clean_params(params),
                headers=headers,
                timeout=_request_timeout(self._timeout, read_timeout),
            )
        except httpx.TimeoutException as exc:
            raise TimeoutError(str(exc)) from exc
        except httpx.ConnectError as exc:
            raise ConnectionError(str(exc)) from exc

        _check_status(response)
        return response

    async def _request_bytes(
        self,
        method: str,
        path: str,
        *,
        params: Optional[Dict[str, Any]] = None,
    ) -> bytes:
        """Make an async request and return raw response bytes."""
        return (await self._request_raw(method, path, params=params)).content

    async def _request_text(
        self,
        method: str,
        path: str,
        *,
        params: Optional[Dict[str, Any]] = None,
    ) -> str:
        """Make an async request and return response text."""
        return (await self._request_raw(method, path, params=params)).text

    async def stream(
        self,
        method: str,
        path: str,
        *,
        json_body: Optional[Any] = None,
    ) -> AsyncIterator[Dict[str, Any]]:
        """Make a streaming request and yield parsed SSE/JSON-line events."""
        try:
            async with self._client.stream(
                method, path, json=_clean_request_body(json_body)
            ) as response:
                if response.status_code >= 400:
                    await response.aread()
                    _check_status(response)

                async for line in response.aiter_lines():
                    done, frame = _decode_stream_line(line, path)
                    if done:
                        break
                    if frame is not None:
                        yield frame
        except httpx.TimeoutException as exc:
            raise TimeoutError(str(exc)) from exc
        except httpx.ConnectError as exc:
            raise ConnectionError(str(exc)) from exc

    async def close(self) -> None:
        await self._client.aclose()


def _clean_params(params: Optional[Dict[str, Any]]) -> Optional[Dict[str, str]]:
    """Remove None values and convert to strings for query params."""
    if params is None:
        return None
    return {
        key: str(value)
        for key, value in params.items()
        if value is not None and key not in {"tenant_id", "tenantId"}
    }


def _clean_request_body(value: Any) -> Any:
    """Remove top-level tenant selectors from a request JSON object.

    The gateway takes the tenant from the API key, so a top-level
    ``tenant_id``/``tenantId`` is never sent. Nested dicts are left alone:
    they hold caller data (metadata, tool schemas, agent inputs) where a key
    of that name is legitimate. This matches the Go SDK.
    """
    if isinstance(value, dict):
        return {
            key: item for key, item in value.items() if key not in {"tenant_id", "tenantId"}
        }
    return value


def _resolve_base_url(base_url: Optional[str]) -> str:
    url = base_url or os.getenv("EVERSTACK_BASE_URL") or os.getenv("EVERSTACK_GATEWAY_URL")
    if not url:
        raise ValueError(
            "everstack: no base URL configured. Pass base_url or set EVERSTACK_BASE_URL "
            "to your gateway URL, e.g. https://<instance>.<region>.everstack.ai"
        )
    url = url.rstrip("/")
    for suffix in ("/openai/v1", "/v1"):
        if url.endswith(suffix):
            return url[: -len(suffix)]
    return url


def _decode_json(data: Any, *, unwrap: bool = True) -> Any:
    """Check error envelopes and optionally unwrap a native result object."""
    if isinstance(data, dict):
        error = data.get("error")
        # Only a body that is nothing but an error is an error envelope. A
        # Responses object also has an "error" field, set when the turn
        # failed, and that object must reach the caller intact.
        if isinstance(error, dict) and set(data) == {"error"}:
            code = error.get("code")
            raise APIError(
                str(error.get("message", "Unknown error")),
                status_code=200,
                code=str(code) if code is not None else None,
            )
        if unwrap and set(data) == {"result"} and isinstance(data["result"], dict):
            return _decode_json(data["result"])
    return data


def _check_status(response: httpx.Response) -> None:
    if response.status_code < 400:
        return
    try:
        body = response.json()
    except ValueError:
        body = {"message": response.text}
    _raise_for_status(response.status_code, body, headers=response.headers)


def _decode_response(response: httpx.Response, method: str, path: str) -> Any:
    _check_status(response)
    if response.status_code == 204:
        return None
    if method.upper() == "POST" and path == "/v1/responses":
        return _decode_response_snapshots(response.text)
    return _decode_json(response.json())


def _decode_response_snapshots(body: str) -> dict[str, Any]:
    """Return the last snapshot, checking every frame for an API error."""
    try:
        single = json.loads(body)
    except ValueError:
        single = None
    if isinstance(single, dict):
        _decode_json(single, unwrap=False)
        if "result" not in single:
            return single
        if isinstance(single["result"], dict):
            return dict(_decode_json(single["result"]))
        raise APIError("empty response stream", status_code=200)

    last = None
    for line in body.splitlines():
        if not line.strip():
            continue
        try:
            frame = json.loads(line)
        except ValueError as exc:
            raise APIError(f"invalid response body: {exc}", status_code=200) from exc
        _decode_json(frame, unwrap=False)
        if isinstance(frame, dict) and isinstance(frame.get("result"), dict):
            last = dict(_decode_json(frame["result"]))
    if last is None:
        raise APIError("empty response stream", status_code=200)
    return last


def _decode_stream_line(line: str, path: str) -> tuple[bool, Optional[dict[str, Any]]]:
    """Read SSE data or a JSON line with the same rules for both transports."""
    line = line.strip()
    if line.startswith("data:"):
        line = line[5:].strip()
        if line == "[DONE]":
            return True, None
    elif not line.startswith("{"):
        return False, None
    try:
        data = json.loads(line)
    except ValueError:
        return False, None
    data = _decode_json(data, unwrap=path != "/v1/responses")
    if not isinstance(data, dict):
        return False, None
    if path == "/openai/v1/chat/completions" and data.get("object") == "chat.completion":
        data = {
            **data,
            "object": "chat.completion.chunk",
            "choices": [
                {
                    **{k: v for k, v in choice.items() if k != "message"},
                    "delta": choice.get("message", {}),
                }
                for choice in data.get("choices", [])
            ],
        }
    return False, data
