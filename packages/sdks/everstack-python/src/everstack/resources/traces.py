"""Traces resource — list/inspect traces, scores, performance breakdowns.

Uses the REST endpoints exposed by ``TracesService`` (annotated with
``google.api.http``). Each method maps to a single ``POST /v1/traces/...``
call; the request body is a JSON dump of the proto message and the response
is the JSON-encoded proto response.

The streaming ``ListTraces`` endpoint is intentionally not yet exposed here
— it requires server-streaming JSON handling that doesn't compose cleanly
with the sync ``requests`` transport. Use ``list_rich`` for paginated
listing instead.

Example::

    from everstack import Everstack

    client = Everstack(api_key="pk_...")

    # Paginated rich traces
    page = client.traces.list_rich(limit=50, environment="production")
    for t in page["traces"]:
        print(t["id"], t.get("totalCost"))

    # Inspect a specific trace
    tree = client.traces.get_tree(trace_id="abc123")

    # Score a trace from human review
    client.traces.scores.create(
        trace_id="abc123",
        name="quality",
        source="ANNOTATION",
        data_type="NUMERIC",
        numeric_value=0.9,
        comment="Followed the rubric.",
    )
"""

from __future__ import annotations

from typing import Any, Dict, List, Optional

from .._transport import Transport, AsyncTransport


