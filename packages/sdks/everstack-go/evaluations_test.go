package everstack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestEvaluationLifecycle(t *testing.T) {
	requests := []struct{ method, uri, body, response string }{
		{"POST", "/v1/evaluations", `{"evaluation":{"name":"Travel","revision":3}}`, `{"evaluation":{"id":"eval"}}`},
		{"POST", "/v1/evaluations/eval/checks", `{"name":"build-1"}`, `{"run_id":"run"}`},
		{"GET", "/v1/evaluations/eval/checks/run", "", `{"status":"completed"}`},
		{"GET", "/v1/comparisons/diff/rows?change=worse&limit=20", "", `{"total":6}`},
		{"POST", "/v1/evaluations/quality/datasets", `{"evaluation_id":"eval"}`, `{"measures":[]}`},
		{"POST", "/v1/datasets/questions/versions", `{"label":"Original"}`, `{"version":{"id":"v1"}}`},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(requests) == 0 {
			t.Error("unexpected request")
			w.WriteHeader(500)
			return
		}
		want := requests[0]
		requests = requests[1:]
		if r.Method != want.method || r.URL.RequestURI() != want.uri || r.Header.Get("x-evs-api-key") != "pk_test" {
			t.Errorf("wrong request: %s %s", r.Method, r.URL.RequestURI())
		}
		if want.body != "" {
			var body any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			got, _ := json.Marshal(body)
			if string(got) != want.body {
				t.Errorf("body = %s, want %s", got, want.body)
			}
		}
		fmt.Fprint(w, want.response)
	}))
	defer server.Close()
	c := NewClient("pk_test", WithBaseURL(server.URL))
	ctx := context.Background()
	if _, err := c.Evaluations.Save(ctx, map[string]any{"name": "Travel", "revision": 3}); err != nil {
		t.Fatal(err)
	}
	start, err := c.Evaluations.StartCheck(ctx, "eval", "build-1")
	if err != nil || start["run_id"] != "run" {
		t.Fatalf("start = %v, %v", start, err)
	}
	end, err := c.Evaluations.GetCheck(ctx, "eval", "run")
	if err != nil || end["status"] != "completed" {
		t.Fatalf("result = %v, %v", end, err)
	}
	if _, err := c.Evaluations.ComparisonRows(ctx, "diff", url.Values{"change": {"worse"}, "limit": {"20"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Evaluations.DatasetQuality(ctx, map[string]any{"evaluation_id": "eval"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Datasets.CreateVersion(ctx, "questions", map[string]any{"label": "Original"}); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 {
		t.Fatal("missing calls")
	}
}
