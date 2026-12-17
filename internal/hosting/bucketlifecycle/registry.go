// Package bucketlifecycle is the platform-side contract between the managed
// gateway and the control plane. They need not share a process or a database.
// It deliberately has no dependency on the blob client or on the RPC server.
package bucketlifecycle

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
)

// LockKey is in the platform database. Enrollment takes the transaction
// lock. DeleteInstance holds the session lock through the legacy teardown
// too, so the first enrollment cannot slip past a negative lookup.
func LockKey(instance string) string { return "hosting-bucket-registration/" + instance }

// Location pins both the gateway database and the original private cell.
// An empty database or an empty replacement cell is not an absence proof.
type Location struct {
	Gateway string `db:"gateway_id"`
	Cell    string `db:"cell_id"`
	Bucket  string `db:"cell_bucket"`
}

type Registration struct {
	Location
	Organization string `db:"organization_id"`
	Workspace    string `db:"workspace_id"`
	Request      string `db:"request_id"`
	Drained      bool   `db:"drained"`
}

var ErrUnavailable = errors.New("hosting bucket registration unavailable")

// Bind the live database identities, not aliases, cached route data or a
// caller-supplied organization. Unknown, paused and stopped are not active.
const scope = `
 FROM everstack.managed_instances mi
 JOIN everstack.tenant_config tc ON tc.instance_id=mi.id
  AND tc.workspace_id=mi.workspace_id AND tc.organization_id=mi.organization_id
 JOIN everstack.workspaces w ON w.id=mi.workspace_id AND w.organization_id=mi.organization_id`

const active = `
 WHERE mi.id=$1 AND mi.deleted_at IS NULL AND mi.backend_type='shared'
 AND mi.status IN ('running','degraded') AND mi.paused_at IS NULL AND mi.paused_reason IS NULL
 AND tc.status='active' AND tc.paused_at IS NULL AND tc.paused_reason IS NULL
 AND tc.region=mi.region AND btrim(mi.region)<>''
 AND tc.schema_name=mi.db_schema_name AND mi.db_schema_name='inst_'||replace(mi.id::text,'-','_')`

// custody matches the same live identity as active, but not the instance's
// running state. A paused, stopped or unpaid instance still owns its files,
// so deciding, draining, cleanup and the final teardown must keep working.
// Admission (new files, enrollment) always uses active.
const custody = `
 WHERE mi.id=$1 AND mi.deleted_at IS NULL AND mi.backend_type='shared' AND mi.status<>'deleting'
 AND tc.region=mi.region AND btrim(mi.region)<>''
 AND tc.schema_name=mi.db_schema_name AND mi.db_schema_name='inst_'||replace(mi.id::text,'-','_')`

const registered = `SELECT r.organization_id::text, r.workspace_id::text, r.gateway_id::text,
 r.cell_id, r.cell_bucket, COALESCE(r.request_id::text,'') AS request_id, r.drained_at IS NOT NULL AS drained` + scope + `
 JOIN everstack.hosting_bucket_registrations r ON r.instance_id=mi.id
  AND r.organization_id=mi.organization_id AND r.workspace_id=mi.workspace_id
  AND (r.request_id IS NULL OR (r.requested_by IS NOT NULL
       AND r.membership_id IS NOT NULL AND r.requested_at IS NOT NULL))`

const lookup = registered + active

const custodyLookup = registered + custody

// Lookup must fail closed even for no rows. Only the control plane's separate
// registration existence check distinguishes a never-enrolled instance.
// It requires an active instance: use it for admission only.
func Lookup(ctx context.Context, db *sqlx.DB, instance string) (Registration, error) {
	var r Registration
	err := db.GetContext(ctx, &r, lookup, instance)
	return r, err
}

// Lock revalidates an active enrolled instance inside a platform transaction.
func Lock(ctx context.Context, tx *sqlx.Tx, instance string) (Registration, error) {
	var r Registration
	err := tx.GetContext(ctx, &r, lookup+` FOR UPDATE OF mi,tc,r FOR SHARE OF w`, instance)
	return r, err
}

// Custody finds the registration of a live (not deleted) instance whatever
// its running state. Use it for the deletion decision, the drain, cleanup
// claims, the acknowledgement and the final teardown, never for admission.
func Custody(ctx context.Context, db sqlx.QueryerContext, instance string) (Registration, error) {
	var r Registration
	err := sqlx.GetContext(ctx, db, &r, custodyLookup, instance)
	return r, err
}

// LockCustody is Custody inside a platform transaction, with Lock's row locks.
func LockCustody(ctx context.Context, tx *sqlx.Tx, instance string) (Registration, error) {
	var r Registration
	err := tx.GetContext(ctx, &r, custodyLookup+` FOR UPDATE OF mi,tc,r FOR SHARE OF w`, instance)
	return r, err
}

// Enroll commits protection BEFORE the caller can commit its first bucket.
// A failed gateway commit leaves a harmless protected empty scope. A fresh
// statement after the advisory lock sees a concurrent control-plane delete.
func (l Location) Enroll(ctx context.Context, db *sqlx.DB, instance, org string) error {
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked bool
	if err := tx.GetContext(ctx, &locked, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`,
		LockKey(instance)); err != nil || !locked {
		return ErrUnavailable
	}
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO everstack.hosting_bucket_registrations
 (instance_id,organization_id,workspace_id,gateway_id,cell_id,cell_bucket)
 SELECT mi.id,mi.organization_id,mi.workspace_id,$3,$4,$5`+scope+active+`
 AND mi.organization_id=$2 FOR SHARE OF mi,tc,w
 ON CONFLICT (instance_id) DO NOTHING`, instance, org, l.Gateway, l.Cell, l.Bucket)
	if err != nil {
		return err
	}
	var r Registration
	if err = tx.GetContext(ctx, &r, lookup, instance); err != nil ||
		r.Organization != org || r.Location != l || r.Request != "" || r.Drained {
		return ErrUnavailable
	}
	return tx.Commit()
}
