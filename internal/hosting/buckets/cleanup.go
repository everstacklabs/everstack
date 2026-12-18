package buckets

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Delete hides a ready file by its immutable ID. A true result means that
// cleanup is still pending. A retry cannot follow a reused filename.
func (s *Store) Delete(ctx context.Context, p Scope, id, confirm string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if _, err := s.check(ctx, p, deleteFile); err != nil {
		return false, err
	}
	if !canonicalID(id) || id != confirm {
		return false, ErrInvalid
	}
	if _, err := s.admit(p.Tenant, false); err != nil {
		return false, err
	}
	var state string
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, true); err != nil {
			return err
		}
		if _, err := s.authorize(ctx, tx, p, deleteFile); err != nil {
			return err
		}
		if err := tx.GetContext(ctx, &state, `SELECT state FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND state IN ('ready','deleting','deleted') FOR UPDATE`, p.Tenant, p.Project, p.Environment, p.Bucket, id); err != nil {
			return err
		}
		if state != "ready" {
			return nil
		}
		return exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_objects
 SET state='deleting', retry_at=statement_timestamp(), changed_at=statement_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5 AND state='ready'`,
			p.Tenant, p.Project, p.Environment, p.Bucket, id))
	})
	if err != nil || state == "deleted" {
		return false, err
	}
	// The durable transition has committed. Even if this request goes away,
	// the worker can finish it without the user's credentials.
	job, ok, err := s.claim(ctx, p, id)
	if err != nil || !ok {
		return true, nil
	}
	return s.clean(ctx, job) != nil, nil
}

type cleanupJob struct {
	ref
	lease, state string
	size         int64
	attempts     int
}

// Sweep counts work for a single instance. Surface Stuck and non-nil errors
// to the operator. Do not discard jobs after reaching the backoff ceiling.
type Sweep struct {
	Claimed, Completed, Retrying, Stuck int
}

// Reconcile is a bounded internal worker tick for an operator-supplied
// instance. It intentionally survives switch-off. Only expired uploads,
// recorded removals and their delayed absence checks are eligible. It cannot
// start a user delete, approve a write or infer an offboarding decision.
func (s *Store) Reconcile(ctx context.Context, instance string, limit int) (Sweep, error) {
	if s == nil || s.db == nil || !validID(instance) || limit < 1 || limit > 100 {
		return Sweep{}, ErrInvalid
	}
	if err := s.compact(ctx, instance); err != nil {
		return Sweep{}, err
	}
	var due []struct {
		Project     string `db:"project_id"`
		Environment string `db:"environment_id"`
		Bucket      string `db:"bucket_id"`
		ID          string `db:"id"`
	}
	err := s.transaction(ctx, instance, func(tx *sqlx.Tx) error {
		return tx.SelectContext(ctx, &due, `SELECT project_id,environment_id,bucket_id::text,id::text
 FROM hosting_bucket_objects WHERE tenant_id=$1 AND retry_at<=statement_timestamp()
 ORDER BY retry_at,bucket_id,id LIMIT $2`, instance, limit)
	})
	if err != nil {
		return Sweep{}, err
	}
	var report Sweep
	for _, row := range due {
		if ctx.Err() != nil {
			return report, ErrUnavailable
		}
		p := Scope{Tenant: instance, Project: row.Project, Environment: row.Environment, Bucket: row.Bucket}
		job, claimed, claimErr := s.claim(ctx, p, row.ID)
		if claimErr != nil {
			err = claimErr
			continue
		}
		if !claimed {
			continue
		}
		report.Claimed++
		if cleanErr := s.clean(ctx, job); cleanErr != nil {
			report.Retrying++
			if job.attempts >= 5 {
				report.Stuck++
			}
			err = cleanErr
		} else {
			report.Completed++
		}
	}
	return report, err
}

// tombstoneRetention is the upload replay window. A request retried within
// it still finds its deleted file and cannot create it again. Reusing the
// same request id after the window uploads a new file.
const tombstoneRetention = "7 days"

// compact removes at most 512 deleted-file records of this instance that
// are past the replay window and have no pending work.
func (s *Store) compact(ctx context.Context, instance string) error {
	return s.transaction(ctx, instance, func(tx *sqlx.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM hosting_bucket_objects WHERE tenant_id=$1 AND (bucket_id,id) IN (
 SELECT bucket_id,id FROM hosting_bucket_objects WHERE tenant_id=$1 AND state='deleted' AND retry_at IS NULL
 AND lease_id IS NULL AND changed_at<statement_timestamp()-interval '`+tombstoneRetention+`'
 AND created_at<statement_timestamp()-interval '`+tombstoneRetention+`' LIMIT 512)`, instance)
		return err
	})
}

