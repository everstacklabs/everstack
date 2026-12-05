"""Evaluations resource."""

from __future__ import annotations

from typing import Any, Dict, cast
from urllib.parse import quote

from .._transport import AsyncTransport, Transport


def _sampling_rule_body(
    *,
    name: str | None = None,
    description: str | None = None,
    filter_predicate: dict[str, Any] | None = None,
    sample_rate: float | None = None,
    scorer_config_ids: list[str] | None = None,
    lookback_seconds: int | None = None,
    interval_seconds: int | None = None,
    enabled: bool | None = None,
) -> dict[str, Any]:
    body = {
        "name": name,
        "description": description,
        "filter_predicate": filter_predicate,
        "sample_rate": sample_rate,
        "scorer_config_ids": scorer_config_ids,
        "lookback_seconds": lookback_seconds,
        "interval_seconds": interval_seconds,
        "enabled": enabled,
    }
    return {key: value for key, value in body.items() if value is not None}


class _Runs:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/eval-runs", json_body=kwargs)

    def get(self, run_id: str) -> Dict[str, Any]:
        return self._t.request("GET", f"/v1/eval-runs/{run_id}")

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/eval-runs", params=kwargs)

    def cancel(self, run_id: str) -> Dict[str, Any]:
        return self._t.request("POST", f"/v1/eval-runs/{run_id}/cancel", json_body={})

    def delete(self, run_id: str) -> Dict[str, Any]:
        return self._t.request("DELETE", f"/v1/eval-runs/{run_id}")

    def retry(self, run_id: str) -> Dict[str, Any]:
        return self._t.request("POST", f"/v1/eval-runs/{run_id}/retry", json_body={})

    def get_items(self, eval_run_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", f"/v1/eval-runs/{eval_run_id}/items", params=kwargs)

    def get_summary(self, run_id: str) -> Dict[str, Any]:
        return self._t.request("GET", f"/v1/eval-runs/{run_id}/summary")

    def compare(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/eval-runs/compare", json_body=kwargs)

    def set_baseline(self, eval_run_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "POST", f"/v1/eval-runs/{eval_run_id}/baseline", json_body=kwargs
        )


class _Schedules:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("POST", "/v1/eval-schedules", json_body=kwargs)

    def get(self, schedule_id: str) -> Dict[str, Any]:
        return self._t.request("GET", f"/v1/eval-schedules/{schedule_id}")

    def list(self, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request("GET", "/v1/eval-schedules", params=kwargs)

    def update(self, schedule_id: str, **kwargs: Any) -> Dict[str, Any]:
        return self._t.request(
            "PATCH", f"/v1/eval-schedules/{schedule_id}", json_body=kwargs
        )

    def delete(self, schedule_id: str) -> Dict[str, Any]:
        return self._t.request("DELETE", f"/v1/eval-schedules/{schedule_id}")


class _SamplingRules:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(
        self,
        *,
        name: str,
        description: str | None = None,
        filter_predicate: dict[str, Any] | None = None,
        sample_rate: float | None = None,
        scorer_config_ids: list[str] | None = None,
        lookback_seconds: int | None = None,
        interval_seconds: int | None = None,
        enabled: bool | None = None,
    ) -> dict[str, Any]:
        body = _sampling_rule_body(
            name=name,
            description=description,
            filter_predicate=filter_predicate,
            sample_rate=sample_rate,
            scorer_config_ids=scorer_config_ids,
            lookback_seconds=lookback_seconds,
            interval_seconds=interval_seconds,
            enabled=enabled,
        )
        response = cast(
            dict[str, Any],
            self._t.request("POST", "/v1/sampling-eval-rules", json_body=body),
        )
        return cast(dict[str, Any], response["rule"])

    def get(self, rule_id: str) -> dict[str, Any]:
        response = cast(
            dict[str, Any],
            self._t.request(
                "GET", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"
            ),
        )
        return cast(dict[str, Any], response["rule"])

    def update(
        self,
        rule_id: str,
        *,
        name: str | None = None,
        description: str | None = None,
        filter_predicate: dict[str, Any] | None = None,
        sample_rate: float | None = None,
        scorer_config_ids: list[str] | None = None,
        lookback_seconds: int | None = None,
        interval_seconds: int | None = None,
        enabled: bool | None = None,
    ) -> dict[str, Any]:
        body = _sampling_rule_body(
            name=name,
            description=description,
            filter_predicate=filter_predicate,
            sample_rate=sample_rate,
            scorer_config_ids=scorer_config_ids,
            lookback_seconds=lookback_seconds,
            interval_seconds=interval_seconds,
            enabled=enabled,
        )
        response = cast(
            dict[str, Any],
            self._t.request(
                "PATCH",
                f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}",
                json_body=body,
            ),
        )
        return cast(dict[str, Any], response["rule"])

    def delete(self, rule_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "DELETE", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"
            ),
        )

    def list(
        self,
        *,
        enabled_only: bool | None = None,
        limit: int | None = None,
        offset: int | None = None,
    ) -> dict[str, Any]:
        body = {
            "enabled_only": enabled_only,
            "limit": limit,
            "offset": offset,
        }
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/sampling-eval-rules/list", json_body=body),
        )

    def run_now(self, rule_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}/run",
                json_body={},
            ),
        )


