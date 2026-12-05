package everstack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const (
	memoryCreateFixture = `{"collection":{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}}`
	memoryListFixture   = `{"collections":[{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}]}`
	memoryGetFixture    = `{"collection":{"created_at":"2026-11-24T16:51:18+05:30","description":"probe","distance_metric":"cosine","document_count":0,"embedding_dimension":1536,"embedding_model":"text-embedding-3-small","id":"5c426485-e6ef-4bae-b3f5-abe98526f903","metadata":{"team":"sdk"},"name":"sdkfix","tenant_id":"00000000-0000-0000-0000-0000000000aa","updated_at":"2026-11-24T16:51:18+05:30"}}`
	memoryAddFixture    = `{"chunks_created":2,"document_ids":["e3f19c91-b497-4613-a4f4-9fb0813c08df","be069ee7-7ac2-4441-bb91-8e216e087154"]}`
	memoryQueryFixture  = `{"results":[{"chunk_index":0,"chunk_text":"The capital of France is Paris.","document_id":"e3f19c91-b497-4613-a4f4-9fb0813c08df","metadata":{"source":"probe","topic":"geo"},"score":1},{"chunk_index":0,"chunk_text":"Water boils at 100 degrees Celsius.","document_id":"be069ee7-7ac2-4441-bb91-8e216e087154","metadata":{},"score":1}]}`

	scoreCreateFixture = `{
  "score": {
    "id": "fcda4593-a56f-43ff-a671-70d8b6a158b0",
    "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
    "timestamp": "2026-11-24T11:22:01.292223Z",
    "created_at": "2026-11-24T11:22:01.292223Z",
    "updated_at": "2026-11-24T11:22:01.292223Z",
    "name": "accuracy",
    "source": "API",
    "data_type": "NUMERIC",
    "numeric_value": 0.9,
    "comment": "probe"
  }
}`
	scoreBooleanFixture = `{
  "score": {
    "id": "4329e899-f203-47e0-b29f-5e93b6bb04da",
    "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
    "timestamp": "2026-11-24T11:22:01.662672Z",
    "created_at": "2026-11-24T11:22:01.662672Z",
    "updated_at": "2026-11-24T11:22:01.662672Z",
    "name": "ok",
    "source": "API",
    "data_type": "BOOLEAN",
    "numeric_value": 1,
    "boolean_value": true
  }
}`
	scoreVerdictFixture = `{
  "score": {
    "id": "bba5fa3d-ddb4-4845-9fcb-63128934a6c6",
    "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
    "timestamp": "2026-11-24T11:22:01.637031Z",
    "created_at": "2026-11-24T11:22:01.637031Z",
    "updated_at": "2026-11-24T11:22:01.637031Z",
    "name": "fix_attempt_verdict",
    "source": "API",
    "data_type": "CATEGORICAL",
    "string_value": "win"
  }
}`
	scoreListFixture = `{
  "scores": [
    {
      "id": "4329e899-f203-47e0-b29f-5e93b6bb04da",
      "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
      "timestamp": "2026-11-24T11:22:01Z",
      "created_at": "2026-11-24T11:22:01Z",
      "updated_at": "2026-11-24T11:22:01Z",
      "name": "ok",
      "source": "API",
      "data_type": "BOOLEAN",
      "numeric_value": 1,
      "boolean_value": true
    },
    {
      "id": "bba5fa3d-ddb4-4845-9fcb-63128934a6c6",
      "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
      "timestamp": "2026-11-24T11:22:01Z",
      "created_at": "2026-11-24T11:22:01Z",
      "updated_at": "2026-11-24T11:22:01Z",
      "name": "fix_attempt_verdict",
      "source": "API",
      "data_type": "CATEGORICAL",
      "string_value": "win"
    },
    {
      "id": "fcda4593-a56f-43ff-a671-70d8b6a158b0",
      "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
      "timestamp": "2026-11-24T11:22:01Z",
      "created_at": "2026-11-24T11:22:01Z",
      "updated_at": "2026-11-24T11:22:01Z",
      "name": "accuracy",
      "source": "API",
      "data_type": "NUMERIC",
      "numeric_value": 0.9,
      "comment": "probe"
    }
  ]
}`
	captureFixture = `{
  "observation": {
    "id": "8345af35-a88c-462f-8b00-2dd51e49f2dc",
    "trace_id": "b2538ab50a384897a78e1c7cf19961c9",
    "name": "TimeoutError",
    "type": "EVENT",
    "source": "SDK",
    "start_time": "2026-11-24T11:22:34.472199Z",
    "level": "ERROR",
    "status_message": "upstream timed out after 30s",
    "model": "gpt-4o",
    "metadata": {
      "error.type": "TimeoutError",
      "http.status_code": "504",
      "llm.provider": "openai"
    },
    "created_at": "2026-11-24T11:22:34.472199Z",
    "updated_at": "2026-11-24T11:22:34.472199Z"
  }
}`
)

