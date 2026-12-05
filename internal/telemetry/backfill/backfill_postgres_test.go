package backfill

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// A private database allows the production, schema-qualified veto query to run
// against UUID NOT NULL columns without touching existing workflow executions.
func TestBackfill_Postgres(t *testing.T) {
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := sqlx.ConnectContext(ctx, "pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := "backfill_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.ExecContext(context.Background(), "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	}()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	first, err := sqlx.ConnectContext(ctx, "pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := sqlx.ConnectContext(ctx, "pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := first.ExecContext(ctx, `CREATE SCHEMA everstack; CREATE TABLE everstack.workflow_executions (id UUID PRIMARY KEY, tenant_id UUID NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	owner, claimed := uuid.NewString(), uuid.NewString()
	if _, err := first.ExecContext(ctx, `INSERT INTO everstack.workflow_executions VALUES ($1,$2)`, executionID, owner); err != nil {
		t.Fatal(err)
	}
	a, b := New(&pendingConn{}, first), New(&pendingConn{}, second)
	c := candidate{execution: strings.ToUpper(executionID), tenant: claimed, spanReason: "eligible"}
	owners, err := a.vetoes(ctx, []candidate{c, {execution: "forged", spanReason: "eligible"}, {execution: "untrusted", spanReason: "no_run_span"}})
	if err != nil {
		t.Fatal(err)
	}
	if classify(c, owners) != "postgres_veto" || owners[executionID] != owner {
		t.Fatalf("uppercase owner bypass: %v", owners)
	}
	unlock, err := a.lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Different pools and Service objects model separate control-plane replicas.
	for _, run := range []func(context.Context, string) (*Result, error){b.Apply, b.Undo} {
		if _, err := run(ctx, NewRunID()); !errors.Is(err, ErrBusy) {
			unlock()
			t.Fatalf("cross-replica lock: %v", err)
		}
	}
	unlock()
	release, err := b.lock(ctx)
	if err != nil {
		t.Fatalf("session lock was not released: %v", err)
	}
	release()
}
