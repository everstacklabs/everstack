"""Tier 2 SDK parity wire-contract tests."""

import inspect
import json

import pytest

from everstack import AsyncEverstack, Everstack

CREATE_RULE_BODY = """{
  "rule": {
    "id": "5b944352-138d-450e-84f9-c61975516b4e",
    "tenant_id": "00000000-0000-0000-0000-0000000000aa",
    "name": "probe-rule",
    "description": "probe",
    "filter_predicate": {
      "model": "gpt-4o"
    },
    "sample_rate": 0.25,
    "lookback_seconds": 600,
    "interval_seconds": 300,
    "created_at": "2026-11-24T11:35:33.918251Z",
    "updated_at": "2026-11-24T11:35:33.918251Z"
  }
}"""

UPDATE_RULE_BODY = """{
  "rule": {
    "id": "5b944352-138d-450e-84f9-c61975516b4e",
    "tenant_id": "00000000-0000-0000-0000-0000000000aa",
    "name": "probe-rule",
    "description": "probe",
    "filter_predicate": {
      "model": "gpt-4o"
    },
    "sample_rate": 0.5,
    "lookback_seconds": 600,
    "interval_seconds": 300,
    "enabled": true,
    "created_at": "2026-11-24T11:35:33.918251Z",
    "updated_at": "2026-11-24T11:35:33.976778Z"
  }
}"""

LIST_RULES_BODY = """{
  "rules": [
    {
      "id": "5b944352-138d-450e-84f9-c61975516b4e",
      "tenant_id": "00000000-0000-0000-0000-0000000000aa",
      "name": "probe-rule",
      "description": "probe",
      "filter_predicate": {
        "model": "gpt-4o"
      },
      "sample_rate": 0.5,
      "lookback_seconds": 600,
      "interval_seconds": 300,
      "enabled": true,
      "created_at": "2026-11-24T11:35:33.918251Z",
      "updated_at": "2026-11-24T11:35:33.976778Z"
    }
  ],
  "total": 1
}"""

RUN_RULE_BODY = """{
  "error": "rule has no scorer_config_ids \u2014 nothing to do"
}"""

DELETE_RULE_BODY = """{
  "success": true
}"""


