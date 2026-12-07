"""Tests for the resources exposed by both SDK clients."""

from everstack import AsyncEverstack, Everstack


def assert_default_resources(client):
    assert client.chat is not None
    assert client.embeddings is not None
    assert client.models is not None
    assert client.audio is not None
    assert client.images is not None
    assert client.moderations is not None
    assert client.rerank is not None
    assert client.responses is not None
    assert client.agents is not None
    assert client.datasets is not None
    assert client.evaluations is not None
    assert client.observability is not None


def test_default_resources():
    with Everstack(api_key="pk_test", base_url="http://test") as client:
        assert_default_resources(client)


async def test_async_default_resources():
    async with AsyncEverstack(api_key="pk_test", base_url="http://test") as client:
        assert_default_resources(client)
