// Package logtest gives tests a throwaway ClickHouse database with the
// shipped sandbox_logs migration applied. Tests skip unless
// EVS_TEST_CLICKHOUSE_DSN is set.
package logtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

// ClickHouse returns a store and its connection over a fresh database that
// is dropped when the test ends.
func ClickHouse(t *testing.T) (*loghistory.ClickHouseStore, driver.Conn) {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_CLICKHOUSE_DSN not set")
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	db := fmt.Sprintf("scope_logs_test_%d", time.Now().UnixNano())
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE "+db); _ = admin.Close() })
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ddl, err := os.ReadFile(filepath.Join(root(t), "internal/database/migrations/sql/clickhouse/sandbox_logs_20261206120000/up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(ctx, string(ddl)); err != nil {
		t.Fatal(err)
	}
	return loghistory.NewClickHouseStore(conn), conn
}

// Line is one row to insert. Zero Ingested means TS; zero Expires means a
// day after TS.
type Line struct {
	Tenant, Sandbox, Block, Source, Stream, Level, Text string
	Seq                                                 uint32
	TS, Ingested, Expires                               time.Time
}

// Insert writes rows directly, bypassing the recorder.
func Insert(t *testing.T, conn driver.Conn, lines ...Line) {
	t.Helper()
	ctx := context.Background()
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO sandbox_logs (tenant_id, sandbox_id, session_id, ts, block_id, seq, stream, source, command, exit_code, level, line, ingested_at, expires_at)")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if l.Source == "" {
			l.Source = loghistory.SourceExec
		}
		if l.Stream == "" {
			l.Stream = loghistory.StreamStdout
		}
		if l.Level == "" {
			l.Level = loghistory.LevelInfo
		}
		if l.Block == "" {
			l.Block = fmt.Sprintf("%s-%d", l.Sandbox, l.TS.UnixNano())
		}
		if l.Ingested.IsZero() {
			l.Ingested = l.TS
		}
		if l.Expires.IsZero() {
			l.Expires = l.TS.Add(24 * time.Hour)
		}
		if err := batch.Append(l.Tenant, l.Sandbox, l.Sandbox, l.TS, l.Block, l.Seq, l.Stream, l.Source, "secret command",
			nil, l.Level, l.Text, l.Ingested, l.Expires); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

func root(t *testing.T) string {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if filepath.Dir(dir) == dir {
			t.Fatal("go.mod not found")
		}
	}
}