async def call(method, *args, **kwargs):
    result = method(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.fixture(params=[Everstack, AsyncEverstack], ids=["sync", "async"])
async def client(request):
    instance = request.param("pk_test", base_url="https://instance.test")
    yield instance
    await call(instance.close)


async def test_sampling_rules_create(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/sampling-eval-rules",
        text=CREATE_RULE_BODY,
    )

    result = await call(
        client.evaluations.sampling_rules.create,
        name="probe-rule",
        description="probe",
        filter_predicate={"model": "gpt-4o"},
        sample_rate=0.25,
        scorer_config_ids=["scorer-1"],
        lookback_seconds=600,
        interval_seconds=300,
        enabled=False,
    )

    request = httpx_mock.get_request()
    assert request.method == "POST"
    assert request.url.path == "/v1/sampling-eval-rules"
    assert json.loads(request.content) == {
        "name": "probe-rule",
        "description": "probe",
        "filter_predicate": {"model": "gpt-4o"},
        "sample_rate": 0.25,
        "scorer_config_ids": ["scorer-1"],
        "lookback_seconds": 600,
        "interval_seconds": 300,
        "enabled": False,
    }
    assert result == json.loads(CREATE_RULE_BODY)["rule"]


async def test_sampling_rules_get_escapes_id(client, httpx_mock):
    path = "/v1/sampling-eval-rules/rule%2Fid%20%3F"
    httpx_mock.add_response(method="GET", url="https://instance.test" + path, text=CREATE_RULE_BODY)

    result = await call(client.evaluations.sampling_rules.get, "rule/id ?")

    request = httpx_mock.get_request()
    assert request.method == "GET"
    assert request.url.raw_path.decode() == path
    assert request.content == b""
    assert result == json.loads(CREATE_RULE_BODY)["rule"]


async def test_sampling_rules_update_escapes_id_and_omits_none(client, httpx_mock):
    path = "/v1/sampling-eval-rules/rule%2Fid%20%3F"
    httpx_mock.add_response(
        method="PATCH", url="https://instance.test" + path, text=UPDATE_RULE_BODY
    )

    result = await call(
        client.evaluations.sampling_rules.update,
        "rule/id ?",
        sample_rate=0.5,
        enabled=True,
    )

    request = httpx_mock.get_request()
    assert request.method == "PATCH"
    assert request.url.raw_path.decode() == path
    assert json.loads(request.content) == {"sample_rate": 0.5, "enabled": True}
    assert result == json.loads(UPDATE_RULE_BODY)["rule"]


async def test_sampling_rules_delete_escapes_id(client, httpx_mock):
    path = "/v1/sampling-eval-rules/rule%2Fid%20%3F"
    httpx_mock.add_response(
        method="DELETE", url="https://instance.test" + path, text=DELETE_RULE_BODY
    )

    result = await call(client.evaluations.sampling_rules.delete, "rule/id ?")

    request = httpx_mock.get_request()
    assert request.method == "DELETE"
    assert request.url.raw_path.decode() == path
    assert request.content == b""
    assert result == json.loads(DELETE_RULE_BODY)


async def test_sampling_rules_list(client, httpx_mock):
    path = "/v1/sampling-eval-rules/list"
    httpx_mock.add_response(method="POST", url="https://instance.test" + path, text=LIST_RULES_BODY)

    result = await call(
        client.evaluations.sampling_rules.list,
        enabled_only=False,
        limit=10,
        offset=0,
    )

    request = httpx_mock.get_request()
    assert request.method == "POST"
    assert request.url.path == path
    assert json.loads(request.content) == {"enabled_only": False, "limit": 10, "offset": 0}
    assert result == json.loads(LIST_RULES_BODY)


async def test_sampling_rules_run_now_returns_plain_error(client, httpx_mock):
    path = "/v1/sampling-eval-rules/rule%2Fid%20%3F/run"
    httpx_mock.add_response(method="POST", url="https://instance.test" + path, text=RUN_RULE_BODY)

    result = await call(client.evaluations.sampling_rules.run_now, "rule/id ?")

    request = httpx_mock.get_request()
    assert request.method == "POST"
    assert request.url.raw_path.decode() == path
    assert json.loads(request.content) == {}
    assert result == json.loads(RUN_RULE_BODY)


async def test_generate_scorer(client, httpx_mock):
    response = {
        "suggested_name": "cites-source",
        "prompt": "Return true when the answer cites a source.",
        "data_type": "boolean",
        "suggested_categories": [],
        "notes": "",
    }
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/scorers/generate",
        json=response,
    )

    result = await call(
        client.evaluations.generate_scorer,
        intent="Score 1 if the answer cites a source, else 0",
        data_type="boolean",
        examples=[{"input": "q", "output": "a [1]", "label": "true"}],
    )

    request = httpx_mock.get_request()
    assert request.method == "POST"
    assert request.url.path == "/v1/scorers/generate"
    assert json.loads(request.content) == {
        "intent": "Score 1 if the answer cites a source, else 0",
        "data_type": "boolean",
        "examples": [{"input": "q", "output": "a [1]", "label": "true"}],
    }
    assert result == response


async def test_create_custom_observations(client, httpx_mock):
    observations = [
        {
            "tenant_id": "must-not-send",
            "tenantId": "must-not-send",
            "traceId": "trace-1",
            "name": "step",
            "type": "SPAN",
            "source": "API",
            "duration": 0,
            "metadata": {"attempt": "1"},
        }
    ]
    sent_observations = [
        {key: value for key, value in observations[0].items() if not key.startswith("tenant")}
    ]
    response = {"observations": [{"id": "observation-1", **sent_observations[0]}]}
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/traces/observations/custom/batch",
        json=response,
    )

    result = await call(client.traces.create_custom_observations, observations)

    request = httpx_mock.get_request()
    assert request.method == "POST"
    assert request.url.path == "/v1/traces/observations/custom/batch"
    assert json.loads(request.content) == {"observations": sent_observations}
    assert result == response


@pytest.fixture
def sync_client():
    with Everstack("pk_test", base_url="https://instance.test") as instance:
        yield instance