func TestMemoryCollectionsParity(t *testing.T) {
	ctx := context.Background()
	t.Run("list", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "GET", "/v1/memory/collections", "")
			fmt.Fprint(w, memoryListFixture)
		})
		collections, err := client.Memory.Collections.List(ctx)
		if err != nil || len(collections) != 1 || collections[0].Name != "sdkfix" || collections[0].EmbeddingDimension != 1536 {
			t.Fatalf("collections = %+v, error = %v", collections, err)
		}
	})

	t.Run("get with escaped name", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "GET", "/v1/memory/collections/my%20docs%2F2", "")
			fmt.Fprint(w, memoryGetFixture)
		})
		collection, err := client.Memory.Collections.Get(ctx, "my docs/2")
		if err != nil || collection.Name != "sdkfix" || collection.Metadata["team"] != "sdk" {
			t.Fatalf("collection = %+v, error = %v", collection, err)
		}
	})

	t.Run("create omits zero fields", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/memory/collections", `{"name":"sdkfix","description":"probe","metadata":{"team":"sdk"}}`)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, memoryCreateFixture)
		})
		collection, err := client.Memory.Collections.Create(ctx, &MemoryCollectionCreateParams{Name: "sdkfix", Description: "probe", Metadata: map[string]string{"team": "sdk"}})
		if err != nil || collection.ID != "5c426485-e6ef-4bae-b3f5-abe98526f903" || collection.DistanceMetric != "cosine" {
			t.Fatalf("collection = %+v, error = %v", collection, err)
		}
	})

	t.Run("add documents", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/memory/collections/my%20docs%2F2/documents", `{"documents":[{"content":"The capital of France is Paris.","metadata":{"topic":"geo"},"source":"probe"},{"content":"Water boils at 100 degrees Celsius."}]}`)
			fmt.Fprint(w, memoryAddFixture)
		})
		result, err := client.Memory.Collections.AddDocuments(ctx, "my docs/2", &MemoryAddDocumentsParams{Documents: []MemoryDocument{{Content: "The capital of France is Paris.", Metadata: map[string]string{"topic": "geo"}, Source: "probe"}, {Content: "Water boils at 100 degrees Celsius."}}})
		if err != nil || result.ChunksCreated != 2 || len(result.DocumentIDs) != 2 {
			t.Fatalf("result = %+v, error = %v", result, err)
		}
	})

	t.Run("query", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/memory/collections/sdkfix/query", `{"query":"capital of France","top_k":2}`)
			fmt.Fprint(w, memoryQueryFixture)
		})
		results, err := client.Memory.Collections.Query(ctx, "sdkfix", &MemoryQueryParams{Query: "capital of France", TopK: 2})
		if err != nil || len(results) != 2 || results[0].ChunkText != "The capital of France is Paris." || results[0].Score != 1 {
			t.Fatalf("results = %+v, error = %v", results, err)
		}
	})

	t.Run("delete document", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "DELETE", "/v1/memory/collections/my%20docs%2F2/documents/document%2Fone", "")
			fmt.Fprint(w, `{"success":true}`)
		})
		if err := client.Memory.Collections.DeleteDocument(ctx, "my docs/2", "document/one"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("delete collection", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "DELETE", "/v1/memory/collections/sdkfix", "")
			fmt.Fprint(w, `{"success":true}`)
		})
		if err := client.Memory.Collections.Delete(ctx, "sdkfix"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMemoryCollectionsErrors(t *testing.T) {
	ctx := context.Background()
	t.Run("string error", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"collection \"missing\" not found"}`)
		})
		_, err := client.Memory.Collections.Get(ctx, "missing")
		var apiErr *APIError
		var notFound *NotFoundError
		if !errors.As(err, &notFound) || !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || apiErr.Message != `collection "missing" not found` {
			t.Fatalf("error = %T %v", err, err)
		}
	})

	t.Run("duplicate name", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/memory/collections", `{"name":"sdkfix"}`)
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"failed to create collection: ERROR: duplicate key value violates unique constraint \"memory_collections_tenant_id_name_key\" (SQLSTATE 23505)"}`)
		})
		_, err := client.Memory.Collections.Create(ctx, &MemoryCollectionCreateParams{Name: "sdkfix"})
		var internal *InternalServerError
		if !errors.As(err, &internal) || !strings.Contains(internal.Message, "memory_collections_tenant_id_name_key") {
			t.Fatalf("error = %T %v", err, err)
		}
	})

	t.Run("nil params", func(t *testing.T) {
		client := parityClient(t, func(http.ResponseWriter, *http.Request) { t.Fatal("server called") })
		if _, err := client.Memory.Collections.Create(ctx, nil); err == nil {
			t.Fatal("Create nil params returned no error")
		}
		if _, err := client.Memory.Collections.AddDocuments(ctx, "sdkfix", nil); err == nil {
			t.Fatal("AddDocuments nil params returned no error")
		}
		if _, err := client.Memory.Collections.Query(ctx, "sdkfix", nil); err == nil {
			t.Fatal("Query nil params returned no error")
		}
	})
}

