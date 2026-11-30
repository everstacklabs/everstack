package issues

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
)

// TestTimelineReads_ClickHouse covers the reads the timeline and the stack
// trace section add: the first occurrence after resolving, the OTel
// exception event, and a multi-line stack trace in SDK metadata.
//
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test -run TimelineReads_ClickHouse ./internal/issues/
func TestTimelineReads_ClickHouse(t *testing.T) {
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
	db := "issues_tl_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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
			StatusMessage String,
			Events Nested (
				Timestamp DateTime64(9),
				Name LowCardinality(String),
				Attributes Map(LowCardinality(String), String)
			)
		) ENGINE = MergeTree PARTITION BY toDate(Timestamp) ORDER BY (ServiceName, SpanName, toUnixTimestamp(Timestamp), TraceId)`,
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

	t0 := time.Date(2026, 11, 20, 10, 0, 0, 123456789, time.UTC)
	span := func(ts time.Time, trace, id, tenant, msg string, evNames []string, evAttrs []map[string]string) {
		t.Helper()
		b, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
			(Timestamp, TraceId, SpanId, ParentSpanId, SpanName, ServiceName, ResourceAttributes, SpanAttributes, Duration, StatusCode, StatusMessage,
			 Events.Timestamp, Events.Name, Events.Attributes)`)
		if err != nil {
			t.Fatal(err)
		}
		evTimes := make([]time.Time, len(evNames))
		for i := range evTimes {
			evTimes[i] = ts
		}
		if evNames == nil {
			evNames, evAttrs = []string{}, []map[string]string{}
		}
		if err := b.Append(ts, trace, id, "", "db.query", "svc", map[string]string{}, map[string]string{"tenant.id": tenant},
			int64(1000), "STATUS_CODE_ERROR", msg, evTimes, evNames, evAttrs); err != nil {
			t.Fatal(err)
		}
		if err := b.Send(); err != nil {
			t.Fatal(err)
		}
	}
	obs := func(ts time.Time, tenant, msg string, md map[string]string) {
		t.Helper()
		raw, _ := json.Marshal(md)
		// A batch, not Exec: a bound time.Time in Exec loses its nanoseconds.
		batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_custom_observations
			(TenantId, ObservationId, TraceId, ParentObservationId, Name, StartTime, Duration, Level, StatusMessage, Model, Metadata)`)
		if err != nil {
			t.Fatal(err)
		}
		if err := batch.Append(tenant, uuid.NewString(), uuid.NewString(), "", "ValueError", ts, int64(0), "ERROR", msg, "", string(raw)); err != nil {
			t.Fatal(err)
		}
		if err := batch.Send(); err != nil {
			t.Fatal(err)
		}
	}

	// "db timeout" for t1 at +1h, +2h (exactly at resolve), +3h, +5h. t2 has
	// the same message (so the same fingerprint) at +2h30m: it must never
	// count for t1.
	const msg = "db timeout after 30s"
	for _, h := range []time.Duration{time.Hour, 2 * time.Hour, 3 * time.Hour, 5 * time.Hour} {
		span(t0.Add(h), "tr"+h.String(), "s1", "t1", msg, nil, nil)
	}
	span(t0.Add(150*time.Minute), "trx", "s1", "t2", msg, nil, nil)
	// An OTel span with an exception event carrying the stack trace.
	trace := "Traceback (most recent call last):\n  File \"/srv/app.py\", line 9, in run\nRuntimeError: boom"
	span(t0.Add(6*time.Hour), "trexc", "sexc", "t1", "boom", []string{"log", "exception"},
		[]map[string]string{{"message": "x"}, {"exception.type": "RuntimeError", "exception.stacktrace": trace}})
	// An SDK capture with a multi-line stack trace in its metadata.
	sdkTrace := "Traceback (most recent call last):\n  File \"/srv/pay.py\", line 3, in charge\nValueError: card declined"
	obs(t0.Add(4*time.Hour), "t1", "card declined", map[string]string{
		"error.type": "ValueError", "exception.type": "ValueError", AttrStacktrace: sdkTrace,
	})

	store := NewCHStore(conn)
	from, to := t0.Add(-time.Hour), t0.Add(12*time.Hour)
	aggs, err := store.ListIssues(ctx, "t1", AggQuery{From: from, To: to, RetentionStart: t0.Add(-24 * time.Hour), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	fps := map[string]IssueAgg{}
	for _, a := range aggs {
		fps[a.Title] = a
	}
	db1, ok := fps[msg]
	if !ok || db1.Count != 4 {
		t.Fatalf("groups %v", keys(fps))
	}
	retention := t0.Add(-24 * time.Hour)

	// Strictly after the resolve: +2h itself does not count, t2's +2h30m
	// never does.
	got, err := store.FirstOccurrenceAfter(ctx, "t1", db1.Fingerprint, t0.Add(2*time.Hour), retention, to)
	if err != nil || !got.Equal(t0.Add(3*time.Hour)) {
		t.Fatalf("first after resolve %v err %v", got, err)
	}
	// t2 sees only its own.
	if got, err := store.FirstOccurrenceAfter(ctx, "t2", db1.Fingerprint, t0.Add(2*time.Hour), retention, to); err != nil || !got.Equal(t0.Add(150*time.Minute)) {
		t.Fatalf("t2 first after %v err %v", got, err)
	}
	// Nothing after: zero.
	if got, err := store.FirstOccurrenceAfter(ctx, "t1", db1.Fingerprint, t0.Add(5*time.Hour), retention, to); err != nil || !got.IsZero() {
		t.Fatalf("none after %v err %v", got, err)
	}
	// A resolve before the retention start reads from the retention start.
	if got, err := store.FirstOccurrenceAfter(ctx, "t1", db1.Fingerprint, t0.Add(-48*time.Hour), t0.Add(4*time.Hour), to); err != nil || !got.Equal(t0.Add(5*time.Hour)) {
		t.Fatalf("clipped %v err %v", got, err)
	}
	// No tenant reads nothing.
	if got, err := store.FirstOccurrenceAfter(ctx, "", db1.Fingerprint, t0, retention, to); err != nil || !got.IsZero() {
		t.Fatalf("no tenant %v err %v", got, err)
	}
	// SDK-captured occurrences count too.
	card := fps["card declined"]
	if got, err := store.FirstOccurrenceAfter(ctx, "t1", card.Fingerprint, t0, retention, to); err != nil || !got.Equal(t0.Add(4*time.Hour)) {
		t.Fatalf("sdk first after %v err %v", got, err)
	}

	// The SDK stack trace keeps its real line breaks through the metadata
	// JSON, and adding exception.type did not change the error type facet.
	ev, err := store.LatestEvent(ctx, "t1", card.Fingerprint, from, to)
	if err != nil || ev == nil || ev.Attributes[AttrStacktrace] != sdkTrace {
		t.Fatalf("sdk latest event %+v err %v", ev, err)
	}
	if strings.Count(ev.Attributes[AttrStacktrace], "\n") != 2 {
		t.Fatalf("line breaks lost: %q", ev.Attributes[AttrStacktrace])
	}

	// The OTel exception event, by a point read on the latest event.
	boom := fps["boom"]
	ev, err = store.LatestEvent(ctx, "t1", boom.Fingerprint, from, to)
	if err != nil || ev == nil {
		t.Fatalf("otel latest %v", err)
	}
	if st, err := store.ExceptionEventStacktrace(ctx, "t1", ev.TraceID, ev.SpanID, ev.Timestamp); err != nil || st != trace {
		t.Fatalf("exception event %q err %v", st, err)
	}
	// Another tenant, or another instant, reads nothing.
	if st, err := store.ExceptionEventStacktrace(ctx, "t2", ev.TraceID, ev.SpanID, ev.Timestamp); err != nil || st != "" {
		t.Fatalf("cross-tenant exception event %q err %v", st, err)
	}
	if st, err := store.ExceptionEventStacktrace(ctx, "t1", ev.TraceID, ev.SpanID, ev.Timestamp.Add(time.Nanosecond)); err != nil || st != "" {
		t.Fatalf("other instant %q err %v", st, err)
	}
	// A span without an exception event reads empty, not an error.
	plain, _ := store.LatestEvent(ctx, "t1", db1.Fingerprint, from, to)
	if st, err := store.ExceptionEventStacktrace(ctx, "t1", plain.TraceID, plain.SpanID, plain.Timestamp); err != nil || st != "" {
		t.Fatalf("no event %q err %v", st, err)
	}
}
