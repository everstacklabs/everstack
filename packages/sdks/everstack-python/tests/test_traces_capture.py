"""Stack traces in capture_exception and the span helper."""

import asyncio
from typing import Any, Dict, List

import pytest

from everstack.resources.traces import (
    AsyncTraces,
    Traces,
    _MAX_STACKTRACE_BYTES,
    _issue_metadata,
)


class _FakeTransport:
    def __init__(self) -> None:
        self.bodies: List[Dict[str, Any]] = []

    def request(self, method: str, path: str, json_body: Dict[str, Any] = None, **_: Any) -> Dict[str, Any]:
        self.bodies.append(json_body or {})
        return {}


class _FakeAsyncTransport(_FakeTransport):
    async def request(self, method: str, path: str, json_body: Dict[str, Any] = None, **_: Any) -> Dict[str, Any]:  # type: ignore[override]
        self.bodies.append(json_body or {})
        return {}


def _charge() -> None:
    raise ValueError("card declined")


def test_capture_exception_sends_type_and_traceback() -> None:
    t = _FakeTransport()
    try:
        _charge()
    except ValueError as e:
        Traces(t).capture_exception(e, provider="openai", context={"order": "42"})
    md = t.bodies[0]["metadata"]
    assert md["error.type"] == "ValueError"
    assert md["exception.type"] == "ValueError"
    st = md["exception.stacktrace"]
    assert st.startswith("Traceback (most recent call last):")
    assert "in _charge" in st
    assert st.endswith("ValueError: card declined")
    assert md["llm.provider"] == "openai" and md["order"] == "42"


def test_capture_exception_without_traceback() -> None:
    # Never raised, so no frames: the exception line alone.
    md = _issue_metadata(RuntimeError("boom"), None, None, None)
    assert md is not None
    assert md["exception.stacktrace"] == "RuntimeError: boom"


def test_capture_message_has_no_stacktrace() -> None:
    t = _FakeTransport()
    Traces(t).capture_message("plain failure")
    assert "exception.stacktrace" not in (t.bodies[0].get("metadata") or {})


def test_stacktrace_truncated_to_16kb_keeping_the_end() -> None:
    # Python folds repeated frames, so the size comes from a long cause.
    try:
        try:
            raise ValueError("y" * 20000)
        except ValueError as cause:
            raise KeyError("missing") from cause
    except KeyError as e:
        md = _issue_metadata(e, None, None, None)
    assert md is not None
    st = md["exception.stacktrace"]
    assert len(st.encode("utf-8")) <= _MAX_STACKTRACE_BYTES
    assert st.startswith("... (truncated)\n")
    assert "y" * 100 not in st.split("\n")[1]
    assert st.endswith("KeyError: 'missing'")


def test_span_helper_records_traceback_without_mutating_metadata() -> None:
    t = _FakeTransport()
    caller_md = {"route": "/pay"}
    with pytest.raises(ValueError):
        with Traces(t).span(trace_id="tr", name="charge", metadata=caller_md):
            _charge()
    body = t.bodies[0]
    assert body["level"] == "ERROR"
    assert body["metadata"]["route"] == "/pay"
    assert body["metadata"]["exception.stacktrace"].endswith("ValueError: card declined")
    assert caller_md == {"route": "/pay"}


def test_span_helper_success_has_no_stacktrace() -> None:
    t = _FakeTransport()
    with Traces(t).span(trace_id="tr", name="ok"):
        pass
    assert "exception.stacktrace" not in (t.bodies[0].get("metadata") or {})


def test_async_capture_and_span() -> None:
    t = _FakeAsyncTransport()
    traces = AsyncTraces(t)  # type: ignore[arg-type]

    async def run() -> None:
        try:
            _charge()
        except ValueError as e:
            await traces.capture_exception(e)
        with pytest.raises(ValueError):
            async with traces.span(trace_id="tr", name="charge"):
                _charge()

    asyncio.run(run())
    assert t.bodies[0]["metadata"]["exception.stacktrace"].endswith("ValueError: card declined")
    assert t.bodies[1]["metadata"]["exception.stacktrace"].endswith("ValueError: card declined")
