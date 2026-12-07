"""Tests for the transport layer."""

import pytest

from everstack._transport import Transport, _clean_params
from everstack._errors import AuthenticationError, NotFoundError


class TestTransportRequest:
    def test_get_sends_configured_headers(self, httpx_mock):
        httpx_mock.add_response(
            method="GET",
            url="http://test/v1/models",
            match_headers={
                "x-evs-api-key": "pk_test",
                "x-evs-provider": "@openai",
                "x-evs-org-id": "org_123",
                "x-evs-user-id": "user_456",
                "x-custom": "value",
            },
            json={"data": [{"id": "m1"}]},
        )
        t = Transport(
            base_url="http://test/",
            api_key="pk_test",
            provider="@openai",
            org_id="org_123",
            user_id="user_456",
            headers={"x-custom": "value"},
        )
        try:
            assert t.request("GET", "/v1/models")["data"][0]["id"] == "m1"
        finally:
            t.close()

    def test_successful_post(self, httpx_mock):
        httpx_mock.add_response(
            json={
                "id": "chatcmpl-1",
                "choices": [{"message": {"content": "Hi"}}],
            }
        )
        t = Transport(base_url="http://test", api_key="pk_test")
        result = t.request(
            "POST",
            "/v1/chat/completions",
            json_body={"model": "@openai/gpt-4o", "messages": []},
        )
        assert result["id"] == "chatcmpl-1"
        t.close()

    def test_401_raises_auth_error(self, httpx_mock):
        httpx_mock.add_response(
            status_code=401,
            json={"message": "Invalid API key"},
        )
        t = Transport(base_url="http://test", api_key="bad_key")
        with pytest.raises(AuthenticationError):
            t.request("GET", "/v1/models")
        t.close()

    def test_404_raises_not_found(self, httpx_mock):
        httpx_mock.add_response(
            status_code=404,
            json={"message": "Not found"},
        )
        t = Transport(base_url="http://test", api_key="pk_test")
        with pytest.raises(NotFoundError):
            t.request("GET", "/v1/nonexistent")
        t.close()

    def test_204_returns_none(self, httpx_mock):
        httpx_mock.add_response(status_code=204)
        t = Transport(base_url="http://test", api_key="pk_test")
        result = t.request("DELETE", "/v1/something")
        assert result is None
        t.close()


class TestCleanParams:
    def test_none_input(self):
        assert _clean_params(None) is None

    def test_removes_none_values(self):
        assert _clean_params({"a": "1", "b": None, "c": "3"}) == {"a": "1", "c": "3"}

    def test_converts_to_strings(self):
        assert _clean_params({"limit": 10, "offset": 0}) == {"limit": "10", "offset": "0"}
