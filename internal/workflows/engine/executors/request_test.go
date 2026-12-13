package executors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func requestServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	t.Cleanup(httpclient.SetPublicEndpointsForTest(false))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestWorkflowRequestStructuredBodies(t *testing.T) {
	const secret = "sensitive-token"
	base := requestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "a&b" || r.URL.Query().Get("other") != "value" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("missing request fields")
		}
		switch r.Header.Get("Content-Type") {
		case "application/json":
			var input map[string]any
			if json.NewDecoder(r.Body).Decode(&input) != nil || input["count"] != float64(0) || input["enabled"] != false || input["text"] != "a\"b\nc" {
				t.Error("incorrect JSON body")
			}
		case "application/x-www-form-urlencoded":
			if err := r.ParseForm(); err != nil || !reflect.DeepEqual(r.PostForm["tag"], []string{"a&b", "c=d"}) {
				t.Error("form encoding failed")
			}
		default:
			t.Error("missing content type")
		}
		fmt.Fprint(w, "received")
	})
	for _, mode := range []string{"json", "form"} {
		t.Run(mode, func(t *testing.T) {
			ec := engine.NewExecutionContext()
			ec.Metadata["token"] = secret
			ec.SetVariable("count", float64(0))
			ec.SetVariable("text", "a\"b\nc")
			n := httpNode(base + "/" + secret + "?other=value")
			n.Config["query"] = map[string]any{"q": "a&b"}
			n.Config["headers"] = map[string]any{"Authorization": "Bearer {{$meta.token}}"}
			n.Config["bodyMode"] = mode
			n.Config["jsonBody"] = map[string]any{"count": "{{$var.count}}", "enabled": false, "text": "{{$var.text}}", "tag": []any{"a&b", "c=d"}}
			res := executeRequest(context.Background(), n, ec, mode == "form")
			if res.Error != nil || res.Output["body"] != "received" || res.Output["url"] != base || ec.NodeData["url"] != base {
				t.Fatalf("unexpected request result %+v", res)
			}
		})
	}
}

func TestWorkflowCursorPages(t *testing.T) {
	const cursor = "https://example.invalid/next?x=y&token=abc"
	var hits atomic.Int32
	base := requestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/catalog" || r.URL.Query().Get("q") != "open" {
			t.Error("changed path or query")
		}
		switch hits.Add(1) {
		case 1:
			if r.URL.Query().Has("after") {
				t.Error("unexpected first cursor")
			}
			json.NewEncoder(w).Encode(map[string]any{"rows": []string{"a"}, "meta": map[string]any{"next": cursor}})
		case 2:
			if r.URL.Query().Get("after") != cursor {
				t.Error("cursor must be a single query value")
			}
			fmt.Fprint(w, `{"rows":["b"],"meta":{"next":null}}`)
		default:
			t.Error("unexpected page")
		}
	})
	n := &engine.GraphNode{Type: "httpRequest", Config: map[string]any{"url": base + "/catalog?q=open", "pagination": map[string]any{"mode": "cursor", "parameter": "after", "itemsPath": "rows", "cursorPath": "meta.next"}}}
	res := (&HTTPRequestExecutor{}).Execute(context.Background(), n, engine.NewExecutionContext())
	if res.Error != nil || !reflect.DeepEqual(res.Output["items"], []any{"a", "b"}) || res.Output["pages"] != 2 || res.Output["limited"] != false {
		t.Fatalf("cursor result %+v", res)
	}
}
func TestWorkflowPageBounds(t *testing.T) {
	base := requestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"rows":[%q],"next":"same"}`, r.URL.Query().Get("page"))
	})
	pag := map[string]any{"mode": "page", "parameter": "page", "startPage": 0, "maxPages": 2, "itemsPath": "rows"}
	n := &engine.GraphNode{Type: "httpRequest", Config: map[string]any{"url": base, "pagination": pag}}
	run := func() engine.NodeResult {
		return (&HTTPRequestExecutor{}).Execute(context.Background(), n, engine.NewExecutionContext())
	}
	res := run()
	if res.Error != nil || !reflect.DeepEqual(res.Output["items"], []any{"0", "1"}) || res.Output["limited"] != true {
		t.Fatal(res)
	}
	pag["mode"] = "cursor"
	pag["cursorPath"] = "next"
	if res = run(); res.Error == nil || !strings.Contains(res.Error.Error(), "repeated") {
		t.Fatal(res)
	}
	pag["maxPages"] = 21
	if res = run(); res.Error == nil {
		t.Fatal("ignored page cap")
	}
	pag["maxPages"] = 3
	n.Config["method"] = "POST"
	if res = run(); res.Error == nil {
		t.Fatal("paginated POST")
	}
}

func TestWorkflowRequestRetriesAndRouting(t *testing.T) {
	var hits atomic.Int32
	base := requestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) != 2 {
			w.WriteHeader(503)
		}
	})
	n := &engine.GraphNode{Type: "httpRequest", Config: map[string]any{"url": base, "retries": 1, "failOnError": true}}
	result := executeRequest(context.Background(), n, engine.NewExecutionContext(), false)
	if result.Error != nil || hits.Load() != 2 {
		t.Fatal("did not retry", result)
	}
	n.Config["retries"] = 0
	result = executeRequest(context.Background(), n, engine.NewExecutionContext(), true)
	if result.Error == nil || hits.Load() != 3 {
		t.Fatal("explicit zero retries ignored", result)
	}
	n.Config["failOnError"] = false
	result = executeRequest(context.Background(), n, engine.NewExecutionContext(), false)
	if result.Error != nil || result.Output["status_code"] != 503 {
		t.Fatal("legacy status handling", result)
	}
	n.Config["failOnError"] = true
	result = executeRequest(context.Background(), n, engine.NewExecutionContext(), false)
	if result.Error == nil || !strings.Contains(result.Error.Error(), "503") {
		t.Fatal("required status failure", result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n.Config["retries"] = 3
	n.Config["url"] = base + "/secret?token=secret"
	result = executeRequest(ctx, n, engine.NewExecutionContext(), false)
	if !errors.Is(result.Error, context.Canceled) || strings.Contains(result.Error.Error(), "secret") || hits.Load() != 5 {
		t.Fatal("credential leakage or canceled call retried", result)
	}
}

func TestWorkflowFunctionNestedMappingsAndBound(t *testing.T) {
	ec := engine.NewExecutionContext()
	ec.SetVariable("n", float64(9))
	ec.SetVariable("token", "{{$var.n}}")
	mapped := map[string]any{"config": map[string]any{"count": "{{$var.n}}", "text": "{{$var.token}}", "list": []any{false, "{{$var.n}}"}}, "num": "$var.n"}
	node := &engine.GraphNode{Config: map[string]any{"parameterMappings": mapped}}
	args, err := (&FunctionExecutor{}).buildArguments(node, ec)
	if err != nil || args["num"] != float64(9) || !reflect.DeepEqual(args["config"], map[string]any{"count": float64(9), "text": "{{$var.n}}", "list": []any{false, float64(9)}}) {
		t.Fatal(args, err)
	}
	ec.SetVariable("large", strings.Repeat("a", 1<<19))
	if _, err := ec.MapValue([]any{"{{$var.large}}", "{{$var.large}}", "{{$var.large}}"}, nil); err == nil {
		t.Fatal("mapped value exceeds budget")
	}
}
