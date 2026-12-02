package trigger

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// busyPoolStore stands in for the rest of the gateway sharing the pool: while
// the tick runs it checks out the idle connection (the one the lock query just
// returned), so a pool-level unlock has to use a different connection.
type busyPoolStore struct {
	Store
	db   *sqlx.DB
	held []*sql.Conn
}

func (b *busyPoolStore) ListEnabledCronTriggers(ctx context.Context) ([]*Trigger, error) {
	conn, err := b.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	b.held = append(b.held, conn)
	return nil, nil
}

func (b *busyPoolStore) release() {
	for _, c := range b.held {
		_ = c.Close()
	}
	b.held = nil
}

// Every tick must leave the leader lock free. When the lock and unlock ran on
// different pooled connections the lock leaked, and later ticks that drew
// another connection skipped, which dropped cron fires.
func TestSchedulerTickReleasesLeaderLockOnPooledConnections(t *testing.T) {
	dsn := os.Getenv("EVS_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_PG_DSN not set")
	}
	db, err := sqlx.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	probe, err := sqlx.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	probe.SetMaxOpenConns(1)

	store := &busyPoolStore{db: db}
	s := NewScheduler(store, nil, db)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		s.tick(ctx)
		store.release()
		var free bool
		if err := probe.GetContext(ctx, &free, `SELECT pg_try_advisory_lock(hashtext('agent_trigger_scheduler'))`); err != nil {
			t.Fatal(err)
		}
		if !free {
			t.Fatalf("tick %d left the scheduler leader lock held", i)
		}
		if _, err := probe.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext('agent_trigger_scheduler'))`); err != nil {
			t.Fatal(err)
		}
	}
}
