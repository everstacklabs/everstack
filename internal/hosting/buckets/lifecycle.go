package buckets

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/hosting/bucketlifecycle"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

func (s *Store) location(ctx context.Context, db sqlx.QueryerContext) (bucketlifecycle.Location, error) {
	var l bucketlifecycle.Location
	if err := sqlx.GetContext(ctx, db, &l.Gateway, `SELECT id::text FROM hosting_bucket_gateway WHERE singleton`); err != nil ||
		!canonicalID(l.Gateway) || s.blobs.client == nil {
		return l, ErrUnavailable
	}
	l.Cell, l.Bucket = s.blobs.id, s.blobs.bucket
	return l, nil
}

type admissionCheck uint8

const (
	existingBucket admissionCheck = iota
	enrollBucket
	cleanupClaim
)

// verifyAdmission runs after the caller's gateway locks. The platform
// registration survives a gateway rollback. The local grant commits with
// the first bucket. Existing jobs also need the original storage binding,
// including direct Reconcile calls after a worker restart.
func (s *Store) verifyAdmission(ctx context.Context, tx *sqlx.Tx, tenant, org string, check admissionCheck) error {
	if tx == nil || !canonicalID(tenant) || (check != cleanupClaim && !canonicalID(org)) {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	l, err := s.location(ctx, tx)
	if err != nil {
		return err
	}
	var open bool
	err = tx.GetContext(ctx, &open, `SELECT request_id IS NULL FROM hosting_bucket_fences WHERE tenant_id=$1`, tenant)
	if errors.Is(err, sql.ErrNoRows) && check == enrollBucket {
		// Only a first create in an empty scope can establish custody.
		// Never adopt unregistered data into a newly configured cell.
		if err := requireEmptyScope(ctx, tx, tenant); err != nil {
			return err
		}
		if err = l.Enroll(ctx, s.accounts, tenant, org); err != nil {
			return ErrUnavailable
		}
		return exactlyOne(tx.ExecContext(ctx, `INSERT INTO hosting_bucket_fences (tenant_id) VALUES ($1)`, tenant))
	}
	if err != nil {
		return ErrUnavailable
	}
	if !open {
		if check == cleanupClaim {
			return s.requireDeletion(ctx, tx, tenant)
		}
		return ErrUnavailable
	}
	lookup := bucketlifecycle.Lookup
	if check == cleanupClaim {
		// Releasing reservations and removing files must keep working on a
		// paused or stopped instance. New files still need an active one.
		lookup = custodyOf
	}
	r, err := lookup(ctx, s.accounts, tenant)
	if err != nil || r.Location != l || r.Request != "" || r.Drained ||
		(check != cleanupClaim && r.Organization != org) {
		return ErrUnavailable
	}
	return nil
}

func custodyOf(ctx context.Context, db *sqlx.DB, instance string) (bucketlifecycle.Registration, error) {
	return bucketlifecycle.Custody(ctx, db, instance)
}

func workerContext(ctx context.Context) bool {
	return !contextkeys.IsTenantAuthenticated(ctx) && contextkeys.AgentHop(ctx) == 0 &&
		contextkeys.GetTenantID(ctx) == "" && contextkeys.CloudUserIDFromContext(ctx) == ""
}

// RegisteredTenants pages the trusted platform registry for this gateway
// and cell. The caller must continue sweeping after admission is disabled.
func (s *Store) RegisteredTenants(ctx context.Context, after string, limit int) ([]string, error) {
	if s == nil || !workerContext(ctx) {
		return nil, ErrForbidden
	}
	if limit < 1 || limit > 100 || after != "" && !canonicalID(after) {
		return nil, ErrInvalid
	}
	if after == "" {
		after = uuid.Nil.String()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	l, err := s.location(ctx, s.db)
	if err != nil {
		return nil, err
	}
	var ids []string
	err = s.accounts.SelectContext(ctx, &ids, `SELECT instance_id::text FROM everstack.hosting_bucket_registrations r
 WHERE gateway_id=$1 AND cell_id=$2 AND cell_bucket=$3 AND drained_at IS NULL AND instance_id>$4
 ORDER BY r.instance_id LIMIT $5`, l.Gateway, l.Cell, l.Bucket, after, limit)
	if err != nil {
		return nil, ErrUnavailable
	}
	return ids, nil
}

// Maintain advances at most one bucket, schedules at most 100 ready files,
// and runs at most limit due cleanup jobs. No transaction or project lock
// spans provider I/O. All progress is durable, including a decision that
// raced the first create and left an enrolled but empty database.
func (s *Store) Maintain(ctx context.Context, instance string, limit int) (Sweep, error) {
	if s == nil || !workerContext(ctx) {
		return Sweep{}, ErrForbidden
	}
	if !canonicalID(instance) || limit < 1 || limit > 100 {
		return Sweep{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	l, err := s.location(ctx, s.db)
	if err != nil {
		return Sweep{}, err
	}
	r, err := bucketlifecycle.Custody(ctx, s.accounts, instance)
	if err != nil || r.Location != l {
		return Sweep{}, ErrUnavailable
	}
	if r.Drained {
		return Sweep{}, nil
	}
	if r.Request != "" {
		done, err := s.drainBatch(ctx, instance, r)
		if err != nil {
			return Sweep{}, err
		}
		if done {
			if err = s.acknowledge(ctx, instance, r); err != nil {
				return Sweep{}, ErrUnavailable
			}
			return Sweep{}, nil
		}
	}
	return s.Reconcile(ctx, instance, limit)
}

func (s *Store) drainBatch(ctx context.Context, instance string, r bucketlifecycle.Registration) (bool, error) {
	// Commit the fence alone first. An older writer can hold a bucket lock
	// while acquiring SHARE on the gate. Waiting on that gate while also
	// taking bucket locks in this transaction would invert its lock order.
	if err := s.grouped(ctx, instance, func(ctx context.Context, tx *sqlx.Tx) error {
		if !s.permanent(ctx, tx, instance, r.Request) {
			return ErrUnavailable
		}
		var existing sql.NullString
		err := tx.GetContext(ctx, &existing, `SELECT request_id::text FROM hosting_bucket_fences WHERE tenant_id=$1`, instance)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// The platform registration can commit just before a failed
			// first gateway commit. Fence even that empty scope.
			if err := requireEmptyScope(ctx, tx, instance); err != nil {
				return err
			}
			return exactlyOne(tx.ExecContext(ctx, `INSERT INTO hosting_bucket_fences (tenant_id,request_id) VALUES ($1,$2)`, instance, r.Request))
		case err != nil:
			return ErrUnavailable
		case !existing.Valid:
			return exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_fences SET request_id=$2
 WHERE tenant_id=$1 AND request_id IS NULL`, instance, r.Request))
		case existing.String != r.Request:
			return ErrUnavailable
		default:
			return nil
		}
	}); err != nil {
		return false, err
	}

	var done bool
	err := s.grouped(ctx, instance, func(ctx context.Context, tx *sqlx.Tx) error {
		var err error
		done, err = s.DrainTx(ctx, tx, instance)
		return err
	})
	return done && err == nil, err
}

// Explicit READ COMMITTED is required. A snapshot from before the grouping
// lock wait could miss a just-committed bucket and falsely report absence.
func (s *Store) grouped(ctx context.Context, instance string, fn func(context.Context, *sqlx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := projects.BeginReservationTx(ctx, s.db)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if database.SetTenantGUC(ctx, tx, instance) != nil || projects.LockGroupingTx(ctx, tx, instance) != nil {
		return ErrUnavailable
	}
	if err = fn(ctx, tx); err != nil {
		return safeError(err)
	}
	return safeError(tx.Commit())
}

func (s *Store) permanent(ctx context.Context, tx *sqlx.Tx, instance, request string) bool {
	if !workerContext(ctx) || !canonicalID(instance) || !canonicalID(request) {
		return false
	}
	l, err := s.location(ctx, tx)
	if err != nil {
		return false
	}
	r, err := bucketlifecycle.Custody(ctx, s.accounts, instance)
	return err == nil && r.Request == request && r.Location == l && !r.Drained
}

// verifyDeletion is the engine's mandatory callback. A caller-supplied
// additional veto can never substitute for the durable platform decision
// and the matching, already-committed gateway fence.
func (s *Store) verifyDeletion(ctx context.Context, tx *sqlx.Tx, instance string) (bool, error) {
	if !workerContext(ctx) || !canonicalID(instance) {
		return false, nil
	}
	var request string
	err := tx.GetContext(ctx, &request, `SELECT request_id::text FROM hosting_bucket_fences
 WHERE tenant_id=$1 AND request_id IS NOT NULL AND current_setting('app.current_tenant',true)=$1`, instance)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || !s.permanent(ctx, tx, instance, request) {
		return false, ErrUnavailable
	}
	return true, nil
}

// Only Maintain can send the acknowledgement, after the gateway commit.
// Compare the original request and location even after a lost reply.
func (s *Store) acknowledge(ctx context.Context, instance string, expected bucketlifecycle.Registration) error {
	tx, err := s.accounts.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return ErrUnavailable
	}
	r, err := bucketlifecycle.LockCustody(ctx, tx, instance)
	if err != nil || r.Request == "" || r.Request != expected.Request || r.Location != expected.Location ||
		r.Organization != expected.Organization || r.Workspace != expected.Workspace {
		return ErrUnavailable
	}
	if r.Drained {
		return nil
	}
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE everstack.hosting_bucket_registrations
 SET drained_at=clock_timestamp() WHERE instance_id=$1 AND request_id=$2 AND drained_at IS NULL`, instance, r.Request)); err != nil {
		return ErrUnavailable
	}
	return safeError(tx.Commit())
}