func TestTraceScoresParity(t *testing.T) {
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	ctx := context.Background()
	t.Run("list", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/scores/list", `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)
			fmt.Fprint(w, scoreListFixture)
		})
		scores, err := client.Traces.Scores.List(ctx, traceID)
		if err != nil || len(scores) != 3 || scores[0].BooleanValue == nil || !*scores[0].BooleanValue || scores[2].NumericValue == nil || *scores[2].NumericValue != 0.9 {
			t.Fatalf("scores = %+v, error = %v", scores, err)
		}
	})

	t.Run("create numeric", func(t *testing.T) {
		value := 0.9
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/scores", `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","name":"accuracy","source":"API","dataType":"NUMERIC","numericValue":0.9,"comment":"probe"}`)
			fmt.Fprint(w, scoreCreateFixture)
		})
		score, err := client.Traces.Scores.Create(ctx, TraceScoreCreate{TraceID: traceID, Name: "accuracy", DataType: "NUMERIC", NumericValue: &value, Comment: "probe"})
		if err != nil || score.Name != "accuracy" || score.NumericValue == nil || *score.NumericValue != 0.9 {
			t.Fatalf("score = %+v, error = %v", score, err)
		}
	})

	t.Run("create boolean", func(t *testing.T) {
		value := true
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/scores", `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","name":"ok","source":"API","dataType":"BOOLEAN","booleanValue":true}`)
			fmt.Fprint(w, scoreBooleanFixture)
		})
		score, err := client.Traces.Scores.Create(ctx, TraceScoreCreate{TraceID: traceID, Name: "ok", DataType: "BOOLEAN", BooleanValue: &value})
		if err != nil || score.BooleanValue == nil || !*score.BooleanValue || score.NumericValue == nil || *score.NumericValue != 1 {
			t.Fatalf("score = %+v, error = %v", score, err)
		}
	})

	t.Run("verdict", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/scores", `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","name":"fix_attempt_verdict","source":"API","dataType":"CATEGORICAL","stringValue":"win"}`)
			fmt.Fprint(w, scoreVerdictFixture)
		})
		score, err := client.Traces.Scores.Verdict(ctx, traceID, VerdictWin, nil)
		if err != nil || score.StringValue == nil || *score.StringValue != "win" || score.Name != FixAttemptVerdictName {
			t.Fatalf("score = %+v, error = %v", score, err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/scores/delete", `{"scoreId":"fcda4593-a56f-43ff-a671-70d8b6a158b0","traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)
			fmt.Fprint(w, `{}`)
		})
		if err := client.Traces.Scores.Delete(ctx, traceID, "fcda4593-a56f-43ff-a671-70d8b6a158b0"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTraceCaptureParity(t *testing.T) {
	ctx := context.Background()
	t.Run("exception", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.EscapedPath() != "/v1/traces/observations/custom" {
				t.Fatalf("request = %s %s", r.Method, r.URL.EscapedPath())
			}
			body := readJSONObject(t, r)
			traceID, ok := body["traceId"].(string)
			if !ok || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(traceID) {
				t.Fatalf("traceId = %#v", body["traceId"])
			}
			delete(body, "traceId")
			want := map[string]any{
				"level":         "ERROR",
				"metadata":      map[string]any{"error.type": "net.OpError", "http.status_code": "504", "llm.provider": "openai"},
				"model":         "gpt-4o",
				"name":          "net.OpError",
				"source":        "SDK",
				"statusMessage": "read: upstream timed out after 30s",
				"type":          "EVENT",
			}
			if !reflect.DeepEqual(body, want) {
				t.Fatalf("body = %#v, want %#v", body, want)
			}
			fmt.Fprint(w, captureFixture)
		})
		result, err := client.Traces.CaptureException(ctx, &net.OpError{Op: "read", Err: errors.New("upstream timed out after 30s")}, &CaptureOptions{Provider: "openai", Model: "gpt-4o", StatusCode: 504})
		observation, _ := result["observation"].(map[string]any)
		if err != nil || observation["name"] != "TimeoutError" || observation["source"] != "SDK" {
			t.Fatalf("result = %#v, error = %v", result, err)
		}
	})

	t.Run("message", func(t *testing.T) {
		client := parityClient(t, func(w http.ResponseWriter, r *http.Request) {
			assertRequest(t, r, "POST", "/v1/traces/observations/custom", `{"level":"ERROR","metadata":{"error.type":"override","request.id":"req-1"},"name":"message","source":"SDK","statusMessage":"worker unavailable","traceId":"trace-1","type":"EVENT"}`)
			fmt.Fprint(w, captureFixture)
		})
		_, err := client.Traces.CaptureMessage(ctx, "worker unavailable", &CaptureOptions{TraceID: "trace-1", Context: map[string]string{"request.id": "req-1", "error.type": "override"}})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("nil exception", func(t *testing.T) {
		client := parityClient(t, func(http.ResponseWriter, *http.Request) { t.Fatal("server called") })
		if _, err := client.Traces.CaptureException(ctx, nil, nil); err == nil {
			t.Fatal("nil exception returned no error")
		}
	})
}

func parityClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := newMockServer(t, handler)
	t.Cleanup(srv.Close)
	return NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client))
}

func assertRequest(t *testing.T, request *http.Request, method, escapedPath, body string) {
	t.Helper()
	if request.Method != method || request.URL.EscapedPath() != escapedPath {
		t.Fatalf("request = %s %s, want %s %s", request.Method, request.URL.EscapedPath(), method, escapedPath)
	}
	var data []byte
	if request.Body != nil {
		var err error
		data, err = io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
	}
	if string(data) != body {
		t.Fatalf("body = %s, want %s", data, body)
	}
}

func readJSONObject(t *testing.T, request *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}
