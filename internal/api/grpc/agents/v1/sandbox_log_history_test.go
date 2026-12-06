package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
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
