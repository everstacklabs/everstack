"""Datasets resource."""

from __future__ import annotations

from typing import Any, cast
from urllib.parse import quote

from .._transport import AsyncTransport, Transport


class _Items:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("POST", f"/v1/datasets/{dataset_id}/items", json_body=kwargs),
        )

    def create_batch(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("POST", f"/v1/datasets/{dataset_id}/items/batch", json_body=kwargs),
        )

    def get(self, item_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/datasets/items/{item_id}"))

    def list(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("GET", f"/v1/datasets/{dataset_id}/items", params=kwargs),
        )

    def update(self, item_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("PATCH", f"/v1/datasets/items/{item_id}", json_body=kwargs),
        )

    def delete(self, item_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("DELETE", f"/v1/datasets/items/{item_id}"))


class _ScoreConfigs:
    def __init__(self, transport: Transport) -> None:
        self._t = transport

    def create(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("POST", "/v1/score-configs", json_body=kwargs))

    def get(self, config_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/score-configs/{config_id}"))

    def list(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", "/v1/score-configs", params=kwargs))

    def update(self, config_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            self._t.request("PATCH", f"/v1/score-configs/{config_id}", json_body=kwargs),
        )

    def delete(self, config_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("DELETE", f"/v1/score-configs/{config_id}"))


class Datasets:
    """Sync datasets resource."""

    items: _Items
    score_configs: _ScoreConfigs

    def __init__(self, transport: Transport) -> None:
        self._t = transport
        self.items = _Items(transport)
        self.score_configs = _ScoreConfigs(transport)

    def create(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("POST", "/v1/datasets", json_body=kwargs))

    def get(self, dataset_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", f"/v1/datasets/{dataset_id}"))

    def list(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", "/v1/datasets", params=kwargs))

    def update(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any], self._t.request("PATCH", f"/v1/datasets/{dataset_id}", json_body=kwargs)
        )

    def delete(self, dataset_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("DELETE", f"/v1/datasets/{dataset_id}"))

    def create_version(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Snapshot the current dataset."""
        return cast(
            dict[str, Any],
            self._t.request(
                "POST", f"/v1/datasets/{quote(dataset_id, safe='')}/versions", json_body=kwargs
            ),
        )

    def list_versions(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """List saved versions for a dataset."""
        return cast(
            dict[str, Any],
            self._t.request(
                "GET", f"/v1/datasets/{quote(dataset_id, safe='')}/versions", params=kwargs
            ),
        )

    def get_version(self, version_id: str) -> dict[str, Any]:
        """Fetch a saved dataset version."""
        return cast(
            dict[str, Any],
            self._t.request("GET", f"/v1/datasets/versions/{quote(version_id, safe='')}"),
        )

    def generate_items(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Generate and add examples with a configured model."""
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"/v1/datasets/{quote(dataset_id, safe='')}/items/generate",
                json_body=kwargs,
            ),
        )

    def generate_safety_cases(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Add built-in safety cases to a dataset."""
        return cast(
            dict[str, Any],
            self._t.request(
                "POST",
                f"/v1/datasets/{quote(dataset_id, safe='')}/items/generate-redteam",
                json_body=kwargs,
            ),
        )

    def list_builtin_metrics(self) -> dict[str, Any]:
        return cast(dict[str, Any], self._t.request("GET", "/v1/builtin-metrics"))


class AsyncDatasets:
    """Async datasets resource."""

    def __init__(self, transport: AsyncTransport) -> None:
        self._t = transport

    async def create(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("POST", "/v1/datasets", json_body=kwargs))

    async def get(self, dataset_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("GET", f"/v1/datasets/{dataset_id}"))

    async def list(self, **kwargs: Any) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("GET", "/v1/datasets", params=kwargs))

    async def update(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request("PATCH", f"/v1/datasets/{dataset_id}", json_body=kwargs),
        )

    async def delete(self, dataset_id: str) -> dict[str, Any]:
        return cast(dict[str, Any], await self._t.request("DELETE", f"/v1/datasets/{dataset_id}"))

    async def create_version(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Snapshot the current dataset."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST", f"/v1/datasets/{quote(dataset_id, safe='')}/versions", json_body=kwargs
            ),
        )

    async def list_versions(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """List saved versions for a dataset."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "GET", f"/v1/datasets/{quote(dataset_id, safe='')}/versions", params=kwargs
            ),
        )

    async def get_version(self, version_id: str) -> dict[str, Any]:
        """Fetch a saved dataset version."""
        return cast(
            dict[str, Any],
            await self._t.request("GET", f"/v1/datasets/versions/{quote(version_id, safe='')}"),
        )

    async def generate_items(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Generate and add examples with a configured model."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"/v1/datasets/{quote(dataset_id, safe='')}/items/generate",
                json_body=kwargs,
            ),
        )

    async def generate_safety_cases(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        """Add built-in safety cases to a dataset."""
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST",
                f"/v1/datasets/{quote(dataset_id, safe='')}/items/generate-redteam",
                json_body=kwargs,
            ),
        )

    async def create_item(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request("POST", f"/v1/datasets/{dataset_id}/items", json_body=kwargs),
        )

    async def create_item_batch(self, dataset_id: str, **kwargs: Any) -> dict[str, Any]:
        return cast(
            dict[str, Any],
            await self._t.request(
                "POST", f"/v1/datasets/{dataset_id}/items/batch", json_body=kwargs
            ),
        )
