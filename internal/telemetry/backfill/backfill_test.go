package backfill

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		`TraceId = ''`, `NOT mapContains(LogAttributes, 'correlation_id')`,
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
	for _, predicate := range []string{executionSQL, `lower(SpanAttributes['run.id'])`, `SpanName = 'workflow.run'`, `groupUniqArray(SpanAttributes['tenant.id'])`, `arrayExists(t -> t = '' OR t != l.tenant`, `uniqExact(TraceId)`, `ifNull(r.trace_count, 0) != 1`, untaggedSQL} {
		if !strings.Contains(candidates, predicate) {
			t.Errorf("missing exclusion %s", predicate)
		}
	}
}

const executionID = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
const otherID = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
const missingID = "cccccccc-cccc-4ccc-cccc-cccccccccccc"

func TestPostgresVeto(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := &Service{pg: sqlx.NewDb(raw, "sqlmock")}
	mock.ExpectQuery(`SELECT id::text, tenant_id::text FROM everstack.workflow_executions WHERE id IN \(\$1, \$2, \$3\)`).WithArgs(executionID, otherID, missingID).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}).AddRow(executionID, "t").AddRow(otherID, "wrong"))
	candidates := []candidate{
		{execution: executionID, spanReason: "eligible"},
		{execution: strings.ToUpper(otherID), spanReason: "eligible"},
		{execution: missingID, spanReason: "eligible"},
		{execution: "forged", spanReason: "eligible"},
		{execution: "forged-no-span", spanReason: "no_run_span"},
		{execution: "dddddddd-dddd-4ddd-dddd-dddddddddddd", spanReason: "collision"},
	}
	owners, err := s.vetoes(context.Background(), candidates)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, want string }{
		{executionID, "eligible"}, {strings.ToUpper(otherID), "postgres_veto"}, {missingID, "eligible"}, {"forged", "invalid_id"},
	} {
		if got := classify(candidate{execution: tc.id, tenant: "t", spanReason: "eligible"}, owners); got != tc.want {
			t.Errorf("%s: %s", tc.id, got)
		}
	}
	mock.ExpectQuery(`SELECT id::text`).WillReturnError(errors.New("offline"))
	if _, err := s.vetoes(context.Background(), candidates); err == nil {
		t.Fatal("Postgres errors must abort")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func expectLock(mock sqlmock.Sqlmock, acquired bool) {
	mock.ExpectQuery(`SELECT pg_try_advisory_lock`).WithArgs(advisoryLockKey).WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(acquired))
}
func expectUnlock(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT pg_advisory_unlock`).WithArgs(advisoryLockKey).WillReturnRows(sqlmock.NewRows([]string{"unlocked"}).AddRow(true))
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
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ch := &pendingConn{count: 1}
	s := New(ch, sqlx.NewDb(raw, "sqlmock"))
	expectLock(mock, true)
	expectUnlock(mock)
	if _, err := s.Apply(context.Background(), NewRunID()); !errors.Is(err, ErrBusy) {
		t.Fatalf("Apply: %v", err)
	}
	expectLock(mock, true)
	expectUnlock(mock)
	if _, err := s.Undo(context.Background(), NewRunID()); !errors.Is(err, ErrBusy) {
		t.Fatalf("Undo: %v", err)
	}
	if ch.queries != 2 {
		t.Fatal(ch.queries)
	}
	// A new dedicated session can acquire after the pending-mutation refusal.
	ch.count = 0
	expectLock(mock, true)
	unlock, err := s.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	expectLock(mock, false)
	expectUnlock(mock)
	if _, err := s.lock(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent job: %v", err)
	}
	unlock()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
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
	waitGate                <-chan struct{}
	waitStarted             chan struct{}
	waitContextErr          error
	batch                   mapBatch
}

func (c *applyConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	return &candidateRows{candidate: candidate{tenant: "tenant-a", execution: strings.ToUpper(executionID), trace: "trace", correlation: "corr_root", logs: 1, spanReason: "eligible"}}, nil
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
func (c *applyConn) QueryRow(ctx context.Context, sql string, args ...any) driver.Row {
	return functionRow{scan: func(dest ...any) error {
		switch {
		case strings.Contains(sql, "SELECT mutation_id"):
			*dest[0].(*string) = "mutation_1.txt"
		case strings.Contains(sql, "SELECT is_done"):
			if c.waitGate != nil {
				close(c.waitStarted)
				<-c.waitGate
				c.waitContextErr = ctx.Err()
			}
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
		expectLock(mock, true)
		mock.ExpectQuery(`SELECT id`).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}))
		expectUnlock(mock)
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
		if !reflect.DeepEqual(ch.batch.entry, []any{executionID, "trace", "corr_root"}) {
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

type undoConn struct{ *applyConn }
type undoRows struct{ candidateRows }

func (r *undoRows) Scan(dest ...any) error {
	*dest[0].(*string) = "tenant-a"
	*dest[1].(*uint64) = 1
	return nil
}
func (c *undoConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	return &undoRows{}, nil
}

func TestDetachedCompletionHoldsLock(t *testing.T) {
	for _, undo := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "undo"}[undo], func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			expectLock(mock, true)
			if !undo {
				mock.ExpectQuery(`SELECT id::text`).WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}))
			}
			gate := make(chan struct{})
			ch := &applyConn{waitGate: gate, waitStarted: make(chan struct{})}
			var conn clickhouse.Conn = ch
			if undo {
				conn = &undoConn{ch}
			}
			service := New(conn, sqlx.NewDb(raw, "sqlmock"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			returned := make(chan completion, 1)
			go func() {
				run := service.Apply
				if undo {
					run = service.Undo
				}
				r, e := run(ctx, NewRunID())
				returned <- completion{r, e}
			}()
			<-ch.waitStarted
			cancel()
			response := <-returned
			if response.err != nil || response.result.Status != "running" || !ValidRunID(response.result.RunID) {
				t.Fatalf("response: %+v %v", response.result, response.err)
			}
			if ch.dropped || raw.Stats().InUse != 1 {
				t.Fatal("map or advisory session released while mutation pending")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			expectUnlock(mock)
			close(gate)
			deadline := time.Now().Add(3 * time.Second)
			for raw.Stats().InUse != 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if raw.Stats().InUse != 0 {
				t.Fatal("lock session was not released")
			}
			if ch.dropped == undo || ch.waitContextErr != nil {
				t.Fatalf("detached cleanup: dropped=%t ctx=%v", ch.dropped, ch.waitContextErr)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type diagnosticConn struct {
	clickhouse.Conn
	queries int
}
type diagnosticRows struct {
	driver.Rows
	values []string
	used   bool
}

func (r *diagnosticRows) Next() bool {
	if r.used {
		return false
	}
	r.used = true
	return true
}
func (r *diagnosticRows) Close() error { return nil }
func (r *diagnosticRows) Err() error   { return nil }
func (r *diagnosticRows) Scan(dest ...any) error {
	for i, v := range r.values {
		*dest[i].(*string) = v
	}
	return nil
}
func (c *diagnosticConn) Query(_ context.Context, query string, args ...any) (driver.Rows, error) {
	c.queries++
	if len(args) != 1 || args[0] != "everstack" {
		panic("unscoped diagnostic")
	}
	if strings.Contains(query, "system.mutations") {
		return &diagnosticRows{values: []string{"mutation_9.txt", "bad join map"}}, nil
	}
	return &diagnosticRows{values: []string{"evs_backfill_map_orphan"}}, nil
}
func TestPreviewReportsFailedMutationAndOrphanMap(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := New(&diagnosticConn{}, sqlx.NewDb(raw, "sqlmock"))
	_, err = s.Preview(context.Background())
	if err == nil || !strings.Contains(err.Error(), "bad join map") || !strings.Contains(err.Error(), "everstack.evs_backfill_map_orphan") {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCompletionReleasesLockAfterFailure(t *testing.T) {
	ch := &applyConn{failWait: true}
	var unlocked atomic.Bool
	s := &Service{ch: ch, database: "everstack"}
	done := s.complete(context.Background(), &Result{RunID: NewRunID()}, []mutationJob{{marker: "map", table: "map"}, {marker: "blocked-map", table: "blocked-map"}}, func() { unlocked.Store(true) }, func(context.Context, *Result) error { return nil })
	c := <-done
	if c.err == nil || c.result.Status != "failed" || ch.dropped {
		t.Fatalf("failure: %+v", c)
	}
	if !unlocked.Load() {
		t.Fatal("failure retained advisory lock")
	}
}

type invalidConn struct {
	applyConn
	reason string
}

func (c *invalidConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	return &candidateRows{candidate: candidate{tenant: "tenant-a", execution: "forged", spanReason: c.reason, logs: 2}}, nil
}
func TestPlanCountsInvalidIDWithoutPostgresQuery(t *testing.T) {
	for _, reason := range []string{"eligible", "no_run_span"} {
		raw, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		service := New(&invalidConn{reason: reason}, sqlx.NewDb(raw, "sqlmock"))
		result, mapping, err := service.plan(context.Background())
		raw.Close()
		if err != nil || len(mapping) != 0 || len(result.Tenants) != 1 || result.Tenants[0].InvalidID != 2 || result.Tenants[0].Eligible != 0 {
			t.Fatalf("invalid plan: %+v %v %v", result, mapping, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

type transientConn struct {
	applyConn
	failed bool
}

func (c *transientConn) QueryRow(ctx context.Context, query string, args ...any) driver.Row {
	if strings.Contains(query, "SELECT is_done") && !c.failed {
		c.failed = true
		return functionRow{scan: func(...any) error { return errors.New("temporary read failure") }}
	}
	return c.applyConn.QueryRow(ctx, query, args...)
}
func TestCompletionRetriesTransportFailureBeforeMapDrop(t *testing.T) {
	ch := &transientConn{}
	s := &Service{ch: ch, database: "everstack"}
	var unlocked atomic.Bool
	done := s.complete(context.Background(), &Result{RunID: NewRunID()}, []mutationJob{{marker: "map", table: "map"}}, func() { unlocked.Store(true) }, func(context.Context, *Result) error { return nil })
	c := <-done
	if c.err != nil || !ch.failed || !ch.dropped || !unlocked.Load() {
		t.Fatalf("transport recovery: %+v, dropped=%t", c, ch.dropped)
	}
}
