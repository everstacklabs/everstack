package scores

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	pkgdb "github.com/everstacklabs/everstack/pkg/database"
	"github.com/google/uuid"
)

// TestScoreTenancy_ClickHouse checks who can see and delete which scores:
//
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test -run ClickHouse ./internal/telemetry/scores/
func TestScoreTenancy_ClickHouse(t *testing.T) {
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
	db := "scores_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db) })
	for _, ddl := range []string{
		`CREATE TABLE ` + db + `.otel_traces (
			Timestamp DateTime64(9),
			TraceId String,
			ResourceAttributes Map(LowCardinality(String), String),
			SpanAttributes Map(LowCardinality(String), String)
		) ENGINE = MergeTree ORDER BY Timestamp`,
		`CREATE TABLE ` + db + `.otel_trace_scores (
			ScoreId String, TraceId String, ObservationId String,
			Timestamp DateTime64(9), CreatedAt DateTime64(9), UpdatedAt DateTime64(9),
			Name LowCardinality(String), Source LowCardinality(String), DataType LowCardinality(String),
			NumericValue Nullable(Float64), StringValue Nullable(String), BooleanValue Nullable(UInt8),
			Comment String, AuthorUserId String, ConfigId String, QueueId String, Metadata String,
			Environment LowCardinality(String), TenantId LowCardinality(String) DEFAULT ''
		) ENGINE = MergeTree ORDER BY (TraceId, Timestamp)`,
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
	sqlDB := clickhouse.OpenDB(opts)
	defer sqlDB.Close()

	now := time.Now().UTC()
	// tr1 belongs to t1 by span attribute, tr2 to t2 by resource attribute.
	b, err := conn.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp, TraceId, ResourceAttributes, SpanAttributes)")
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Append(now, "tr1", map[string]string{}, map[string]string{"tenant.id": "t1"})
	_ = b.Append(now, "tr2", map[string]string{"tenant.id": "t2"}, map[string]string{})
	// tr3 is t1's trace, but t2 posted a span claiming the same trace id.
	_ = b.Append(now, "tr3", map[string]string{}, map[string]string{"tenant.id": "t1"})
	_ = b.Append(now, "tr3", map[string]string{}, map[string]string{"tenant.id": "t2"})
	if err := b.Send(); err != nil {
		t.Fatal(err)
	}
	// Legacy rows written before TenantId existed.
	legacy := func(id, trace, env, config string) {
		t.Helper()
		if err := conn.Exec(ctx, `INSERT INTO otel_trace_scores
			(ScoreId, TraceId, ObservationId, Timestamp, CreatedAt, UpdatedAt, Name, Source, DataType,
			 NumericValue, Comment, AuthorUserId, ConfigId, QueueId, Metadata, Environment)
			VALUES ('`+id+`', '`+trace+`', '', now64(9), now64(9), now64(9), 'task_completion', 'EVAL', 'NUMERIC',
			 1, '', '', '`+config+`', '', '', '`+env+`')`); err != nil {
			t.Fatal(err)
		}
	}
	legacy("legacy-own", "tr1", "", "")        // t1's trace, no owner recorded
	legacy("legacy-other", "tr2", "", "")      // t2's trace, no owner recorded
	legacy("legacy-contested", "tr3", "", "")  // t1's trace that t2 also claims
	legacy("legacy-auto", "tr9", "t1", "")     // autoscorer row: tenant in Environment
	legacy("legacy-sampled", "tr9", "t1", "c") // sampling-runner row: customer environment

	rec := NewRecorder(sqlDB)
	t1 := pkgdb.WithTenantSchema(ctx, "t1")
	t2 := pkgdb.WithTenantSchema(ctx, "t2")
	val := 0.5
	own := &Score{TraceID: "tr1", Name: "helpfulness", Source: "API", DataType: "NUMERIC", NumericValue: &val}
	if err := rec.Record(t1, own); err != nil {
		t.Fatal(err)
	}
	if own.TenantID != "t1" {
		t.Fatalf("recorded tenant %q, want t1", own.TenantID)
	}
	// t2 scores t1's trace: the score is t2's, and t1 must not see it.
	foreign := &Score{TraceID: "tr1", Name: "spam", Source: "API", DataType: "NUMERIC", NumericValue: &val}
	if err := rec.Record(t2, foreign); err != nil {
		t.Fatal(err)
	}

	ids := func(ctx context.Context, traces ...string) []string {
		t.Helper()
		got, err := rec.GetScoresByTraces(ctx, traces)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, list := range got {
			for _, s := range list {
				name := s.ID
				if strings.HasPrefix(name, "legacy") {
					out = append(out, name)
				} else {
					out = append(out, s.Name)
				}
			}
		}
		sort.Strings(out)
		return out
	}
	if got := strings.Join(ids(t1, "tr1", "tr2", "tr9"), ","); got != "helpfulness,legacy-auto,legacy-own" {
		t.Errorf("t1 sees %s", got)
	}
	if got := strings.Join(ids(t2, "tr1", "tr2", "tr9"), ","); got != "legacy-other,spam" {
		t.Errorf("t2 sees %s", got)
	}
	// A trace id claimed by two tenants exposes its legacy rows to neither.
	if got := ids(t2, "tr3"); len(got) != 0 {
		t.Errorf("t2 claiming tr3 sees %v", got)
	}
	if got := ids(t1, "tr3"); len(got) != 0 {
		t.Errorf("t1 sees contested legacy rows %v", got)
	}
	if err := rec.Delete(t2, "legacy-contested", "tr3"); !errors.Is(err, ErrScoreNotFound) {
		t.Errorf("t2 deleting a contested legacy row: %v", err)
	}
	// A score without an owner is refused.
	if err := rec.Record(ctx, &Score{TraceID: "tr1", Name: "x", Source: "API", DataType: "NUMERIC", NumericValue: &val}); !errors.Is(err, ErrNoTenant) {
		t.Errorf("ownerless record: %v", err)
	}
	if got := ids(context.Background(), "tr1", "tr2"); len(got) != 0 {
		t.Errorf("no tenant sees %v", got)
	}

	// Aggregate reads use TenantFilter: owned rows, plus legacy rows whose
	// Environment is the tenant and that carry no score config.
	where, args := TenantFilter("", "t1")
	rows, err := conn.Query(ctx, "SELECT ScoreId, Name FROM otel_trace_scores WHERE "+where+" ORDER BY ScoreId", args...)
	if err != nil {
		t.Fatal(err)
	}
	var agg []string
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(id, "legacy") {
			agg = append(agg, id)
		} else {
			agg = append(agg, name)
		}
	}
	rows.Close()
	sort.Strings(agg)
	if got := strings.Join(agg, ","); got != "helpfulness,legacy-auto" {
		t.Errorf("t1 aggregates %s", got)
	}

	// t2 cannot delete t1's score; t1 can.
	if err := rec.Delete(t2, own.ID, "tr1"); !errors.Is(err, ErrScoreNotFound) {
		t.Fatalf("cross-tenant delete returned %v", err)
	}
	if err := rec.Delete(t1, own.ID, "tr1"); err != nil {
		t.Fatalf("own delete: %v", err)
	}
}
