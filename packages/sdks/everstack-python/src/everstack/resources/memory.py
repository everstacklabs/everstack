"""Memory collections resource.

Example::

    from everstack import Everstack
    client = Everstack()
    client.memory.collections.create(name="docs")
    client.memory.collections.add_documents(
        "docs", documents=[{"content": "Hello"}]
    )
"""

# The public signatures intentionally match the SDK's Python 3.9 typing style.
# ruff: noqa: UP006, UP035, UP045

from __future__ import annotations

from typing import Any, Dict, List, Optional, cast
from urllib.parse import quote

from .._transport import AsyncTransport, Transport

_COLLECTIONS_PATH = "/v1/memory/collections"


def _collection_path(name: str) -> str:
    return f"{_COLLECTIONS_PATH}/{quote(name, safe='')}"


def _document_path(name: str, document_id: str) -> str:
    return f"{_collection_path(name)}/documents/{quote(document_id, safe='')}"


def _without_none(values: Dict[str, Any]) -> Dict[str, Any]:
    return {key: value for key, value in values.items() if value is not None}


def _as_dict(data: Any) -> Dict[str, Any]:
    return cast(Dict[str, Any], data)


def _unwrap_collection(data: Any) -> Dict[str, Any]:
    return cast(Dict[str, Any], _as_dict(data)["collection"])


class _Collections:
    """Synchronous memory collection operations."""

    def __init__(self, transport: Transport) -> None:
        self._transport = transport

    def list(self) -> Dict[str, Any]:
        """List memory collections."""
        return _as_dict(self._transport.request("GET", _COLLECTIONS_PATH))

    def get(self, name: str) -> Dict[str, Any]:
        """Get a memory collection by name."""
        return _unwrap_collection(self._transport.request("GET", _collection_path(name)))

    def create(
        self,
        *,
        name: str,
        description: Optional[str] = None,
        embedding_model: Optional[str] = None,
        embedding_dimension: Optional[int] = None,
        distance_metric: Optional[str] = None,
        metadata: Optional[Dict[str, str]] = None,
    ) -> Dict[str, Any]:
        """Create a memory collection."""
        body = _without_none(
            {
                "name": name,
                "description": description,
                "embedding_model": embedding_model,
                "embedding_dimension": embedding_dimension,
                "distance_metric": distance_metric,
                "metadata": metadata,
            }
        )
        return _unwrap_collection(
            self._transport.request("POST", _COLLECTIONS_PATH, json_body=body)
        )

    def delete(self, name: str) -> Dict[str, Any]:
        """Delete a memory collection."""
        return _as_dict(self._transport.request("DELETE", _collection_path(name)))

    def add_documents(
        self,
        name: str,
        *,
        documents: List[Dict[str, Any]],
        chunk_size: Optional[int] = None,
    ) -> Dict[str, Any]:
        """Add documents to a memory collection."""
        body = _without_none({"documents": documents, "chunk_size": chunk_size})
        return _as_dict(
            self._transport.request(
                "POST",
                f"{_collection_path(name)}/documents",
                json_body=body,
            )
        )

    def delete_document(self, name: str, document_id: str) -> Dict[str, Any]:
        """Delete a document from a memory collection."""
        return _as_dict(self._transport.request("DELETE", _document_path(name, document_id)))

    def query(
        self,
        name: str,
        *,
        query: str,
        top_k: Optional[int] = None,
        min_score: Optional[float] = None,
        metadata_filter: Optional[Dict[str, str]] = None,
    ) -> Dict[str, Any]:
        """Query a memory collection."""
        body = _without_none(
            {
                "query": query,
                "top_k": top_k,
                "min_score": min_score,
                "metadata_filter": metadata_filter,
            }
        )
        return _as_dict(
            self._transport.request(
                "POST",
                f"{_collection_path(name)}/query",
                json_body=body,
            )
        )


class Memory:
    """Synchronous memory resource."""

    collections: _Collections

    def __init__(self, transport: Transport) -> None:
        self.collections = _Collections(transport)


class _AsyncCollections:
    """Asynchronous memory collection operations."""

    def __init__(self, transport: AsyncTransport) -> None:
        self._transport = transport

    async def list(self) -> Dict[str, Any]:
        """List memory collections."""
        return _as_dict(await self._transport.request("GET", _COLLECTIONS_PATH))

    async def get(self, name: str) -> Dict[str, Any]:
        """Get a memory collection by name."""
        return _unwrap_collection(await self._transport.request("GET", _collection_path(name)))

    async def create(
        self,
        *,
        name: str,
        description: Optional[str] = None,
        embedding_model: Optional[str] = None,
        embedding_dimension: Optional[int] = None,
        distance_metric: Optional[str] = None,
        metadata: Optional[Dict[str, str]] = None,
    ) -> Dict[str, Any]:
        """Create a memory collection."""
        body = _without_none(
            {
                "name": name,
                "description": description,
                "embedding_model": embedding_model,
                "embedding_dimension": embedding_dimension,
                "distance_metric": distance_metric,
                "metadata": metadata,
            }
        )
        return _unwrap_collection(
            await self._transport.request("POST", _COLLECTIONS_PATH, json_body=body)
        )

    async def delete(self, name: str) -> Dict[str, Any]:
        """Delete a memory collection."""
        return _as_dict(await self._transport.request("DELETE", _collection_path(name)))

    async def add_documents(
        self,
        name: str,
        *,
        documents: List[Dict[str, Any]],
        chunk_size: Optional[int] = None,
    ) -> Dict[str, Any]:
        """Add documents to a memory collection."""
        body = _without_none({"documents": documents, "chunk_size": chunk_size})
        return _as_dict(
            await self._transport.request(
                "POST",
                f"{_collection_path(name)}/documents",
                json_body=body,
            )
        )

    async def delete_document(self, name: str, document_id: str) -> Dict[str, Any]:
        """Delete a document from a memory collection."""
        return _as_dict(
            await self._transport.request("DELETE", _document_path(name, document_id))
        )

    async def query(
        self,
        name: str,
        *,
        query: str,
        top_k: Optional[int] = None,
        min_score: Optional[float] = None,
        metadata_filter: Optional[Dict[str, str]] = None,
    ) -> Dict[str, Any]:
        """Query a memory collection."""
        body = _without_none(
            {
                "query": query,
                "top_k": top_k,
                "min_score": min_score,
                "metadata_filter": metadata_filter,
            }
        )
        return _as_dict(
            await self._transport.request(
                "POST",
                f"{_collection_path(name)}/query",
                json_body=body,
            )
        )


class AsyncMemory:
    """Asynchronous memory resource."""

    collections: _AsyncCollections

    def __init__(self, transport: AsyncTransport) -> None:
        self.collections = _AsyncCollections(transport)