class _Scores:
    """Score CRUD on a trace."""

    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def list(self, *, trace_id: str) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/traces/scores/list", json_body={"traceId": trace_id})

    def create(
        self,
        *,
        trace_id: str,
        name: str,
        source: str,
        data_type: str,
        numeric_value: Optional[float] = None,
        string_value: Optional[str] = None,
        boolean_value: Optional[bool] = None,
        comment: Optional[str] = None,
        observation_id: Optional[str] = None,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {
            "traceId": trace_id,
            "name": name,
            "source": source,
            "dataType": data_type,
        }
        if numeric_value is not None:
            body["numericValue"] = numeric_value
        if string_value is not None:
            body["stringValue"] = string_value
        if boolean_value is not None:
            body["booleanValue"] = boolean_value
        if comment is not None:
            body["comment"] = comment
        if observation_id is not None:
            body["observationId"] = observation_id
        return self._t.request("POST", "/v1/traces/scores", json_body=body)

    def delete(self, *, score_id: str, trace_id: str) -> Dict[str, Any]:
        return self._t.request(
            "POST",
            "/v1/traces/scores/delete",
            json_body={"scoreId": score_id, "traceId": trace_id},
        )


class _Performance:
    """Per-trace performance + resource analysis."""

    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def breakdown(
        self,
        *,
        trace_id: str,
        observation_id: Optional[str] = None,
        group_by_node: bool = False,
        group_by_type: bool = False,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"traceId": trace_id}
        if observation_id:
            body["observationId"] = observation_id
        if group_by_node:
            body["groupByNode"] = True
        if group_by_type:
            body["groupByType"] = True
        return self._t.request("POST", "/v1/traces/performance", json_body=body)

    def utilization(
        self,
        *,
        trace_id: str,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        granularity_ms: Optional[int] = None,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"traceId": trace_id}
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        if granularity_ms:
            body["granularityMs"] = granularity_ms
        return self._t.request("POST", "/v1/traces/resources", json_body=body)


class Traces:
    """Sync traces resource."""

    scores: _Scores
    performance: _Performance

    def __init__(self, transport: Transport) -> None:
        self._t = transport
        self.scores = _Scores(transport)
        self.performance = _Performance(transport)

    def get(self, *, trace_id: str) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/traces/get", json_body={"traceId": trace_id})

    def get_spans(self, *, trace_id: str) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/traces/spans", json_body={"traceId": trace_id})

    def get_tree(self, *, trace_id: str) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/traces/tree", json_body={"traceId": trace_id})

    def get_rich(self, *, trace_id: str) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/traces/rich/get", json_body={"traceId": trace_id})

    def list_rich(
        self,
        *,
        trace_ids: Optional[List[str]] = None,
        session_id: Optional[str] = None,
        user_id: Optional[str] = None,
        thread_id: Optional[str] = None,
        environment: Optional[str] = None,
        tags: Optional[List[str]] = None,
        model: Optional[str] = None,
        provider: Optional[str] = None,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        limit: int = 50,
        offset: int = 0,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"limit": limit, "offset": offset}
        if trace_ids:
            body["traceIds"] = trace_ids
        if session_id:
            body["sessionId"] = session_id
        if user_id:
            body["userId"] = user_id
        if thread_id:
            body["threadId"] = thread_id
        if environment:
            body["environment"] = environment
        if tags:
            body["tags"] = tags
        if model:
            body["model"] = model
        if provider:
            body["provider"] = provider
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        return self._t.request("POST", "/v1/traces/rich/list", json_body=body)

    def get_analytics(
        self,
        *,
        trace_ids: Optional[List[str]] = None,
        tenant_id: Optional[str] = None,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        limit: int = 50,
        offset: int = 0,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"limit": limit, "offset": offset}
        if trace_ids:
            body["traceIds"] = trace_ids
        if tenant_id:
            body["tenantId"] = tenant_id
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        return self._t.request("POST", "/v1/traces/analytics", json_body=body)


# ─────────────────────────────────────────────────────────────────────────
# Async mirror — same surface, awaitable.
# ─────────────────────────────────────────────────────────────────────────


class _AsyncScores:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def list(self, *, trace_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/traces/scores/list", json_body={"traceId": trace_id})

    async def create(
        self,
        *,
        trace_id: str,
        name: str,
        source: str,
        data_type: str,
        numeric_value: Optional[float] = None,
        string_value: Optional[str] = None,
        boolean_value: Optional[bool] = None,
        comment: Optional[str] = None,
        observation_id: Optional[str] = None,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {
            "traceId": trace_id,
            "name": name,
            "source": source,
            "dataType": data_type,
        }
        if numeric_value is not None:
            body["numericValue"] = numeric_value
        if string_value is not None:
            body["stringValue"] = string_value
        if boolean_value is not None:
            body["booleanValue"] = boolean_value
        if comment is not None:
            body["comment"] = comment
        if observation_id is not None:
            body["observationId"] = observation_id
        return await self._t.request("POST", "/v1/traces/scores", json_body=body)

    async def delete(self, *, score_id: str, trace_id: str) -> Dict[str, Any]:
        return await self._t.request(
            "POST",
            "/v1/traces/scores/delete",
            json_body={"scoreId": score_id, "traceId": trace_id},
        )


class _AsyncPerformance:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def breakdown(
        self,
        *,
        trace_id: str,
        observation_id: Optional[str] = None,
        group_by_node: bool = False,
        group_by_type: bool = False,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"traceId": trace_id}
        if observation_id:
            body["observationId"] = observation_id
        if group_by_node:
            body["groupByNode"] = True
        if group_by_type:
            body["groupByType"] = True
        return await self._t.request("POST", "/v1/traces/performance", json_body=body)

    async def utilization(
        self,
        *,
        trace_id: str,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        granularity_ms: Optional[int] = None,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"traceId": trace_id}
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        if granularity_ms:
            body["granularityMs"] = granularity_ms
        return await self._t.request("POST", "/v1/traces/resources", json_body=body)


class AsyncTraces:
    """Async traces resource."""

    scores: _AsyncScores
    performance: _AsyncPerformance

    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport
        self.scores = _AsyncScores(transport)
        self.performance = _AsyncPerformance(transport)

    async def get(self, *, trace_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/traces/get", json_body={"traceId": trace_id})

    async def get_spans(self, *, trace_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/traces/spans", json_body={"traceId": trace_id})

    async def get_tree(self, *, trace_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/traces/tree", json_body={"traceId": trace_id})

    async def get_rich(self, *, trace_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/traces/rich/get", json_body={"traceId": trace_id})

    async def list_rich(
        self,
        *,
        trace_ids: Optional[List[str]] = None,
        session_id: Optional[str] = None,
        user_id: Optional[str] = None,
        thread_id: Optional[str] = None,
        environment: Optional[str] = None,
        tags: Optional[List[str]] = None,
        model: Optional[str] = None,
        provider: Optional[str] = None,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        limit: int = 50,
        offset: int = 0,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"limit": limit, "offset": offset}
        if trace_ids:
            body["traceIds"] = trace_ids
        if session_id:
            body["sessionId"] = session_id
        if user_id:
            body["userId"] = user_id
        if thread_id:
            body["threadId"] = thread_id
        if environment:
            body["environment"] = environment
        if tags:
            body["tags"] = tags
        if model:
            body["model"] = model
        if provider:
            body["provider"] = provider
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        return await self._t.request("POST", "/v1/traces/rich/list", json_body=body)

    async def get_analytics(
        self,
        *,
        trace_ids: Optional[List[str]] = None,
        tenant_id: Optional[str] = None,
        from_time: Optional[str] = None,
        to_time: Optional[str] = None,
        limit: int = 50,
        offset: int = 0,
    ) -> Dict[str, Any]:
        body: Dict[str, Any] = {"limit": limit, "offset": offset}
        if trace_ids:
            body["traceIds"] = trace_ids
        if tenant_id:
            body["tenantId"] = tenant_id
        if from_time:
            body["fromTime"] = from_time
        if to_time:
            body["toTime"] = to_time
        return await self._t.request("POST", "/v1/traces/analytics", json_body=body)
