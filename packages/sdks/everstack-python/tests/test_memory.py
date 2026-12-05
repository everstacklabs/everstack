"""Memory collection wire compatibility for sync and async clients."""

import inspect
import json

import pytest

from everstack import AsyncEverstack, Everstack, InternalServerError, NotFoundError


CREATE_COLLECTION_RESPONSE = '{"collection":{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}}'
LIST_COLLECTIONS_RESPONSE = '{"collections":[{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}]}'
GET_COLLECTION_RESPONSE = '{"collection":{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}}'
ADD_DOCUMENTS_RESPONSE = '{"chunks_created":2,"document_ids":["e3f19c91-b497-4613-a4f4-9fb0813c08df","be069ee7-7ac2-4441-bb91-8e216e087154"]}'
QUERY_RESPONSE = '{"results":[{"chunk_index":0,"chunk_text":"The capital of France is Paris.","document_id":"e3f19c91-b497-4613-a4f4-9fb0813c08df","metadata":{"source":"probe","topic":"geo"},"score":1},{"chunk_index":0,"chunk_text":"Water boils at 100 degrees Celsius.","document_id":"be069ee7-7ac2-4441-bb91-8e216e087154","metadata":{},"score":1}]}'
SUCCESS_RESPONSE = '{"success":true}'
NOT_FOUND_RESPONSE = '{"error":"collection \\"missing\\" not found"}'
DUPLICATE_RESPONSE = '{"error":"failed to create collection: ERROR: duplicate key value violates unique constraint \\"memory_collections_tenant_id_name_key\\" (SQLSTATE 23505)"}'


@pytest.fixture(params=[Everstack, AsyncEverstack], ids=["sync", "async"])
def client_class(request):
    return request.param


async def call(method, *args, **kwargs):
    result = method(*args, **kwargs)
    return await result if inspect.isawaitable(result) else result


@pytest.fixture
async def client(client_class):
    instance = client_class("pk_test", base_url="https://instance.test")
    yield instance
    await call(instance.close)


def assert_request(httpx_mock, method, url, json_body=None):
    request = httpx_mock.get_request()
    assert request.method == method
    assert str(request.url) == url
    if json_body is None:
        assert request.content == b""
    else:
        assert json.loads(request.content) == json_body


async def test_list_collections(client, httpx_mock):
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test/v1/memory/collections",
        text=LIST_COLLECTIONS_RESPONSE,
    )

    result = await call(client.memory.collections.list)

    assert result == json.loads(LIST_COLLECTIONS_RESPONSE)
    assert_request(httpx_mock, "GET", "https://instance.test/v1/memory/collections")


async def test_get_collection_encodes_name(client, httpx_mock):
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test/v1/memory/collections/my%20docs%2F2",
        text=GET_COLLECTION_RESPONSE,
    )

    result = await call(client.memory.collections.get, "my docs/2")

    assert result == json.loads(GET_COLLECTION_RESPONSE)["collection"]
    assert_request(
        httpx_mock,
        "GET",
        "https://instance.test/v1/memory/collections/my%20docs%2F2",
    )


async def test_create_collection_omits_none_fields(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/memory/collections",
        text=CREATE_COLLECTION_RESPONSE,
        status_code=201,
    )

    result = await call(
        client.memory.collections.create,
        name="sdkfix",
        description="probe",
        metadata={"team": "sdk"},
    )

    assert result == json.loads(CREATE_COLLECTION_RESPONSE)["collection"]
    assert_request(
        httpx_mock,
        "POST",
        "https://instance.test/v1/memory/collections",
        {"name": "sdkfix", "description": "probe", "metadata": {"team": "sdk"}},
    )


async def test_delete_collection_encodes_name(client, httpx_mock):
    httpx_mock.add_response(
        method="DELETE",
        url="https://instance.test/v1/memory/collections/my%20docs%2F2",
        text=SUCCESS_RESPONSE,
    )

    result = await call(client.memory.collections.delete, "my docs/2")

    assert result == json.loads(SUCCESS_RESPONSE)
    assert_request(
        httpx_mock,
        "DELETE",
        "https://instance.test/v1/memory/collections/my%20docs%2F2",
    )


async def test_add_documents_exact_body(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/memory/collections/my%20docs%2F2/documents",
        text=ADD_DOCUMENTS_RESPONSE,
    )
    documents = [
        {
            "content": "The capital of France is Paris.",
            "metadata": {"topic": "geo"},
            "source": "probe",
        },
        {"content": "Water boils at 100 degrees Celsius."},
    ]

    result = await call(
        client.memory.collections.add_documents,
        "my docs/2",
        documents=documents,
    )

    assert result == json.loads(ADD_DOCUMENTS_RESPONSE)
    assert_request(
        httpx_mock,
        "POST",
        "https://instance.test/v1/memory/collections/my%20docs%2F2/documents",
        {"documents": documents},
    )


async def test_delete_document_encodes_each_path_segment(client, httpx_mock):
    httpx_mock.add_response(
        method="DELETE",
        url="https://instance.test/v1/memory/collections/my%20docs%2F2/documents/doc%2F1",
        text=SUCCESS_RESPONSE,
    )

    result = await call(client.memory.collections.delete_document, "my docs/2", "doc/1")

    assert result == json.loads(SUCCESS_RESPONSE)
    assert_request(
        httpx_mock,
        "DELETE",
        "https://instance.test/v1/memory/collections/my%20docs%2F2/documents/doc%2F1",
    )


async def test_query_collection_exact_body(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/memory/collections/my%20docs%2F2/query",
        text=QUERY_RESPONSE,
    )

    result = await call(
        client.memory.collections.query,
        "my docs/2",
        query="capital of France",
        top_k=2,
    )

    assert result == json.loads(QUERY_RESPONSE)
    assert_request(
        httpx_mock,
        "POST",
        "https://instance.test/v1/memory/collections/my%20docs%2F2/query",
        {"query": "capital of France", "top_k": 2},
    )


async def test_string_error_preserved_for_not_found(client, httpx_mock):
    httpx_mock.add_response(
        method="GET",
        url="https://instance.test/v1/memory/collections/missing",
        text=NOT_FOUND_RESPONSE,
        status_code=404,
    )

    with pytest.raises(NotFoundError) as error:
        await call(client.memory.collections.get, "missing")

    assert 'collection "missing" not found' in error.value.message
    assert_request(
        httpx_mock,
        "GET",
        "https://instance.test/v1/memory/collections/missing",
    )


async def test_string_error_preserved_for_duplicate_name(client, httpx_mock):
    httpx_mock.add_response(
        method="POST",
        url="https://instance.test/v1/memory/collections",
        text=DUPLICATE_RESPONSE,
        status_code=500,
    )

    with pytest.raises(InternalServerError) as error:
        await call(client.memory.collections.create, name="sdkfix")

    assert error.value.message == (
        "failed to create collection: ERROR: duplicate key value violates unique constraint "
        '"memory_collections_tenant_id_name_key" (SQLSTATE 23505)'
    )
    assert_request(
        httpx_mock,
        "POST",
        "https://instance.test/v1/memory/collections",
        {"name": "sdkfix"},
    )


def test_top_level_message_wins_over_string_error():
    from everstack._errors import AuthenticationError, _raise_for_status

    with pytest.raises(AuthenticationError) as info:
        _raise_for_status(401, {"error": "unauthorized", "message": "API key expired"})
    assert "API key expired" in str(info.value)