@pytest.mark.parametrize(
    "operation,args,kwargs,method,path,expected_body,response",
    [
        (
            "get_spawn_tree",
            ("tree/id ?",),
            {},
            "GET",
            "/v1/agents/spawn-trees/tree%2Fid%20%3F",
            None,
            {"nodes": [{"id": "node-1"}], "total": 1},
        ),
        (
            "list_spawn_nodes",
            ("session/id ?",),
            {
                "tenant_id": "must-not-send",
                "tenantId": "must-not-send",
                "limit": 10,
                "offset": 0,
            },
            "GET",
            "/v1/agents/sessions/session%2Fid%20%3F/spawn-nodes?limit=10&offset=0",
            None,
            {"nodes": [{"id": "node-1"}], "total": 1},
        ),
        (
            "update_auto_intervals",
            ("sandbox/id ?",),
            {
                "tenant_id": "must-not-send",
                "tenantId": "must-not-send",
                "autoStopInterval": 0,
                "autoArchiveInterval": 60,
                "autoDeleteInterval": -1,
            },
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/auto-intervals",
            {"autoStopInterval": 0, "autoArchiveInterval": 60, "autoDeleteInterval": -1},
            {"instance": {"id": "sandbox/id ?"}},
        ),
        (
            "start",
            ("sandbox/id ?",),
            {},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/start",
            None,
            {"state": "running"},
        ),
        (
            "archive",
            ("sandbox/id ?",),
            {},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/archive",
            None,
            {"state": "archived"},
        ),
        (
            "delete",
            ("sandbox/id ?",),
            {},
            "DELETE",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F",
            None,
            {"state": "deleted"},
        ),
        (
            "recover",
            ("sandbox/id ?",),
            {},
            "POST",
            "/v1/sandbox/instances/sandbox%2Fid%20%3F/recover",
            None,
            {"state": "recovering"},
        ),
    ],
)
def test_agent_sandbox_tier2_methods(
    sync_client,
    httpx_mock,
    operation,
    args,
    kwargs,
    method,
    path,
    expected_body,
    response,
):
    httpx_mock.add_response(method=method, url="https://instance.test" + path, json=response)

    result = getattr(sync_client.agents.sandboxes, operation)(*args, **kwargs)

    request = httpx_mock.get_request()
    assert request.method == method
    assert request.url.raw_path.decode() == path
    if expected_body is None:
        assert request.content == b""
    else:
        assert json.loads(request.content) == expected_body
    assert result == response


def test_list_trigger_history(sync_client, httpx_mock):
    path = "/v1/sandbox/triggers?sandbox_id=sandbox-1&trigger_type=cron&limit=10&offset=0"
    response = {"triggers": [{"id": "trigger-1"}], "total": 1}
    httpx_mock.add_response(method="GET", url="https://instance.test" + path, json=response)

    result = sync_client.agents.webhooks.list_trigger_history(
        tenant_id="must-not-send",
        tenantId="must-not-send",
        sandbox_id="sandbox-1",
        trigger_type="cron",
        limit=10,
        offset=0,
    )

    request = httpx_mock.get_request()
    assert request.method == "GET"
    assert request.url.raw_path.decode() == path
    assert request.content == b""
    assert result == response


async def test_evaluation_checks_and_evidence(client, httpx_mock):
    cases = [
        (
            client.evaluations.save,
            ({"name": "Travel", "revision": 3},),
            {},
            "POST",
            "/v1/evaluations",
            {"evaluation": {"name": "Travel", "revision": 3}},
        ),
        (
            client.evaluations.start_check,
            ("eval",),
            {"name": "build-1"},
            "POST",
            "/v1/evaluations/eval/checks",
            {"name": "build-1"},
        ),
        (
            client.evaluations.get_check,
            ("eval", "check"),
            {},
            "GET",
            "/v1/evaluations/eval/checks/check",
            None,
        ),
        (
            client.evaluations.comparison_rows,
            ("diff",),
            {"change": "worse"},
            "GET",
            "/v1/comparisons/diff/rows?change=worse",
            None,
        ),
        (
            client.evaluations.dataset_quality,
            (),
            {"evaluation_id": "eval"},
            "POST",
            "/v1/evaluations/quality/datasets",
            {"evaluation_id": "eval"},
        ),
        (
            client.datasets.create_version,
            ("questions",),
            {"label": "Original"},
            "POST",
            "/v1/datasets/questions/versions",
            {"label": "Original"},
        ),
    ]
    for method, args, kwargs, verb, path, payload in cases:
        httpx_mock.add_response(method=verb, url="https://instance.test" + path, json={"ok": True})
        assert await call(method, *args, **kwargs) == {"ok": True}
        request = httpx_mock.get_requests()[-1]
        assert request.headers["x-evs-api-key"] == "pk_test"
        if payload is not None:
            assert json.loads(request.content) == payload


async def test_live_rule_revision_preserves_zero_and_empty_link(client, httpx_mock):
    httpx_mock.add_response(json={"rule": {"id": "live"}})
    await call(
        client.evaluations.sampling_rules.update,
        "live",
        expected_revision=2,
        evaluation_id="",
        interval_seconds=0,
        enabled=False,
    )
    assert json.loads(httpx_mock.get_request().content) == {
        "expected_revision": 2,
        "evaluation_id": "",
        "interval_seconds": 0,
        "enabled": False,
    }
