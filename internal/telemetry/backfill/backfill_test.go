package backfill

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestRuleSQL(t *testing.T) {
	sql := mutationSQL("everstack", "everstack.evs_backfill_map_test")
	for _, predicate := range []string{
		`LogAttributes['tenant.id'] = '' AND LogAttributes['tenant_id'] = ''`,
		`LogAttributes['event'] LIKE 'workflow.node.%'`,
		tenantSQL + ` = ? AND ? != ''`, executionSQL + ` != ''`,
		`IN (SELECT execution_id FROM everstack.evs_backfill_map_test)`,
	} {
		if !strings.Contains(sql, predicate) {
			t.Errorf("missing %s", predicate)
		}
	}
	if strings.Count(sql, "?") != 5 {
		t.Fatalf("tenant and run ID must be bound: %s", sql)
	}
	candidates := candidatesSQL("everstack")
	for _, predicate := range []string{`SpanName = 'workflow.run'`, `groupUniqArray(SpanAttributes['tenant.id'])`, `arrayExists(t -> t = '' OR t != l.tenant`, `uniqExact(TraceId)`, `ifNull(r.trace_count, 0) != 1`, untaggedSQL} {
		if !strings.Contains(candidates, predicate) {
			t.Errorf("missing exclusion %s", predicate)
		}
	}
}
func TestPostgresVeto(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := &Service{pg: sqlx.NewDb(raw, "sqlmock")}
	mock.ExpectQuery(`SELECT id, COALESCE\(tenant_id, ''\) AS tenant_id FROM everstack.workflow_executions WHERE id IN \(\$1, \$2, \$3\)`).WithArgs("same", "other", "missing").WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}).AddRow("same", "t").AddRow("other", "wrong"))
	owners, err := s.vetoes(context.Background(), []candidate{{execution: "same"}, {execution: "other"}, {execution: "missing"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, want string }{{"same", "eligible"}, {"other", "postgres_veto"}, {"missing", "eligible"}} {
		if got := classify(candidate{execution: tc.id, tenant: "t", spanReason: "eligible"}, owners); got != tc.want {
			t.Errorf("%s: %s", tc.id, got)
		}
	}
	mock.ExpectQuery(`SELECT id`).WillReturnError(errors.New("offline"))
	if _, err := s.vetoes(context.Background(), []candidate{{execution: "same"}}); err == nil {
		t.Fatal("Postgres errors must abort")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type pendingConn struct {
	clickhouse.Conn
	count   uint64
	queries int
}
type scalarRow struct {
	driver.Row
	count uint64
}

func (r scalarRow) Err() error             { return nil }
func (r scalarRow) Scan(dest ...any) error { *dest[0].(*uint64) = r.count; return nil }
func (c *pendingConn) QueryRow(_ context.Context, sql string, args ...any) driver.Row {
	c.queries++
	if !strings.Contains(sql, "is_done = 0") || len(args) != 1 || args[0] != "everstack" {
		panic("unscoped pending mutation check")
	}
	return scalarRow{count: c.count}
}
func TestPendingMutationRefusesApplyAndUndo(t *testing.T) {
	raw, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ch := &pendingConn{count: 1}
	s := New(ch, sqlx.NewDb(raw, "sqlmock"))
	if _, err := s.Apply(context.Background(), NewRunID()); !errors.Is(err, ErrBusy) {
		t.Fatalf("Apply: %v", err)
	}
	if _, err := s.Undo(context.Background(), NewRunID()); !errors.Is(err, ErrBusy) {
		t.Fatalf("Undo: %v", err)
	}
	if ch.queries != 2 {
		t.Fatal(ch.queries)
	}
	// Failed acquisition released the process mutex.
	ch.count = 0
	unlock, err := s.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.lock(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent job: %v", err)
	}
	unlock()
}

type functionRow struct {
	driver.Row
	scan func(...any) error
}

func (r functionRow) Scan(dest ...any) error { return r.scan(dest...) }

type candidateRows struct {
	driver.Rows
	candidate candidate
	consumed  bool
}

func (r *candidateRows) Next() bool {
	if r.consumed {
		return false
	}
	r.consumed = true
	return true
}
func (r *candidateRows) Err() error   { return nil }
func (r *candidateRows) Close() error { return nil }
func (r *candidateRows) Scan(dest ...any) error {
	c := r.candidate
	*dest[0].(*string) = c.tenant
	*dest[1].(*string) = c.execution
	*dest[2].(*uint64) = c.logs
	*dest[3].(*string) = c.trace
	*dest[4].(*string) = c.correlation
	*dest[5].(*string) = c.spanReason
	return nil
}

type mapBatch struct {
	driver.Batch
	entry []any
}

func (b *mapBatch) Append(values ...any) error { b.entry = values; return nil }
func (b *mapBatch) Send() error                { return nil }
func (b *mapBatch) Close() error               { return nil }

type applyConn struct {
	clickhouse.Conn
	failWait, done, dropped bool
	mutationArgs            []any
	batch                   mapBatch
}

func (c *applyConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	return &candidateRows{candidate: candidate{tenant: "tenant-a", execution: "execution", trace: "trace", correlation: "corr_root", logs: 1, spanReason: "eligible"}}, nil
}
func (c *applyConn) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	return &c.batch, nil
}
func (c *applyConn) Exec(_ context.Context, sql string, args ...any) error {
	if strings.HasPrefix(sql, "ALTER TABLE") {
		c.mutationArgs = args
	}
	if strings.HasPrefix(sql, "DROP TABLE") {
		if !c.done {
			panic("map dropped before mutation finished")
		}
		c.dropped = true
	}
	return nil
}
func (c *applyConn) QueryRow(_ context.Context, sql string, args ...any) driver.Row {
	return functionRow{scan: func(dest ...any) error {
		switch {
		case strings.Contains(sql, "SELECT mutation_id"):
			*dest[0].(*string) = "mutation_1.txt"
		case strings.Contains(sql, "SELECT is_done"):
			if c.failWait {
				*dest[0].(*uint8) = 0
				*dest[1].(*string) = "mutation failed"
			} else {
				c.done = true
				*dest[0].(*uint8) = 1
				*dest[1].(*string) = ""
			}
		case strings.Contains(sql, "AND LogAttributes['tenant.id'] = ?"):
			*dest[0].(*uint64) = 1
		default:
			*dest[0].(*uint64) = 0
		}
		return nil
	}}
}
func TestApplyMapLifetimeAndBoundTenant(t *testing.T) {
	for _, failWait := range []bool{false, true} {
		raw, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		mock.ExpectQuery(`SELECT id`).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}))
		ch := &applyConn{failWait: failWait}
		service := New(ch, sqlx.NewDb(raw, "sqlmock"))
		id := NewRunID()
		result, err := service.Apply(context.Background(), id)
		raw.Close()
		if failWait && err == nil || !failWait && err != nil {
			t.Fatalf("wait failure %t: %v", failWait, err)
		}
		if ch.dropped == failWait {
			t.Fatalf("map dropped=%t, failure=%t", ch.dropped, failWait)
		}
		if !reflect.DeepEqual(ch.mutationArgs, []any{"tenant-a", "tenant-a", id, "tenant-a", "tenant-a"}) {
			t.Fatalf("unbound tenant/run: %#v", ch.mutationArgs)
		}
		if !reflect.DeepEqual(ch.batch.entry, []any{"execution", "trace", "corr_root"}) {
			t.Fatalf("map: %#v", ch.batch.entry)
		}
		if !failWait && result.Tenants[0].Changed != 1 {
			t.Fatal(result)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}
