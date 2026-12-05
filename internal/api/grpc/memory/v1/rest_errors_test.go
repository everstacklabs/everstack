package v1

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	gwruntime "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"

	"github.com/everstacklabs/everstack/internal/memory"
	memorypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
)

// failingCreateStore is the mock store with CreateCollection returning err.
type failingCreateStore struct {
	*mockVectorStore
	err error
}

func (f *failingCreateStore) CreateCollection(context.Context, string, memory.CollectionOptions) (*memory.Collection, error) {
	return nil, f.err
}

func serveREST(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := gwruntime.NewServeMux()
	if err := srv.RegisterGateway(context.Background(), mux, "", nil); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(tenantCtx("tenant-a"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// Memory disabled: every store-backed REST route used to dereference the nil
// store and crash the request. They now answer 503 like the Connect handlers.
func TestMemoryRESTRoutesAnswer503WithoutABackend(t *testing.T) {
	srv := CreateServer(context.Background())
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/memory/collections", `{"name":"c"}`},
		{http.MethodGet, "/v1/memory/collections", ""},
		{http.MethodGet, "/v1/memory/collections/c", ""},
		{http.MethodDelete, "/v1/memory/collections/c", ""},
		{http.MethodPost, "/v1/memory/collections/c/documents", `{"documents":[{"content":"x"}]}`},
		{http.MethodDelete, "/v1/memory/collections/c/documents/d1", ""},
		{http.MethodPost, "/v1/memory/collections/c/query", `{"query":"x"}`},
	} {
		rec := serveREST(t, srv, tc.method, tc.path, tc.body)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "memory backend not configured") {
			t.Fatalf("%s %s: want 503 backend not configured, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCreateCollectionDuplicateNameIsAConflict(t *testing.T) {
	store := &failingCreateStore{mockVectorStore: newMockVectorStore(), err: fmt.Errorf("%w: %q", memory.ErrCollectionExists, "docs")}
	srv := CreateServerWithDeps(context.Background(), store, &mockEmbedder{dimension: 128}, "test-model", 128)

	rec := serveREST(t, srv, http.MethodPost, "/v1/memory/collections", `{"name":"docs"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `already exists`) {
		t.Fatalf("REST duplicate: want 409, got %d %s", rec.Code, rec.Body.String())
	}

	_, err := srv.CreateCollection(tenantCtx("tenant-a"), connect.NewRequest(&memorypb.CreateCollectionRequest{Name: "docs"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("Connect duplicate: want AlreadyExists, got %v", err)
	}
}

// An unexpected store failure must not put driver or SQL text in the body.
func TestCreateCollectionFailureHidesStoreDetail(t *testing.T) {
	leak := errors.New(`failed to create collection: ERROR: relation "memory_collections" does not exist (SQLSTATE 42P01)`)
	store := &failingCreateStore{mockVectorStore: newMockVectorStore(), err: leak}
	srv := CreateServerWithDeps(context.Background(), store, &mockEmbedder{dimension: 128}, "test-model", 128)

	rec := serveREST(t, srv, http.MethodPost, "/v1/memory/collections", `{"name":"docs"}`)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "memory_collections") {
		t.Fatalf("REST failure: want 500 without SQL detail, got %d %s", rec.Code, rec.Body.String())
	}
	_, err := srv.CreateCollection(tenantCtx("tenant-a"), connect.NewRequest(&memorypb.CreateCollectionRequest{Name: "docs"}))
	if connect.CodeOf(err) != connect.CodeInternal || strings.Contains(err.Error(), "memory_collections") {
		t.Fatalf("Connect failure: want Internal without SQL detail, got %v", err)
	}
}

// The mock store, like Qdrant, Pinecone and Weaviate, has no typed duplicate
// error: it would silently overwrite. The pre-check must still answer 409 /
// AlreadyExists for a name the tenant already uses.
func TestCreateCollectionDuplicateIsAConflictOnAnyBackend(t *testing.T) {
	srv, _ := newTestServer()
	if rec := serveREST(t, srv, http.MethodPost, "/v1/memory/collections", `{"name":"docs"}`); rec.Code != http.StatusCreated {
		t.Fatalf("first create: %d %s", rec.Code, rec.Body.String())
	}
	if rec := serveREST(t, srv, http.MethodPost, "/v1/memory/collections", `{"name":"docs"}`); rec.Code != http.StatusConflict {
		t.Fatalf("REST second create: want 409, got %d %s", rec.Code, rec.Body.String())
	}
	_, err := srv.CreateCollection(tenantCtx("tenant-a"), connect.NewRequest(&memorypb.CreateCollectionRequest{Name: "docs"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("Connect second create: want AlreadyExists, got %v", err)
	}
}
