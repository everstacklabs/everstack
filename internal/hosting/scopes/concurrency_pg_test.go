package scopes

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

// Test 8: a marker inserted concurrently with an open still restricts the
// interval, in both orders, on two connections.
func TestConcurrentMarkerAndOpen(t *testing.T) {
	f := newFixture(t, "marker_race")
	f.stack(tenantA, "a")
	f.component(tenantA, "ap", "c2", "sandbox", "c2")
	f.component(tenantA, "ap", "c3", "sandbox", "c3")
	ctx := t.Context()

	for _, markerFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("marker_first=", markerFirst), func(t *testing.T) {
			f.t = t
			m := fmt.Sprintf("race-%v", markerFirst)
			f.machine(m, tenantA)
			comp := "c3"
			if markerFirst {
				comp = "c2"
			}
			open := func(tx *sqlx.Tx) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placement_id)
 VALUES($1,'ap','aprod',$2,'sandbox',$3,'inc-1',$4)`, tenantA, comp, m, uuid.NewString())
				return err
			}
			mark := func(tx *sqlx.Tx) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id)
 VALUES($1,'inc-1',$2) ON CONFLICT DO NOTHING`, m, tenantA)
				return err
			}
			first, second := open, mark
			if markerFirst {
				first, second = mark, open
			}
			tx1, err := f.db.BeginTxx(ctx, nil)
			require.NoError(t, err)
			require.NoError(t, first(tx1))
			tx2, err := f.db.BeginTxx(ctx, nil)
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() {
				if err := second(tx2); err != nil {
					done <- err
					return
				}
				done <- tx2.Commit()
			}()
			// The second writer must wait on the machine lock, not finish.
			select {
			case err := <-done:
				t.Fatalf("second writer did not wait for the machine lock: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
			require.NoError(t, tx1.Commit())
			require.NoError(t, <-done)
			var restricted []bool
			require.NoError(t, f.db.Select(&restricted, `SELECT restricted FROM hosting_placement_intervals WHERE sandbox_id=$1`, m))
			require.Equal(t, []bool{true}, restricted)
		})
	}
}

// Test 11: the reconciler, a deploy with variables (markers inserted in
// position order, then the new pool) and a promotion run together. There
// is no deadlock and no failed deploy, and the reconciler skips a machine
// it finds busy instead of waiting for it.
func TestReconcilerDeployPromotionTogether(t *testing.T) {
	f := newFixture(t, "together")
	f.stack(tenantA, "a")
	f.component(tenantA, "ap", "bweb", "app", "bweb")
	for _, m := range []string{"a0", "a1", "a2", "b0", "b1", "b2"} {
		f.machine(m, tenantA)
	}
	f.place(tenantA, "ap", "aprod", "aweb", "app", "a0")
	f.place(tenantA, "ap", "aprod", "bweb", "app", "b0")
	f.app("a0", tenantA, "app-a")
	f.app("b0", tenantA, "app-b")
	svc := f.service(tenantA)
	f.db.SetMaxOpenConns(16)

	// The reconciler skips a machine whose lock is held by a deploy.
	hold := f.db.MustBegin()
	hold.MustExec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id) VALUES('a0','inc-1',$1)`, tenantA)
	start := time.Now()
	pass, err := svc.Reconcile(t.Context(), tenantA)
	require.NoError(t, err)
	require.True(t, pass.Won)
	require.GreaterOrEqual(t, pass.Skipped, 1)
	require.Less(t, time.Since(start), 5*time.Second)
	require.NoError(t, hold.Rollback())

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, 1000)
	deploys := map[string]int{}
	var mu sync.Mutex
	run := func(name string, step func(i int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				if err := step(i); err != nil && ctx.Err() == nil {
					errs <- fmt.Errorf("%s: %w", name, err)
					return
				}
				mu.Lock()
				deploys[name]++
				mu.Unlock()
			}
		}()
	}
	deploy := func(label, prefix string, private bool) func(int) error {
		return func(i int) error {
			rid := fmt.Sprintf("%s-%d", label, i)
			tx, err := f.db.BeginTxx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if _, err = tx.Exec(`INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES($1,$2,'{}','building')`, rid, label); err != nil {
				return err
			}
			pool := []string{prefix + "0", prefix + "1", prefix + "2"}
			if private {
				// variables.go:349: markers in position order.
				for _, m := range pool {
					if _, err = tx.Exec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id)
 VALUES($1,'inc-1',$2) ON CONFLICT DO NOTHING`, m, tenantA); err != nil {
						return err
					}
				}
			}
			// releases.go:446-490.
			if _, err = tx.Exec(`DELETE FROM sandbox_app_targets t USING sandbox_app_releases r WHERE t.release_id=r.id AND r.app_label=$1`, label); err != nil {
				return err
			}
			for pos, m := range pool {
				if _, err = tx.Exec(`INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,position,wanted)
 VALUES($1,$2,'inc-1',$3,true)`, m, rid, pos); err != nil {
					return err
				}
			}
			if _, err = tx.Exec(`UPDATE sandbox_app_releases SET state='live' WHERE id=$1`, rid); err != nil {
				return err
			}
			if _, err = tx.Exec(`UPDATE sandbox_apps SET active_release=$1 WHERE label=$2`, rid, label); err != nil {
				return err
			}
			return tx.Commit()
		}
	}
	run("deploy", deploy("app-a", "a", true))
	run("promotion", deploy("app-b", "b", false))
	var skipped atomic.Int64
	run("reconciler", func(int) error {
		p, err := svc.Reconcile(ctx, tenantA)
		skipped.Add(int64(p.Skipped))
		return err
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NotContains(t, strings.ToLower(err.Error()), "deadlock")
		require.NoError(t, err)
	}
	require.Positive(t, deploys["deploy"])
	require.Positive(t, deploys["promotion"])
	require.Positive(t, deploys["reconciler"])
	t.Logf("deploys %d, promotions %d, reconciler passes %d, skipped %d", deploys["deploy"], deploys["promotion"],
		deploys["reconciler"], skipped.Load())
	f.t = t
	f.consistent(tenantA)
}
