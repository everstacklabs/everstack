package issues

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
)

// TestCHStore_ClickHouse runs the issue aggregation against ClickHouse:
//
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test -run ClickHouse ./internal/issues/
//
// It creates (and drops) its own database.
func TestCHStore_ClickHouse(t *testing.T) {
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	ctx := context.Background()
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	db := "issues_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db) })
	for _, ddl := range []string{
		`CREATE TABLE ` + db + `.otel_traces (
			Timestamp DateTime64(9),
			TraceId String,
			SpanId String,
			ParentSpanId String,
			SpanName LowCardinality(String),
			ServiceName LowCardinality(String),
			ResourceAttributes Map(LowCardinality(String), String),
			SpanAttributes Map(LowCardinality(String), String),
			Duration Int64,
			StatusCode LowCardinality(String),
			StatusMessage String
		) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`,
		`CREATE TABLE ` + db + `.otel_custom_observations (
			TenantId String,
			ObservationId String,
			TraceId String,
			ParentObservationId String,
			Name String,
			StartTime DateTime64(9),
			Duration Int64,
			Level LowCardinality(String),
			StatusMessage String,
			Model String,
			Metadata String
		) ENGINE = MergeTree ORDER BY StartTime`,
	} {
		if err := admin.Exec(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	span := func(ts time.Time, trace, id, parent, name, tenant, status, msg string, attrs map[string]string) {
		t.Helper()
		a := map[string]string{"tenant.id": tenant}
		for k, v := range attrs {
			a[k] = v
		}
		b, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
			(Timestamp, TraceId, SpanId, ParentSpanId, SpanName, ServiceName, ResourceAttributes, SpanAttributes, Duration, StatusCode, StatusMessage)`)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Append(ts, trace, id, parent, name, "gw", map[string]string{}, a, int64(1500000000), status, msg); err != nil {
			t.Fatal(err)
		}
		if err := b.Send(); err != nil {
			t.Fatal(err)
		}
	}
	// Issue A: the same rate-limit message with different numbers, 3 times,
	// in traces whose root spans carry the user and session.
	for i, u := range []string{"u1", "u2", "u1"} {
		trace := "ta" + string(rune('0'+i))
		ts := t0.Add(time.Duration(i+1) * time.Hour)
		span(ts.Add(-time.Second), trace, "root", "", "agents.run", "t1", "STATUS_CODE_OK", "",
			map[string]string{"trace.user_id": u, "session.id": "s-" + u})
		span(ts, trace, "llm", "root", "provider.openai", "t1", "STATUS_CODE_ERROR",
			"rate limit exceeded, retry after "+string(rune('1'+i))+"s", map[string]string{"llm.provider": "openai"})
	}
	// Issue A also happened two days earlier (outside the window, inside
	// retention): first seen must reach back to it.
	span(t0.Add(-48*time.Hour), "tearly", "llm", "", "provider.openai", "t1", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 9s", nil)
	// Two message-less failures of different spans must not merge.
	span(t0.Add(2*time.Hour), "tb", "tool", "", "tool.search", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"error.type": "TimeoutError"})
	span(t0.Add(2*time.Hour), "tc", "http", "", "http.fetch", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"http.status_code": "502"})
	// A failure that propagated: the wrapper span failed because its child
	// did. Only the child is an occurrence.
	span(t0.Add(4*time.Hour), "tprop", "wrap", "", "gateway.chat.completion", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"error.type": "upstream_5xx"})
	span(t0.Add(4*time.Hour), "tprop", "prov", "wrap", "provider.openai.chat", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"error.type": "upstream_5xx", "http.status_code": "503"})
	// A wrapper that repeats its child's message is the same failure; a
	// wrapper with its own message is a separate issue.
	span(t0.Add(4*time.Hour), "trep", "wrap", "", "workflow.node.agent", "t1", "STATUS_CODE_ERROR", "agent loop failed: no model", nil)
	span(t0.Add(4*time.Hour), "trep", "exec", "wrap", "studio.agent.execute", "t1", "STATUS_CODE_ERROR", "agent loop failed: no model", nil)
	span(t0.Add(4*time.Hour), "town", "wrap", "", "workflow.run", "t1", "STATUS_CODE_ERROR", "workflow aborted after retries", nil)
	span(t0.Add(4*time.Hour), "town", "step", "wrap", "workflow.node.http", "t1", "STATUS_CODE_ERROR", "GET /api: connection reset", nil)
	// The same span failing message-less with different statuses is two
	// failures: digits in the status are not normalized away.
	span(t0.Add(5*time.Hour), "t429", "p", "", "provider.groq.chat", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"error.type": "upstream_4xx", "http.status_code": "429"})
	span(t0.Add(5*time.Hour), "t503", "p", "", "provider.groq.chat", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"error.type": "upstream_5xx", "http.status_code": "503"})
	// A parent whose own message lives in exception.message is not a
	// propagation of its failed child.
	span(t0.Add(5*time.Hour), "texc", "wrap", "", "agent.run", "t1", "STATUS_CODE_ERROR", "",
		map[string]string{"exception.message": "agent gave up after 3 tool errors"})
	span(t0.Add(5*time.Hour), "texc", "tool", "wrap", "agent.tool.search", "t1", "STATUS_CODE_ERROR", "search backend down", nil)
	// Once more in the previous window [t0-6h, t0): the previous count.
	span(t0.Add(-3*time.Hour), "tprev", "llm", "", "provider.openai", "t1", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 7s", nil)
	// The other tenant had the same error earlier still: it must not move
	// t1's first seen. And it reuses one of t1's trace ids with a user of its
	// own: t1's user counts must not see it.
	span(t0.Add(-72*time.Hour), "tx-old", "llm", "", "provider.openai", "t2", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 2s", nil)
	span(t0.Add(time.Hour), "ta0", "intruder", "", "agents.run", "t2", "STATUS_CODE_OK", "",
		map[string]string{"trace.user_id": "u-other"})
	// Another tenant's identical error, and one at the exclusive end.
	span(t0.Add(time.Hour), "tx", "llm", "", "provider.openai", "t2", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 1s", nil)
	span(t0.Add(6*time.Hour), "tend", "llm", "", "provider.openai", "t1", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 1s", nil)
	// An SDK-captured error with its user in metadata.
	if err := conn.Exec(ctx, `INSERT INTO otel_custom_observations
		(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)
		VALUES ('t1', 'o1', 'tsdk', '', 'checkout', toDateTime64('2026-11-20 13:00:00', 9, 'UTC'), 0, 'ERROR', 'card declined', '', '{"user.id":"u9"}')`); err != nil {
		t.Fatal(err)
	}
	// Nested SDK spans: the error passes through three withSpan levels and
	// each records ERROR with the same message, under a parent with no
	// message of its own. It is one occurrence. A wrapper with its own
	// message is its own issue.
	if err := conn.Exec(ctx, `INSERT INTO otel_custom_observations
		(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata) VALUES
		('t1', 'n-top', 'tnest', '', 'handler', toDateTime64('2026-11-20 13:30:00', 9, 'UTC'), 0, 'ERROR', '', '', '{}'),
		('t1', 'n-mid', 'tnest', 'n-top', 'charge', toDateTime64('2026-11-20 13:30:00', 9, 'UTC'), 0, 'ERROR', 'payment failed: gateway timeout', '', '{}'),
		('t1', 'n-leaf', 'tnest', 'n-mid', 'stripe.call', toDateTime64('2026-11-20 13:30:00', 9, 'UTC'), 0, 'ERROR', 'payment failed: gateway timeout', '', '{}'),
		('t1', 'w-top', 'twrap', '', 'order.flow', toDateTime64('2026-11-20 13:40:00', 9, 'UTC'), 0, 'ERROR', 'checkout aborted', '', '{}'),
		('t1', 'w-leaf', 'twrap', 'w-top', 'stripe.call', toDateTime64('2026-11-20 13:40:00', 9, 'UTC'), 0, 'ERROR', 'card expired', '', '{}')`); err != nil {
		t.Fatal(err)
	}
	// t2 reuses the SDK trace id with a user of its own, on a non-error
	// observation: t1's user counts must not see it on the SDK side either.
	if err := conn.Exec(ctx, `INSERT INTO otel_custom_observations
		(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)
		VALUES ('t2', 'o2', 'tsdk', '', 'checkout', toDateTime64('2026-11-20 13:00:00', 9, 'UTC'), 0, 'DEFAULT', '', '', '{"user.id":"u-other-sdk"}')`); err != nil {
		t.Fatal(err)
	}

	store := NewCHStore(conn)
	from, to := t0, t0.Add(6*time.Hour)
	retention := t0.Add(-20 * 24 * time.Hour)
	q := AggQuery{From: from, To: to, RetentionStart: retention, Limit: 100}
	aggs, err := store.ListIssues(ctx, "t1", q)
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]IssueAgg{}
	for _, a := range aggs {
		byTitle[a.Title] = a
	}
	if len(aggs) != 15 {
		t.Fatalf("want 15 groups, got %d: %v", len(aggs), keys(byTitle))
	}
	for _, title := range []string{"payment failed: gateway timeout", "checkout aborted", "card expired"} {
		if a := byTitle[title]; a.Count != 1 {
			t.Errorf("nested SDK %q counted %d times, want once", title, a.Count)
		}
	}
	// Where it happens: the span where the failure occurred.
	if w := byTitle["payment failed: gateway timeout"].Where; w != "stripe.call" {
		t.Errorf("nested SDK where %q, want the leaf span", w)
	}
	if w := byTitle["card declined"].Where; w != "checkout" {
		t.Errorf("SDK where %q, want the observation name", w)
	}
	for _, title := range []string{
		"provider.groq.chat: upstream_4xx (HTTP 429)", "provider.groq.chat: upstream_5xx (HTTP 503)",
		"agent gave up after 3 tool errors", "search backend down",
	} {
		if a := byTitle[title]; a.Count != 1 {
			t.Errorf("%q counted %d times, want once (%v)", title, a.Count, keys(byTitle))
		}
	}
	if a, b := byTitle["provider.groq.chat: upstream_4xx (HTTP 429)"], byTitle["provider.groq.chat: upstream_5xx (HTTP 503)"]; a.Fingerprint == b.Fingerprint {
		t.Errorf("429 and 503 share a fingerprint")
	}
	if a := byTitle["provider.groq.chat: upstream_4xx (HTTP 429)"]; a.Category != "rate_limit" {
		t.Errorf("429 category %q", a.Category)
	}
	if a := byTitle["agent loop failed: no model"]; a.Count != 1 {
		t.Errorf("repeated message counted %d times, want once", a.Count)
	}
	for _, title := range []string{"workflow aborted after retries", "GET /api: connection reset"} {
		if a := byTitle[title]; a.Count != 1 {
			t.Errorf("%q counted %d times, want once", title, a.Count)
		}
	}
	if a, ok := byTitle["provider.openai.chat: upstream_5xx (HTTP 503)"]; !ok || a.Count != 1 || a.Category != "provider_5xx" {
		t.Errorf("propagated failure: want the provider span once as provider_5xx, got %+v (%v)", a, keys(byTitle))
	}
	var rate IssueAgg
	for title, a := range byTitle {
		if strings.HasPrefix(title, "rate limit exceeded") {
			rate = a
		}
	}
	// Three in the window: not the other tenant's, not the one at the end,
	// not the early one.
	if rate.Count != 3 || rate.Category != "rate_limit" {
		t.Fatalf("rate-limit group %+v", rate)
	}
	// The previous window holds one; first seen reaches back two days (to
	// t1's own early occurrence, not t2's older one); the sparkline covers
	// the current window only.
	if rate.PreviousCount != 1 {
		t.Errorf("previous count %d, want 1", rate.PreviousCount)
	}
	if !rate.FirstSeen.Equal(t0.Add(-48 * time.Hour)) {
		t.Errorf("first seen %v, want two days before the window", rate.FirstSeen)
	}
	var sparkSum int64
	for _, v := range rate.Spark {
		sparkSum += int64(v)
	}
	if sparkSum != rate.Count || len(rate.Spark) != sparkBuckets {
		t.Errorf("spark %v sums to %d, want %d", rate.Spark, sparkSum, rate.Count)
	}
	if fmt.Sprint(rate.Providers) != "[openai]" {
		t.Errorf("providers %v", rate.Providers)
	}
	if !rate.LastSeen.Equal(t0.Add(3 * time.Hour)) {
		t.Errorf("last seen %v", rate.LastSeen)
	}
	if _, ok := byTitle["tool.search: TimeoutError"]; !ok {
		t.Errorf("missing fallback title for tool.search: %v", keys(byTitle))
	}
	if _, ok := byTitle["http.fetch failed (HTTP 502)"]; !ok {
		t.Errorf("missing fallback title for http.fetch: %v", keys(byTitle))
	}
	if _, ok := byTitle["card declined"]; !ok {
		t.Errorf("missing SDK-captured issue: %v", keys(byTitle))
	}

	tags, err := store.TagDistributions(ctx, "t1", rate.Fingerprint, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0].Key != "llm.provider" || tags[0].Values[0].Value != "openai" || tags[0].Total != 3 {
		t.Fatalf("tags %+v", tags)
	}

	// GetIssue reads the same first seen and previous count.
	one, err := store.GetIssue(ctx, "t1", rate.Fingerprint, from, to, retention)
	if err != nil || one == nil || one.Count != 3 || one.PreviousCount != 1 || !one.FirstSeen.Equal(rate.FirstSeen) {
		t.Fatalf("get issue %+v err %v", one, err)
	}
	// Without retention before the window there is no lookback and no
	// previous window: first seen is the window's own.
	edge, err := store.ListIssues(ctx, "t1", AggQuery{From: from, To: to, RetentionStart: from, Fingerprint: rate.Fingerprint, Limit: 1})
	if err != nil || len(edge) != 1 || edge[0].PreviousCount != 0 || !edge[0].FirstSeen.Equal(t0.Add(time.Hour)) {
		t.Fatalf("at the retention edge %+v err %v", edge, err)
	}

	// The cap keeps the requested order: newest first seen, or most recent.
	newest, err := store.ListIssues(ctx, "t1", AggQuery{From: from, To: to, RetentionStart: retention, Sort: SortNewest, Limit: 1})
	if err != nil || len(newest) != 1 || !newest[0].FirstSeen.Equal(t0.Add(5*time.Hour)) {
		t.Fatalf("newest %+v err %v", newest, err)
	}
	recent, err := store.ListIssues(ctx, "t1", AggQuery{From: from, To: to, RetentionStart: retention, Sort: SortRecent, Limit: 1})
	if err != nil || len(recent) != 1 || !recent[0].LastSeen.Equal(t0.Add(5*time.Hour)) {
		t.Fatalf("recent %+v err %v", recent, err)
	}

	// SDK only: just the captured error.
	sdkOnly, err := store.ListIssues(ctx, "t1", AggQuery{From: from, To: to, RetentionStart: retention, SDKOnly: true, Limit: 100})
	sdkTitles := map[string]bool{}
	for _, a := range sdkOnly {
		sdkTitles[a.Title] = true
	}
	if err != nil || len(sdkOnly) != 4 || !sdkTitles["card declined"] || !sdkTitles["payment failed: gateway timeout"] {
		t.Fatalf("sdk only %+v err %v", sdkOnly, err)
	}

	// Users per group and overall: u1 and u2 on the rate limit, u9 on the
	// SDK error, never t2's user on the shared trace id.
	fpsAll := make([]string, 0, len(aggs))
	for _, a := range aggs {
		fpsAll = append(fpsAll, a.Fingerprint)
	}
	perGroup, total, err := store.GroupUsers(ctx, "t1", UsersQuery{From: from, To: to}, fpsAll)
	if err != nil {
		t.Fatal(err)
	}
	if perGroup[rate.Fingerprint] != 2 || perGroup[byTitle["card declined"].Fingerprint] != 1 || total != 3 {
		t.Fatalf("group users %v total %d, want rate 2, sdk 1, total 3", perGroup, total)
	}
	// The users read follows the list's search and SDK-only source.
	if per, total, err := store.GroupUsers(ctx, "t1", UsersQuery{From: from, To: to, Query: "card"}, fpsAll); err != nil || total != 1 || per[rate.Fingerprint] != 0 {
		t.Fatalf("users with a search: %v total %d err %v", per, total, err)
	}
	if per, total, err := store.GroupUsers(ctx, "t1", UsersQuery{From: from, To: to, SDKOnly: true}, fpsAll); err != nil || total != 1 || per[rate.Fingerprint] != 0 {
		t.Fatalf("users SDK only: %v total %d err %v", per, total, err)
	}

	// t2's failing trace (tx) carries no user, and the shared ta0 is not
	// one of its failing traces: nothing.
	if per, total, err := store.GroupUsers(ctx, "t2", UsersQuery{From: from, To: to}, fpsAll); err != nil || total != 0 || per[rate.Fingerprint] != 0 {
		t.Fatalf("t2 group users %v total %d err %v", per, total, err)
	}

	// No tenant: an error, not every tenant's rows.
	if _, err := store.ListIssues(ctx, "", q); err == nil {
		t.Fatal("list without a tenant must fail")
	}
	if _, _, err := store.GroupUsers(ctx, "", UsersQuery{From: from, To: to}, fpsAll); err == nil {
		t.Fatal("group users without a tenant must fail")
	}

	users, sessions, err := store.AffectedUsers(ctx, "t1", rate.Fingerprint, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if users != 2 || sessions != 2 {
		t.Fatalf("affected users %d sessions %d, want 2 and 2", users, sessions)
	}
	sdk := byTitle["card declined"]
	if users, _, err := store.AffectedUsers(ctx, "t1", sdk.Fingerprint, from, to); err != nil || users != 1 {
		t.Fatalf("SDK issue users %d err %v, want 1", users, err)
	}

	crumbs, err := store.Breadcrumbs(ctx, "t1", "ta0")
	if err != nil {
		t.Fatal(err)
	}
	if len(crumbs) != 2 || crumbs[1].DurationMs != 1500 {
		t.Fatalf("breadcrumbs %+v", crumbs)
	}
	// The other tenant cannot read t1's spans of the shared trace id, only
	// its own one.
	if crumbs, err := store.Breadcrumbs(ctx, "t2", "ta0"); err != nil || len(crumbs) != 1 {
		t.Fatalf("cross-tenant breadcrumbs %d err %v", len(crumbs), err)
	}
	other, err := store.ListIssues(ctx, "t2", q)
	if err != nil || len(other) != 1 || other[0].Count != 1 || other[0].PreviousCount != 0 ||
		!other[0].FirstSeen.Equal(t0.Add(-72*time.Hour)) {
		t.Fatalf("t2 groups %+v err %v", other, err)
	}
	// Exercise diagnosis facts against both sides of the UNION, with an older
	// previous-window row that must not affect the homogeneity guard.
	for _, sdk := range []bool{false, true} {
		branch := "native"
		if sdk {
			branch = "sdk"
		}
		t.Run("diagnosis facts "+branch, func(t *testing.T) {
			tenant := "diagnosis-" + branch
			write := func(ts time.Time, id, msg, model string, attrs map[string]string) {
				t.Helper()
				if !sdk {
					attrs["llm.model"] = model
					span(ts, "facts-"+branch, id, "agent", "provider.openai.chat", tenant, "STATUS_CODE_ERROR", msg, attrs)
					return
				}
				metadata, e := json.Marshal(attrs)
				if e != nil {
					t.Fatal(e)
				}
				b, e := conn.PrepareBatch(ctx, `INSERT INTO otel_custom_observations
      (TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)`)
				if e != nil {
					t.Fatal(e)
				}
				if e = b.Append(tenant, id, "facts-"+branch, "", "provider.openai.chat", ts, uint64(0), "ERROR", msg, model, string(metadata)); e != nil {
					t.Fatal(e)
				}
				if e = b.Send(); e != nil {
					t.Fatal(e)
				}
			}
			oldMsg := "openai returned 429: diagnosis fact failure 1 (code=rate_limit_exceeded)"
			latestMsg := "openai returned 500: diagnosis fact failure 2 (code=rate_limit_exceeded)"
			old := map[string]string{"llm.provider": "older-provider", "http.status_code": "403", "error.type": "older-type", "error.retryable": "false"}
			write(t0.Add(-time.Hour), "prev", "openai returned 400: diagnosis fact failure 0 (code=rate_limit_exceeded)", "prev-model", old)
			write(t0.Add(time.Minute), "old", oldMsg, "old-model", old)
			write(t0.Add(2*time.Minute), "latest", latestMsg, "latest-model", map[string]string{"llm.provider": "openai", "http.response.status_code": "503", "error.type": "latest-type", "error.retryable": "true", "provider.api_key_name": "key-latest"})
			overloaded := `anthropic chat error: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
			auth := `anthropic chat error: {"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`
			write(t0.Add(3*time.Minute), "json-old", overloaded, "claude", map[string]string{"http.status_code": "529"})
			write(t0.Add(4*time.Minute), "json-new", auth, "claude", map[string]string{"http.status_code": "401"})
			// Identical body type/status and normalized signature, but different
			// messages: text-keyed rules must not describe the entire group.
			contextMsg := `LLM call failed: anthropic chat error: {"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`
			parameterMsg := `LLM call failed: anthropic chat error: {"type":"error","error":{"type":"invalid_request_error","message":"unsupported parameter temperature"}}`
			write(t0.Add(5*time.Minute), "text-old", parameterMsg, "claude", map[string]string{})
			write(t0.Add(6*time.Minute), "text-new", contextMsg, "claude", map[string]string{})
			googleAuth := `google error: {"error":{"code":401,"status":"UNAUTHENTICATED","message":"invalid key"}}`
			googleQuota := `google error: {"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"quota exhausted, retry in 30 seconds"}}`
			write(t0.Add(7*time.Minute), "google-old", googleAuth, "gemini", map[string]string{})
			write(t0.Add(8*time.Minute), "google-new", googleQuota, "gemini", map[string]string{})

			got, e := store.ListIssues(ctx, tenant, q)
			if e != nil {
				t.Fatal(e)
			}
			if len(got) != 4 {
				t.Fatalf("want 4 groups, got %+v", got)
			}
			for _, a := range got {
				if a.Title == latestMsg {
					if a.Provider != "openai" || a.Model != "latest-model" || a.Where != "provider.openai.chat" || a.HTTPStatus != "503" || a.ErrorType != "latest-type" || a.Retryable != "true" || a.UniqueStatuses != 2 || a.UniqueErrorTypes != 1 || a.Count != 2 {
						t.Fatalf("latest facts: %+v", a)
					}
				} else if a.Title == auth {
					if a.UniqueStatuses != 2 || a.UniqueErrorTypes != 2 {
						t.Fatalf("mixed JSON facts: %+v", a)
					}
				} else if a.Title == contextMsg {
					if a.UniqueStatuses != 1 || a.UniqueErrorTypes != 1 || a.UniqueMessages != 2 {
						t.Fatalf("mixed Anthropic messages: %+v", a)
					}
				} else if a.Title == googleQuota {
					if a.UniqueStatuses != 2 || a.UniqueErrorTypes != 2 || a.UniqueMessages != 2 {
						t.Fatalf("mixed Google facts: %+v", a)
					}

				} else {
					t.Fatalf("wrong latest title: %+v", a)
				}
				if d := Diagnose(issueDiagnosisInput(mergeIssue(a, nil)), nil); d != nil {
					t.Fatalf("mixed group diagnosed: %+v", d)
				}
			}
			if !sdk {
				span(t0, "facts-"+branch, "agent", "", "agent.session", tenant, "STATUS_CODE_OK", "", map[string]string{"agent.id": "agent-id", "agent.name": "Agent Name"})
				crumbs, e := store.Breadcrumbs(ctx, tenant, "facts-"+branch)
				if e != nil {
					t.Fatal(e)
				}
				seenAgent, seenKey := false, false
				for _, c := range crumbs {
					if c.SpanID == "agent" {
						seenAgent = c.AgentID == "agent-id" && c.AgentName == "Agent Name"
					}
					if c.SpanID == "latest" {
						seenKey = c.KeyName == "key-latest"
					}
				}
				if !seenAgent || !seenKey {
					t.Fatalf("missing breadcrumb facts %+v", crumbs)
				}
			}
		})
	}

}

func keys(m map[string]IssueAgg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
