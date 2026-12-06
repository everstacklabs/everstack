package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	dto "github.com/prometheus/client_model/go"
)

func TestSandboxHistoryHTTP(t *testing.T) {
	const template = "/v1/sandbox/{sandbox_id}/logs/history"
	const path = "/v1/sandbox/sbx-a/logs/history"
	now := time.Now().UTC()
	store := &loghistory.MemStore{}
	const output = "private output owned by tenant a"
	rows := []loghistory.Row{
		{TenantID: "tenant-a", SandboxID: "sbx-a", BlockID: "new", TS: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Stream: "stdout", Line: output},
		{TenantID: "tenant-a", SandboxID: "sbx-a", BlockID: "old", TS: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour), Stream: "system", Source: "lifecycle", Line: "Sandbox ready"},
		{TenantID: "tenant-a", SandboxID: "sbx-a", BlockID: "outside-window", TS: now.Add(-48 * time.Hour), ExpiresAt: now.Add(time.Hour), Line: "outside plan window"},
	}
	if err := store.Insert(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	s := &Server{sandboxMgr: ownershipTestManager()}
	h := s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxLogHistoryHTTP))
	owner := verifiedTenantCtx("tenant-a")
	other := verifiedTenantCtx("tenant-b")
	disabled := serveRaw(t, template, h, http.MethodGet, path, owner)
	if disabled.Code != 200 || disabled.Body.String() != "{\"enabled\":false,\"retention_days\":0,\"rows\":[],\"next_cursor\":\"\",\"has_more\":false}\n" {
		t.Fatalf("disabled response: %d %s", disabled.Code, disabled.Body.String())
	}

	s.SetSandboxLogHistory(store, func(_ context.Context, tenant string) (int, bool) {
		if tenant != "tenant-a" {
			t.Fatalf("retention lookup used wrong tenant: %q", tenant)
		}
		return 1, true
	})

	foreign := serveRaw(t, template, h, http.MethodGet, path+"?tenant_id=tenant-a", other)
	missing := serveRaw(t, template, h, http.MethodGet, "/v1/sandbox/no-such-sandbox/logs/history", other)
	if foreign.Code != http.StatusNotFound || foreign.Code != missing.Code || foreign.Body.String() != missing.Body.String() {
		t.Fatalf("foreign = %d %q, missing = %d %q", foreign.Code, foreign.Body.String(), missing.Code, missing.Body.String())
	}
	if denied := serveRaw(t, template, h, http.MethodGet, path, retention.WithPolicy(owner, true)); denied.Code != http.StatusForbidden {
		t.Fatalf("zero retention got HTTP %d", denied.Code)
	}
	for _, bad := range []string{"direction=sideways", "from=yesterday", "to=now", "limit=1001", "cursor=bad", "filter=%5B%5B%5D%5D"} {
		if response := serveRaw(t, template, h, http.MethodGet, path+"?"+bad, owner); response.Code != http.StatusBadRequest {
			t.Fatalf("query %q got HTTP %d", bad, response.Code)
		}
	}

	get := func(path string) sandboxLogHistoryResponse {
		t.Helper()
		response := serveRaw(t, template, h, http.MethodGet, path, owner)
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response = %d %s", response.Code, response.Body.String())
		}
		var result sandboxLogHistoryResponse
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := get(path + "?limit=1&tenant_id=tenant-b&sandbox_id=sbx-b")
	if !first.Enabled || first.RetentionDays != 1 || !first.HasMore || first.NextCursor == "" ||
		len(first.Rows) != 1 || first.Rows[0].Line != output {
		t.Fatalf("first page: %+v", first)
	}
	older := get(path + "?cursor=" + url.QueryEscape(first.NextCursor))
	if older.HasMore || len(older.Rows) != 1 || older.Rows[0].Source != "lifecycle" {
		t.Fatalf("older page: %+v", older)
	}
	newer := get(path + "?direction=newer&cursor=" + url.QueryEscape(older.NextCursor) +
		"&filter=" + url.QueryEscape(`[[{"field":"stream","op":"=","value":"stdout"}]]`))
	if newer.HasMore || len(newer.Rows) != 1 || newer.Rows[0].Line != output {
		t.Fatalf("newer page: %+v", newer)
	}
}

type blockingHistoryReader struct {
	entered chan loghistory.Query
	release chan struct{}
}