class Evaluations:
    """Sync evaluations resource."""

    runs: _Runs
    schedules: _Schedules
    sampling_rules: _SamplingRules

    def __init__(self, transport: Transport) -> None:
        self._t = transport
        self.runs = _Runs(transport)
        self.schedules = _Schedules(transport)
        self.sampling_rules = _SamplingRules(transport)

    def score(
        self,
        *,
        input: Any = None,
        output: Any = None,
        expected_output: Any = None,
        metadata: Any = None,
        scorer_config_ids: Any = None,
    ) -> Dict[str, Any]:
        """Synchronously score an output against one or more score configs
        (POST /v1/score-output). Powers the pytest-native ``everstack.evals``
        harness."""
        body = {
            "input": input,
            "output": output,
            "expectedOutput": expected_output,
            "metadata": metadata,
            "scorerConfigIds": scorer_config_ids or [],
        }
        body = {k: v for k, v in body.items() if v is not None}
        return self._t.request("POST", "/v1/score-output", json_body=body)

    def generate_scorer(
        self,
        *,
        intent: str,
        data_type: str | None = None,
        examples: list[dict[str, str]] | None = None,
    ) -> dict[str, Any]:
        body = {"intent": intent, "data_type": data_type, "examples": examples}
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/scorers/generate", json_body=body),
        )


class _AsyncSamplingRules:
    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(
        self,
        *,
        name: str,
        description: str | None = None,
        filter_predicate: dict[str, Any] | None = None,
        sample_rate: float | None = None,
        scorer_config_ids: list[str] | None = None,
        lookback_seconds: int | None = None,
        interval_seconds: int | None = None,
        enabled: bool | None = None,
    ) -> dict[str, Any]:
        body = _sampling_rule_body(
            name=name,
            description=description,
            filter_predicate=filter_predicate,
            sample_rate=sample_rate,
            scorer_config_ids=scorer_config_ids,
            lookback_seconds=lookback_seconds,
            interval_seconds=interval_seconds,
            enabled=enabled,
        )
        response = cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/sampling-eval-rules", json_body=body),
        )
        return cast(dict[str, Any], response["rule"])

    async def get(self, rule_id: str) -> dict[str, Any]:
        response = cast(
            dict[str, Any],
            await self._t.request(
                "GET", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"
            ),
        )
        return cast(dict[str, Any], response["rule"])

    async def update(
        self,
        rule_id: str,
        *,
        name: str | None = None,
        description: str | None = None,
        filter_predicate: dict[str, Any] | None = None,
        sample_rate: float | None = None,
        scorer_config_ids: list[str] | None = None,
        lookback_seconds: int | None = None,
        interval_seconds: int | None = None,
        enabled: bool | None = None,
    ) -> dict[str, Any]:
        body = _sampling_rule_body(
            name=name,
            description=description,
            filter_predicate=filter_predicate,
            sample_rate=sample_rate,
            scorer_config_ids=scorer_config_ids,
            lookback_seconds=lookback_seconds,
            interval_seconds=interval_seconds,
            enabled=enabled,
        )
        response = cast(
            dict[str, Any],
            await self._t.request(
                "PATCH",
                f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}",
                json_body=body,
            ),
        )
        return cast(dict[str, Any], response["rule"])

    async def delete(self, rule_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "DELETE", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"
            ),
        )

    async def list(
        self,
        *,
        enabled_only: bool | None = None,
        limit: int | None = None,
        offset: int | None = None,
    ) -> dict[str, Any]:
        body = {
            "enabled_only": enabled_only,
            "limit": limit,
            "offset": offset,
        }
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST", "/v1/sampling-eval-rules/list", json_body=body
            ),
        )

    async def run_now(self, rule_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}/run",
                json_body={},
            ),
        )


class AsyncEvaluations:
    """Async evaluations resource."""

    sampling_rules: _AsyncSamplingRules

    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport
        self.sampling_rules = _AsyncSamplingRules(transport)

    async def create_run(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("POST", "/v1/eval-runs", json_body=kwargs)

    async def get_run(self, run_id: str) -> Dict[str, Any]:
        return await self._t.request("GET", f"/v1/eval-runs/{run_id}")

    async def list_runs(self, **kwargs: Any) -> Dict[str, Any]:
        return await self._t.request("GET", "/v1/eval-runs", params=kwargs)

    async def cancel_run(self, run_id: str) -> Dict[str, Any]:
        return await self._t.request("POST", f"/v1/eval-runs/{run_id}/cancel", json_body={})

    async def get_run_summary(self, run_id: str) -> Dict[str, Any]:
        return await self._t.request("GET", f"/v1/eval-runs/{run_id}/summary")

    async def generate_scorer(
        self,
        *,
        intent: str,
        data_type: str | None = None,
        examples: list[dict[str, str]] | None = None,
    ) -> dict[str, Any]:
        body = {"intent": intent, "data_type": data_type, "examples": examples}
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/scorers/generate", json_body=body),
        )
