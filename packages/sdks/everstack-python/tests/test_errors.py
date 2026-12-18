"""Tests for error classes."""

import pytest

from everstack import (
    EverstackError,
    APIError,
    AuthenticationError,
    PermissionDeniedError,
    NotFoundError,
    RateLimitError,
    InternalServerError,
    ServiceUnavailableError,
    TimeoutError,
    ConnectionError,
    InvalidModelError,
)
from everstack._errors import _raise_for_status


class TestErrorHierarchy:
    def test_api_error_is_everstack_error(self):
        err = APIError("test", status_code=400)
        assert isinstance(err, EverstackError)

    def test_timeout_error(self):
        err = TimeoutError("timed out")
        assert isinstance(err, EverstackError)

    def test_connection_error(self):
        err = ConnectionError("failed")
        assert isinstance(err, EverstackError)

    def test_invalid_model_error(self):
        err = InvalidModelError("bad-model")
        assert err.model == "bad-model"
        assert "bad-model" in str(err)

    def test_api_error_repr(self):
        err = APIError("something broke", status_code=500, code="internal")
        assert "500" in repr(err)
        assert "something broke" in repr(err)


class TestRaiseForStatus:
    def test_no_error_for_2xx(self):
        _raise_for_status(200, {})
        _raise_for_status(201, {})
        _raise_for_status(204, {})

    @pytest.mark.parametrize(
        "status, error_type",
        [
            (401, AuthenticationError),
            (403, PermissionDeniedError),
            (404, NotFoundError),
            (429, RateLimitError),
            (500, InternalServerError),
            (503, ServiceUnavailableError),
        ],
    )
    def test_status_maps_to_typed_api_error(self, status, error_type):
        with pytest.raises(APIError) as error:
            _raise_for_status(status, {"message": "request failed"})
        assert isinstance(error.value, error_type)
        assert error.value.status_code == status

    def test_unknown_status_raises_api_error(self):
        with pytest.raises(APIError) as exc_info:
            _raise_for_status(418, {"message": "teapot"})
        assert exc_info.value.status_code == 418

    def test_nested_error_body(self):
        with pytest.raises(APIError) as exc_info:
            _raise_for_status(400, {"error": {"message": "nested msg", "code": "bad_request"}})
        assert exc_info.value.message == "nested msg"
