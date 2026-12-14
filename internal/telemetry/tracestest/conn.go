// Package tracestest creates an isolated ClickHouse schema for integration tests.
package tracestest

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
)

// Open creates a minimal otel_traces table and drops the test database on cleanup.
func Open(t *testing.T) driver.Conn {
	t.Helper()
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	db := "traceusage_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(context.Background(), "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db) })
	if err := admin.Exec(context.Background(), `CREATE TABLE `+db+`.otel_traces (
		Timestamp DateTime64(9), TraceId String, SpanId String, ParentSpanId String,
		SpanName LowCardinality(String), ServiceName LowCardinality(String),
		ResourceAttributes Map(LowCardinality(String), String),
		SpanAttributes Map(LowCardinality(String), String),
		Duration Int64, StatusCode LowCardinality(String)
	) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`); err != nil {
		t.Fatal(err)
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}
