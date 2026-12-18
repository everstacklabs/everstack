"""Evaluations resource."""

from __future__ import annotations

import builtins
from typing import Any, cast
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
    evaluation_id: str | None = None,
    expected_revision: int | None = None,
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
        "evaluation_id": evaluation_id,
        "expected_revision": expected_revision,
    }
    return {key: value for key, value in body.items() if value is not None}


class _Runs:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("POST", "/v1/eval-runs", json_body=kwargs))

    def get(self, run_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/eval-runs/{run_id}"))

    def list(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", "/v1/eval-runs", params=kwargs))

    def cancel(self, run_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any], self._t.request("POST", f"/v1/eval-runs/{run_id}/cancel", json_body={})
        )

    def delete(self, run_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("DELETE", f"/v1/eval-runs/{run_id}"))

    def retry(self, run_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any], self._t.request("POST", f"/v1/eval-runs/{run_id}/retry", json_body={})
        )

    def get_items(self, eval_run_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("GET", f"/v1/eval-runs/{eval_run_id}/items", params=kwargs),
        )

    def get_summary(self, run_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/eval-runs/{run_id}/summary"))

    def compare(self, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any], self._t.request("POST", "/v1/eval-runs/compare", json_body=kwargs)
        )

    def set_baseline(self, eval_run_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("POST", f"/v1/eval-runs/{eval_run_id}/baseline", json_body=kwargs),
        )