// Each claim is a compare-and-swap in bucket-first lock order. Advancing
// retry_at in the same commit also recovers a worker lost before its DELETE.
func (s *Store) claim(ctx context.Context, p Scope, id string) (cleanupJob, bool, error) {
	job := cleanupJob{ref: ref{p, s.blobs.id, id}, lease: uuid.NewString()}
	var claimed bool
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, true); err != nil {
			if err == ErrNotFound {
				// A concurrent close may have compacted the last row since
				// enumeration. A still-tracked file with a broken placement,
				// however, needs operator attention. Never guess its cell.
				var tracked bool
				if err := tx.GetContext(ctx, &tracked, `SELECT EXISTS (SELECT 1 FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5)`,
					p.Tenant, p.Project, p.Environment, p.Bucket, id); err != nil || tracked {
					return ErrUnavailable
				}
				return nil
			}
			return err
		}
		// A due row can outlive a worker or a pause. Recheck the original
		// decision and storage binding after the bucket lock, even when a
		// stale worker calls Reconcile directly.
		if s.admission == nil {
			return ErrUnavailable
		}
		if err := s.admission(ctx, tx, p.Tenant, "", cleanupClaim); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `UPDATE hosting_bucket_objects SET
 state=CASE WHEN state='uploading' THEN 'aborting' ELSE state END,
 lease_id=$6, lease_until=statement_timestamp()+$7*interval '1 second',
 retry_at=statement_timestamp()+$7*interval '1 second', changed_at=statement_timestamp(),
 attempts=CASE WHEN state='uploading' THEN 1 ELSE LEAST(attempts,29)+1 END
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND state IN ('uploading','aborting','deleting','deleted') AND retry_at<=statement_timestamp()
 AND (lease_until IS NULL OR lease_until<=statement_timestamp())
 RETURNING state,size_bytes,attempts`, p.Tenant, p.Project, p.Environment, p.Bucket,
			id, job.lease, leaseDuration.Seconds()).Scan(&job.state, &job.size, &job.attempts)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		claimed = err == nil
		return err
	})
	return job, claimed && err == nil, err
}

func (s *Store) clean(ctx context.Context, job cleanupJob) error {
	blobCtx, cancel := context.WithTimeout(ctx, blobTimeout)
	err := s.blobs.remove(blobCtx, job.ref)
	cancel()
	if err != nil {
		s.backoff(ctx, job)
		return ErrUnavailable
	}
	return s.finish(ctx, job)
}

func (s *Store) backoff(ctx context.Context, job cleanupJob) {
	p := job.scope
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Losing this update leaves the original bounded lease in place.
	_ = s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, true); err != nil {
			return err
		}
		delay := min(1<<min(job.attempts, 9), 300)
		_, err := tx.ExecContext(ctx, `UPDATE hosting_bucket_objects SET
 lease_id=NULL, lease_until=NULL, retry_at=statement_timestamp()+$7*interval '1 second'
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND lease_id=$6 AND lease_until>clock_timestamp() AND state=$8`,
			p.Tenant, p.Project, p.Environment, p.Bucket, job.id, job.lease, delay, job.state)
		return err
	})
}

func (s *Store) finish(ctx context.Context, job cleanupJob) error {
	p := job.scope
	var at time.Time
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		b, err := s.bucket(ctx, tx, p, true)
		if err != nil {
			return err
		}
		if job.state == "deleted" {
			// Final absence proof beyond all outstanding writer deadlines.
			// Keep only the replay fence until the bucket itself is removed.
			return exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_objects SET
 lease_id=NULL, lease_until=NULL, retry_at=NULL, size_bytes=0, attempts=0, changed_at=clock_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND lease_id=$6 AND lease_until>clock_timestamp() AND state='deleted'`,
				p.Tenant, p.Project, p.Environment, p.Bucket, job.id, job.lease))
		}
		if _, err = lockUsage(ctx, tx, p, b, false); err != nil {
			return err
		}
		// A timed-out provider writer can still land after the first DELETE.
		// Revisit the immutable key later, without a second ledger release.
		err = tx.QueryRowContext(ctx, `UPDATE hosting_bucket_objects SET
 state='deleted', logical_key=NULL, sha256=NULL, lease_id=NULL, lease_until=NULL, attempts=0,
 retry_at=clock_timestamp()+$9*interval '1 second', changed_at=clock_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND lease_id=$6 AND lease_until>clock_timestamp() AND state=$7 AND size_bytes=$8
 RETURNING changed_at`, p.Tenant, p.Project, p.Environment, p.Bucket,
			job.id, job.lease, job.state, job.size, (leaseDuration + blobTimeout).Seconds()).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		switch job.state {
		case "deleting":
			return adjust(ctx, tx, p, delta{bytes: -job.size, objects: -1})
		case "aborting":
			return adjust(ctx, tx, p, delta{reservedBytes: -job.size, reservedObjects: -1})
		default:
			return ErrConflict
		}
	})
	if err == nil && job.state == "deleting" {
		s.emit(p, job.id, Reading{At: at, BytesDelta: -job.size, ObjectsDelta: -1})
	}
	return err
}