func (r blockingHistoryReader) Query(ctx context.Context, q loghistory.Query) (*loghistory.Page, error) {
	r.entered <- q
	select {
	case <-r.release:
		return &loghistory.Page{Rows: []loghistory.Row{}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSandboxHistoryHTTPConcurrencyLimits(t *testing.T) {
	reader := blockingHistoryReader{entered: make(chan loghistory.Query, 32), release: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-reader.release:
		default:
			close(reader.release)
		}
	})
	s := &Server{}
	s.SetSandboxLogHistory(reader, func(context.Context, string) (int, bool) { return 30, true })
	request := func(tenant string) int {
		ctx := verifiedTenantCtx(tenant)
		inst := &sandbox.Instance{ID: "sandbox", Config: sandbox.InstanceConfig{TenantID: tenant}}
		ctx = context.WithValue(ctx, resolvedSandboxCtxKey{}, inst)
		req := httptest.NewRequest(http.MethodGet, "/logs/history", nil).WithContext(ctx)
		res := httptest.NewRecorder()
		s.HandleSandboxLogHistoryHTTP(res, req)
		return res.Code
	}
	start := func(tenant string) <-chan int {
		result := make(chan int, 1)
		go func() { result <- request(tenant) }()
		return result
	}
	expectEntry := func(tenant string) <-chan int {
		t.Helper()
		result := start(tenant)
		select {
		case q := <-reader.entered:
			if q.TenantID != tenant {
				t.Fatalf("reader received tenant %q, want %q", q.TenantID, tenant)
			}
		case code := <-result:
			t.Fatalf("tenant %s returned %d before entering the reader", tenant, code)
		case <-time.After(2 * time.Second):
			t.Fatal("request never entered the reader")
		}
		return result
	}
	expectLimited := func(tenant string) {
		t.Helper()
		select {
		case code := <-start(tenant):
			if code != http.StatusTooManyRequests {
				t.Errorf("tenant %s returned %d, want 429", tenant, code)
			}
		case <-reader.entered:
			t.Errorf("tenant %s reached the reader beyond the concurrency limit", tenant)
		case <-time.After(3 * time.Second):
			t.Error("over-limit request exceeded the wait limit")
		}
	}
	results := []<-chan int{expectEntry("tenant-a"), expectEntry("tenant-a")}
	expectLimited("tenant-a")
	for i := 0; i < 10; i++ {
		results = append(results, expectEntry(fmt.Sprintf("tenant-%d", i)))
	}
	expectLimited("overflow")
	waiting := start("waiting")
	select {
	case <-reader.entered:
		t.Fatal("waiting tenant exceeded the global limit")
	case code := <-waiting:
		t.Fatalf("waiting tenant returned %d without waiting for capacity", code)
	case <-time.After(100 * time.Millisecond):
	}
	close(reader.release)
	for _, result := range append(results, waiting) {
		if code := <-result; code != http.StatusOK {
			t.Errorf("admitted request returned %d", code)
		}
	}
	if code := request("tenant-a"); code != http.StatusOK {
		t.Errorf("retry after release returned %d", code)
	}
}

type historyReaderFunc func(context.Context, loghistory.Query) (*loghistory.Page, error)

func (f historyReaderFunc) Query(ctx context.Context, q loghistory.Query) (*loghistory.Page, error) {
	return f(ctx, q)
}

func TestSandboxHistoryHTTPReaderErrors(t *testing.T) {
	for _, code := range []int32{158, 307, 241, 159, 999, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			err := errors.New("synthetic private filter")
			if code != 0 {
				err = fmt.Errorf("wrapped: %w", &clickhouse.Exception{Code: code, Message: err.Error()})
			}
			s := &Server{sandboxMgr: ownershipTestManager()}
			s.SetSandboxLogHistory(historyReaderFunc(func(context.Context, loghistory.Query) (*loghistory.Page, error) {
				return nil, err
			}), func(context.Context, string) (int, bool) { return 30, true })
			reason := "range_too_large"
			if code == 0 || code == 999 {
				reason = "unavailable"
			}
			counter := sandboxHistoryReaderErrors.WithLabelValues(reason)
			var before, after dto.Metric
			if err := counter.Write(&before); err != nil {
				t.Fatal(err)
			}
			h := s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxLogHistoryHTTP))
			w := serveRaw(t, "/v1/sandbox/{sandbox_id}/logs/history", h, http.MethodGet,
				"/v1/sandbox/sbx-a/logs/history", verifiedTenantCtx("tenant-a"))
			if err := counter.Write(&after); err != nil {
				t.Fatal(err)
			}
			if got := after.GetCounter().GetValue() - before.GetCounter().GetValue(); got != 1 {
				t.Fatalf("reader error counter increased by %v, want 1", got)
			}
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			want := http.StatusUnprocessableEntity
			wantCode := "range_too_large"
			if code == 0 || code == 999 {
				want, wantCode = http.StatusServiceUnavailable, ""
			}
			if w.Code != want || body["code"] != wantCode || body["error"] == "" ||
				strings.Contains(w.Body.String(), "synthetic private filter") {
				t.Fatalf("unexpected response: %d %v", w.Code, body)
			}
		})
	}
}

func TestSandboxHistoryHTTPRetentionDoesNotUseQuerySlots(t *testing.T) {
	started := make(chan struct{}, 2)
	unblock := make(chan struct{})
	defer close(unblock)
	s := &Server{sandboxMgr: ownershipTestManager()}
	s.SetSandboxLogHistory(&loghistory.MemStore{}, func(ctx context.Context, _ string) (int, bool) {
		started <- struct{}{}
		select {
		case <-unblock:
			return 30, true
		case <-ctx.Done():
			return 0, false
		}
	})
	for i := 0; i < 2; i++ {
		go serveRaw(t, "/v1/sandbox/{sandbox_id}/logs/history",
			s.RequireSandboxOwnership(http.HandlerFunc(s.HandleSandboxLogHistoryHTTP)),
			http.MethodGet, "/v1/sandbox/sbx-a/logs/history", verifiedTenantCtx("tenant-a"))
	}
	deadline := time.After(time.Second)
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-deadline:
			t.Fatal("retention lookup blocked on query capacity")
		}
	}
	s.sandboxLogHistory.mu.Lock()
	inFlight := s.sandboxLogHistory.inFlight
	s.sandboxLogHistory.mu.Unlock()
	if inFlight != 0 {
		t.Fatalf("blocked retention checks occupy %d query slots", inFlight)
	}
}
