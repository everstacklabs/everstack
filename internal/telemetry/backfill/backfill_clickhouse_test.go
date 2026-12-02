package backfill

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Uses an isolated database, following internal/query/handlers/traces. Never
// points a fixture or a mutation at the DSN's existing telemetry tables.
func TestBackfill_ClickHouse(t *testing.T) {
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	db := "backfill_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := ch.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ch.Exec(context.Background(), "DROP DATABASE "+db); err != nil {
			t.Error(err)
		}
	}()
	for _, sql := range []string{
		`CREATE TABLE ` + db + `.otel_traces (SpanName String, TraceId String, SpanAttributes Map(LowCardinality(String), String)) ENGINE=MergeTree ORDER BY SpanName`,
		`CREATE TABLE ` + db + `.otel_logs (ServiceName String, TimestampTime DateTime, Timestamp DateTime64(9), Body String, TraceId String, LogAttributes Map(LowCardinality(String), String)) ENGINE=MergeTree ORDER BY (ServiceName, TimestampTime, Timestamp)`,
	} {
		if err := ch.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, span := range []struct{ execution, tenant, trace string }{
		{"GOOD", "tenant-a", "trace-good"},
		{"collision", "tenant-a", "trace-c1"}, {"COLLISION", "tenant-b", "trace-c2"},
		{"mismatch", "tenant-b", "trace-mismatch"},
		{"multi", "tenant-a", "trace-m1"}, {"multi", "tenant-a", "trace-m2"},
		{"veto", "tenant-a", "trace-veto"},
		{"empty-owner", "tenant-a", "trace-e1"}, {"empty-owner", "", "trace-e2"},
	} {
		if err := ch.Exec(ctx, `INSERT INTO `+db+`.otel_traces VALUES (?, ?, ?)`, "workflow.run", span.trace, map[string]string{"run.id": fixtureExecutionID(span.execution), "tenant.id": span.tenant, "correlation_id": "corr_" + span.trace}); err != nil {
			t.Fatal(err)
		}
	}
	type logRow struct {
		trace string
		attrs map[string]string
	}
	original := map[string]logRow{}
	for _, log := range []struct{ name, execution, tenant, canonical, legacy, event string }{
		{"eligible", "good", "tenant-a", "", "", "workflow.node.complete"},
		{"collision", "collision", "tenant-a", "", "", "workflow.node.complete"},
		{"tagged", "good", "tenant-a", "tenant-a", "", "workflow.node.complete"},
		{"legacy-tagged", "good", "tenant-a", "", "tenant-b", "workflow.node.complete"},
		{"mismatch", "mismatch", "tenant-a", "", "", "workflow.node.complete"},
		{"multi", "multi", "tenant-a", "", "", "workflow.node.complete"},
		{"veto", "VETO", "tenant-a", "", "", "workflow.node.complete"},
		{"no-run", "missing", "tenant-a", "", "", "workflow.node.complete"},
		{"empty-owner", "empty-owner", "tenant-a", "", "", "workflow.node.complete"},
		{"invalid-id", "forged", "tenant-a", "", "", "workflow.node.complete"},
		{"existing-trace", "good", "tenant-a", "", "", "workflow.node.complete"},
		{"existing-correlation", "good", "tenant-a", "", "", "workflow.node.complete"},
		{"empty-correlation", "good", "tenant-a", "", "", "workflow.node.complete"},
		{"empty-execution", "", "tenant-a", "", "", "workflow.node.complete"},
		{"empty-tenant", "good", "", "", "", "workflow.node.complete"},
		{"other-event", "good", "tenant-a", "", "", "other.event"},
	} {
		payload, _ := json.Marshal(map[string]any{"workflow": map[string]string{"workflow.execution_id": fixtureExecutionID(log.execution), "workflow.tenant_id": log.tenant, "workflow.correlation": "wfx_wrong"}})
		attrs := map[string]string{"event": log.event, "log_payload": string(payload), "keep": "yes"}
		if log.canonical != "" {
			attrs["tenant.id"] = log.canonical
		}
		if log.legacy != "" {
			attrs["tenant_id"] = log.legacy
		}
		trace := ""
		if log.name == "existing-trace" {
			trace = "original-trace"
		}
		if log.name == "existing-correlation" {
			attrs["correlation_id"] = "original-correlation"
		}
		if log.name == "empty-correlation" {
			attrs["correlation_id"] = ""
		}
		original[log.name] = logRow{trace: trace, attrs: attrs}
		if err := ch.Exec(ctx, `INSERT INTO `+db+`.otel_logs VALUES (?, now(), now64(), ?, ?, ?)`, "gateway", log.name, trace, attrs); err != nil {
			t.Fatal(err)
		}
	}
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	// Preview, Apply and rerun independently recompute eligible owners.
	mock.ExpectQuery(`SELECT id::text`).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}).AddRow(fixtureExecutionID("veto"), "tenant-b"))
	for i := 0; i < 2; i++ {
		expectLock(mock, true)
		mock.ExpectQuery(`SELECT id::text`).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}).AddRow(fixtureExecutionID("veto"), "tenant-b"))
		expectUnlock(mock)
	}
	expectLock(mock, true)
	expectUnlock(mock)
	service := New(ch, sqlx.NewDb(raw, "sqlmock"))
	service.database = db
	preview, err := service.Preview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Tenants) != 1 {
		t.Fatalf("preview: %+v", preview)
	}
	counts := preview.Tenants[0]
	if counts.Eligible != 1 || counts.Collision != 3 || counts.MultiTrace != 1 || counts.PostgresVeto != 1 || counts.NoRunSpan != 1 || counts.InvalidID != 2 {
		t.Fatalf("preview counts: %+v", counts)
	}
	runID := NewRunID()
	applied, err := service.Apply(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Tenants[0].Changed != 1 {
		t.Fatalf("apply counts: %+v", applied)
	}
	rows, err := ch.Query(ctx, `SELECT Body, TraceId, LogAttributes FROM `+db+`.otel_logs`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, trace string
		var attrs map[string]string
		if err := rows.Scan(&name, &trace, &attrs); err != nil {
			t.Fatal(err)
		}
		if name == "eligible" {
			if trace != "trace-good" || attrs["tenant.id"] != "tenant-a" || attrs["tenant_id"] != "tenant-a" || attrs["correlation_id"] != "corr_trace-good" || attrs["evs.backfill_run"] != runID || attrs["keep"] != "yes" {
				t.Fatalf("wrong attribution: %s %#v", trace, attrs)
			}
		} else if trace != original[name].trace || !reflect.DeepEqual(attrs, original[name].attrs) {
			t.Fatalf("changed ineligible %s: %#v", name, attrs)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	rerun, err := service.Apply(ctx, NewRunID())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rerun.Tenants {
		if c.Eligible != 0 || c.Changed != 0 {
			t.Fatalf("rerun: %+v", c)
		}
	}
	undone, err := service.Undo(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(undone.Tenants) != 1 || undone.Tenants[0].Changed != 1 {
		t.Fatalf("undo counts: %+v", undone)
	}
	var trace string
	var attrs map[string]string
	if err := ch.QueryRow(ctx, `SELECT TraceId, LogAttributes FROM `+db+`.otel_logs WHERE Body = 'eligible'`).Scan(&trace, &attrs); err != nil {
		t.Fatal(err)
	}
	if trace != "" || !reflect.DeepEqual(attrs, original["eligible"].attrs) {
		t.Fatalf("undo: %s %#v", trace, attrs)
	}
	var maps uint64
	if err := ch.QueryRow(ctx, `SELECT count() FROM system.tables WHERE database = ? AND name LIKE 'evs_backfill_map_%'`, db).Scan(&maps); err != nil {
		t.Fatal(err)
	}
	if maps != 0 {
		t.Fatalf("maps not dropped: %d", maps)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// Standard UUID spellings exercise real case normalization in ClickHouse.
func fixtureExecutionID(label string) string {
	if label == "" || label == "forged" {
		return label
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(strings.ToLower(label))).String()
	if label == strings.ToUpper(label) {
		return strings.ToUpper(id)
	}
	return id
}