class _Schedules:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("POST", "/v1/eval-schedules", json_body=kwargs))

    def get(self, schedule_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/eval-schedules/{schedule_id}"))

    def list(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", "/v1/eval-schedules", params=kwargs))

    def update(self, schedule_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("PATCH", f"/v1/eval-schedules/{schedule_id}", json_body=kwargs),
        )

    def delete(self, schedule_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("DELETE", f"/v1/eval-schedules/{schedule_id}"))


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
        evaluation_id: str | None = None,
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
            evaluation_id=evaluation_id,
        )
        response = cast(
            dict[str, Any],
            self._t.request("POST", "/v1/sampling-eval-rules", json_body=body),
        )
        return cast(dict[str, Any], response["rule"])

    def get(self, rule_id: str) -> dict[str, Any]:
        response = cast(
            dict[str, Any],
            self._t.request("GET", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"),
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
        evaluation_id: str | None = None,
        expected_revision: int | None = None,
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
            evaluation_id=evaluation_id,
            expected_revision=expected_revision,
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
            self._t.request("DELETE", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"),
        )

    def list(
        self,
        *,
        enabled_only: bool | None = None,
        evaluation_id: str | None = None,
        limit: int | None = None,
        offset: int | None = None,
    ) -> dict[str, Any]:
        body = {
            "enabled_only": enabled_only,
            "evaluation_id": evaluation_id,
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

    def save(self, evaluation: dict[str, Any]) -> dict[str, Any]:
        """Save a versioned evaluation with its dataset, target, scorers and gates."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluations", json_body={"evaluation": evaluation}),
        )

    def get(self, evaluation_id: str) -> dict[str, Any]:
        """Fetch an evaluation and its recent runs."""
        return cast(
            dict[str, Any],
            self._t.request("GET", f"/v1/evaluations/{quote(evaluation_id, safe='')}"),
        )

    def list(self, **kwargs: Any) -> dict[str, Any]:
        """List saved evaluations."""
        return cast(dict[str, Any], self._t.request("GET", "/v1/evaluations", params=kwargs))

    def delete(self, evaluation_id: str) -> dict[str, Any]:
        """Remove a saved definition while keeping run history."""
        return cast(
            dict[str, Any],
            self._t.request("DELETE", f"/v1/evaluations/{quote(evaluation_id, safe='')}"),
        )

    def start_check(self, evaluation_id: str, *, name: str = "") -> dict[str, Any]:
        """Launch a saved CI check with its pinned baseline and pass criteria."""
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"/v1/evaluations/{quote(evaluation_id, safe='')}/checks",
                json_body={"name": name},
            ),
        )

    def get_check(self, evaluation_id: str, run_id: str) -> dict[str, Any]:
        """Read an aggregate CI result without prompts, individual answers or traces."""
        return cast(
            dict[str, Any],
            self._t.request(
                "GET",
                f"/v1/evaluations/{quote(evaluation_id, safe='')}/checks/{quote(run_id, safe='')}",
            ),
        )

    def comparison_rows(self, comparison_id: str, **kwargs: Any) -> dict[str, Any]:
        """Page through matched answers for a persisted comparison."""
        return cast(
            dict[str, Any],
            self._t.request(
                "GET", f"/v1/comparisons/{quote(comparison_id, safe='')}/rows", params=kwargs
            ),
        )

    def playground_page(self, **kwargs: Any) -> dict[str, Any]:
        """Preview an example selection or inspect a draft run."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluations/playground/rows", json_body=kwargs),
        )

    def dataset_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read dataset evidence for the quality view."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluations/quality/datasets", json_body=kwargs),
        )

    def traffic_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read traffic evidence for the quality view."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluations/quality/traffic", json_body=kwargs),
        )

    def review_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read review evidence for the quality view."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluations/quality/reviews", json_body=kwargs),
        )

    def run_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List run scores for a measure."""
        return cast(
            dict[str, Any], self._t.request("POST", "/v1/evaluation-scores/runs", json_body=kwargs)
        )

    def traffic_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List traffic scores for a measure."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluation-scores/traffic", json_body=kwargs),
        )

    def review_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List review scores for a measure."""
        return cast(
            dict[str, Any],
            self._t.request("POST", "/v1/evaluation-scores/reviews", json_body=kwargs),
        )

    def score(
        self,
        *,
        input: Any = None,
        output: Any = None,
        expected_output: Any = None,
        metadata: Any = None,
        scorer_config_ids: Any = None,
        draft: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        """Synchronously score an output against one or more score configs
        (POST /v1/score-output). Powers the pytest-native ``everstack.evals``
        harness."""
        body = {
            "input": input,
            "output": output,
            "expectedOutput": expected_output,
            "metadata": metadata,
            "scorerConfigIds": scorer_config_ids or [],
            "draft": draft,
        }
        body = {k: v for k, v in body.items() if v is not None}
        return cast(dict[str, Any], self._t.request("POST", "/v1/score-output", json_body=body))

    def generate_scorer(
        self,
        *,
        intent: str,
        data_type: str | None = None,
        examples: builtins.list[dict[str, str]] | None = None,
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
        evaluation_id: str | None = None,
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
            evaluation_id=evaluation_id,
        )
        response = cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/sampling-eval-rules", json_body=body),
        )
        return cast(dict[str, Any], response["rule"])

    async def get(self, rule_id: str) -> dict[str, Any]:
        response = cast(
            dict[str, Any],
            await self._t.request("GET", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"),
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
        evaluation_id: str | None = None,
        expected_revision: int | None = None,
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
            evaluation_id=evaluation_id,
            expected_revision=expected_revision,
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
            await self._t.request("DELETE", f"/v1/sampling-eval-rules/{quote(rule_id, safe='')}"),
        )

    async def list(
        self,
        *,
        enabled_only: bool | None = None,
        evaluation_id: str | None = None,
        limit: int | None = None,
        offset: int | None = None,
    ) -> dict[str, Any]:
        body = {
            "enabled_only": enabled_only,
            "evaluation_id": evaluation_id,
            "limit": limit,
            "offset": offset,
        }
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/sampling-eval-rules/list", json_body=body),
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

    async def save(self, evaluation: dict[str, Any]) -> dict[str, Any]:
        """Save a versioned evaluation with its dataset, target, scorers and gates."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluations", json_body={"evaluation": evaluation}),
        )

    async def get(self, evaluation_id: str) -> dict[str, Any]:
        """Fetch an evaluation and its recent runs."""
        return cast(
            dict[str, Any],
            await self._t.request("GET", f"/v1/evaluations/{quote(evaluation_id, safe='')}"),
        )

    async def list(self, **kwargs: Any) -> dict[str, Any]:
        """List saved evaluations."""
        return cast(dict[str, Any], await self._t.request("GET", "/v1/evaluations", params=kwargs))

    async def delete(self, evaluation_id: str) -> dict[str, Any]:
        """Remove a saved definition while keeping run history."""
        return cast(
            dict[str, Any],
            await self._t.request("DELETE", f"/v1/evaluations/{quote(evaluation_id, safe='')}"),
        )

    async def start_check(self, evaluation_id: str, *, name: str = "") -> dict[str, Any]:
        """Launch a saved CI check with its pinned baseline and pass criteria."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"/v1/evaluations/{quote(evaluation_id, safe='')}/checks",
                json_body={"name": name},
            ),
        )

    async def get_check(self, evaluation_id: str, run_id: str) -> dict[str, Any]:
        """Read an aggregate CI result without prompts, individual answers or traces."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET",
                f"/v1/evaluations/{quote(evaluation_id, safe='')}/checks/{quote(run_id, safe='')}",
            ),
        )

    async def comparison_rows(self, comparison_id: str, **kwargs: Any) -> dict[str, Any]:
        """Page through matched answers for a persisted comparison."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET", f"/v1/comparisons/{quote(comparison_id, safe='')}/rows", params=kwargs
            ),
        )

    async def playground_page(self, **kwargs: Any) -> dict[str, Any]:
        """Preview an example selection or inspect a draft run."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluations/playground/rows", json_body=kwargs),
        )

    async def dataset_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read dataset evidence for the quality view."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluations/quality/datasets", json_body=kwargs),
        )

    async def traffic_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read traffic evidence for the quality view."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluations/quality/traffic", json_body=kwargs),
        )

    async def review_quality(self, **kwargs: Any) -> dict[str, Any]:
        """Read review evidence for the quality view."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluations/quality/reviews", json_body=kwargs),
        )

    async def run_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List run scores for a measure."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluation-scores/runs", json_body=kwargs),
        )

    async def traffic_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List traffic scores for a measure."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluation-scores/traffic", json_body=kwargs),
        )

    async def review_scores(self, **kwargs: Any) -> dict[str, Any]:
        """List review scores for a measure."""
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/evaluation-scores/reviews", json_body=kwargs),
        )

    async def score(self, **kwargs: Any) -> dict[str, Any]:
        """Score an answer against saved scorers or test a draft scorer."""
        return cast(
            dict[str, Any], await self._t.request("POST", "/v1/score-output", json_body=kwargs)
        )

    async def create_run(self, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any], await self._t.request("POST", "/v1/eval-runs", json_body=kwargs)
        )

    async def get_run(self, run_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("GET", f"/v1/eval-runs/{run_id}"))

    async def list_runs(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("GET", "/v1/eval-runs", params=kwargs))

    async def cancel_run(self, run_id: str) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request("POST", f"/v1/eval-runs/{run_id}/cancel", json_body={}),
        )

    async def get_run_summary(self, run_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("GET", f"/v1/eval-runs/{run_id}/summary"))

    async def generate_scorer(
        self,
        *,
        intent: str,
        data_type: str | None = None,
        examples: builtins.list[dict[str, str]] | None = None,
    ) -> dict[str, Any]:
        body = {"intent": intent, "data_type": data_type, "examples": examples}
        body = {key: value for key, value in body.items() if value is not None}
        return cast(
            dict[str, Any],
            await self._t.request("POST", "/v1/scorers/generate", json_body=body),
        )
