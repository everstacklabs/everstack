package issues

import (
	"context"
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
	// Another tenant's identical error, and one at the exclusive end.
	span(t0.Add(time.Hour), "tx", "llm", "", "provider.openai", "t2", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 1s", nil)
	span(t0.Add(6*time.Hour), "tend", "llm", "", "provider.openai", "t1", "STATUS_CODE_ERROR", "rate limit exceeded, retry after 1s", nil)
	// An SDK-captured error with its user in metadata.
	if err := conn.Exec(ctx, `INSERT INTO otel_custom_observations
		(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)
		VALUES ('t1', 'o1', 'tsdk', '', 'checkout', toDateTime64('2026-11-20 13:00:00', 9, 'UTC'), 0, 'ERROR', 'card declined', '', '{"user.id":"u9"}')`); err != nil {
		t.Fatal(err)
	}

	store := NewCHStore(conn)
	from, to := t0, t0.Add(6*time.Hour)
	aggs, err := store.ListIssues(ctx, "t1", from, to, "", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]IssueAgg{}
	for _, a := range aggs {
		byTitle[a.Title] = a
	}
	if len(aggs) != 12 {
		t.Fatalf("want 12 groups, got %d: %v", len(aggs), keys(byTitle))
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

	first, err := store.FirstSeen(ctx, "t1", []string{rate.Fingerprint}, to)
	if err != nil {
		t.Fatal(err)
	}
	if !first[rate.Fingerprint].Equal(t0.Add(-48 * time.Hour)) {
		t.Fatalf("first seen %v, want two days before the window", first[rate.Fingerprint])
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
	// The other tenant cannot read t1's trace.
	if crumbs, err := store.Breadcrumbs(ctx, "t2", "ta0"); err != nil || len(crumbs) != 0 {
		t.Fatalf("cross-tenant breadcrumbs %d err %v", len(crumbs), err)
	}
	other, err := store.ListIssues(ctx, "t2", from, to, "", 100, 0)
	if err != nil || len(other) != 1 || other[0].Count != 1 {
		t.Fatalf("t2 groups %+v err %v", other, err)
	}
}

func keys(m map[string]IssueAgg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
