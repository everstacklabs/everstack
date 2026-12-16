package buckets

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const maxUploadAttempts = 3

type Upload struct {
	RequestID, Key, SHA256 string
	SizeBytes              int64
	Body                   io.Reader
}

// Pending returns only the reserved ID. A ready replay never consumes quota
// or contacts the provider again.
type UploadResult struct {
	File            File
	Pending, Replay bool
}

type reservation struct {
	UploadResult
	lease string
	retry bool
}

func (s *Store) Put(ctx context.Context, p Scope, in Upload) (UploadResult, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if _, err := s.check(ctx, p, upload); err != nil {
		return UploadResult{}, err
	}
	if in.SizeBytes > MaxFileBytes {
		return UploadResult{}, ErrTooLarge
	}
	if in.SizeBytes < 0 || in.Body == nil || !canonicalID(in.RequestID) || !validKey(in.Key) || len(in.SHA256) != 64 {
		return UploadResult{}, ErrInvalid
	}
	if _, err := hex.DecodeString(in.SHA256); err != nil {
		return UploadResult{}, ErrInvalid
	}
	in.SHA256 = strings.ToLower(in.SHA256)
	release, err := s.admit(p.Tenant, true)
	if err != nil {
		return UploadResult{}, err
	}
	defer release()
	r, err := s.reserve(ctx, p, in)
	if err != nil {
		return UploadResult{}, err
	}
	if r.lease == "" {
		return r.UploadResult, nil
	}

	writeCtx, stop := context.WithTimeout(ctx, blobTimeout)
	err = s.blobs.put(writeCtx, ref{p, s.blobs.id, r.File.ID}, r.File, in.Body, r.retry)
	stop()
	if err != nil {
		badInput := err == ErrChecksum || err == ErrInvalid
		s.releaseWriter(ctx, p, r, badInput)
		if badInput {
			return UploadResult{}, err
		}
		// Never retry the provider blindly. Only a new, authorized request
		// with the same fingerprint can verify or recreate this exact blob.
		return pending(r.File.ID), nil
	}
	f, err := s.promote(ctx, p, r)
	if err != nil {
		// A lost commit acknowledgement might already be ready. Every
		// follow-up is conditional on the original state and lease.
		s.releaseWriter(ctx, p, r, err == ErrForbidden || err == ErrQuota || err == ErrNotFound)
		return UploadResult{}, err
	}
	return UploadResult{File: f}, nil
}

func pending(id string) UploadResult {
	return UploadResult{File: File{ID: id}, Pending: true}
}

func (s *Store) reserve(ctx context.Context, p Scope, in Upload) (reservation, error) {
	var out reservation
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		b, err := s.bucket(ctx, tx, p, true)
		if err != nil {
			return err
		}
		if b.State != "ready" {
			return ErrPending
		}
		l, err := lockUsage(ctx, tx, p, b, true)
		if err != nil {
			return err
		}
		plan, err := s.authorize(ctx, tx, p, upload)
		if err != nil {
			return err
		}
		var state, membership string
		var active, expired bool
		var attempts int
		f := &out.File
		err = tx.QueryRowContext(ctx, `SELECT id::text,COALESCE(logical_key,''),size_bytes,
 COALESCE(encode(sha256,'hex'),''),changed_at,state,membership_id,lease_id IS NOT NULL,
 COALESCE(lease_until<=clock_timestamp(),false),attempts FROM hosting_bucket_objects
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4
 AND writer_id=$5 AND request_id=$6 FOR UPDATE`,
			p.Tenant, p.Project, p.Environment, p.Bucket, p.Actor, in.RequestID).
			Scan(&f.ID, &f.Key, &f.SizeBytes, &f.SHA256, &f.ChangedAt, &state, &membership, &active, &expired, &attempts)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if err := l.check(plan, s.maxBucketObjects, in.SizeBytes, 1); err != nil {
				return err
			}
			*f = File{ID: uuid.NewString(), Key: in.Key, SizeBytes: in.SizeBytes, SHA256: in.SHA256}
			out.lease = uuid.NewString()
			_, err = tx.ExecContext(ctx, `INSERT INTO hosting_bucket_objects
 (tenant_id,project_id,environment_id,bucket_id,id,logical_key,size_bytes,sha256,state,
 request_id,writer_id,membership_id,lease_id,lease_until,retry_at,attempts)
 VALUES ($1,$2,$3,$4,$5,$6,$7,decode($8,'hex'),'uploading',$9,$10,$11,$12,
 statement_timestamp()+$13*interval '1 second',statement_timestamp()+$13*interval '1 second',1)`,
				p.Tenant, p.Project, p.Environment, p.Bucket, f.ID, f.Key, f.SizeBytes, f.SHA256,
				in.RequestID, p.Actor, p.Membership, out.lease, leaseDuration.Seconds())
			if err != nil {
				return err // The live-key partial unique index serializes name collisions.
			}
			return adjust(ctx, tx, p, delta{reservedBytes: f.SizeBytes, reservedObjects: 1})
		case err != nil:
			return err
		case membership != p.Membership || f.Key != in.Key || f.SizeBytes != in.SizeBytes || f.SHA256 != in.SHA256:
			return ErrConflict
		case state == "ready":
			out.Replay = true
			return nil
		case state != "uploading" || expired:
			return ErrConflict
		case active || attempts >= maxUploadAttempts:
			out.UploadResult = pending(f.ID)
			return nil
		}
		if err := l.check(plan, s.maxBucketObjects, 0, 0); err != nil {
			return err
		}
		out.lease, out.retry = uuid.NewString(), true
		return exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_objects SET
 lease_id=$6, lease_until=statement_timestamp()+$7*interval '1 second',
 retry_at=statement_timestamp()+$7*interval '1 second', attempts=attempts+1, changed_at=statement_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND state='uploading' AND lease_id IS NULL AND lease_until>clock_timestamp()`,
			p.Tenant, p.Project, p.Environment, p.Bucket, f.ID, out.lease, leaseDuration.Seconds()))
	})
	if err != nil {
		return reservation{}, err
	}
	return out, nil
}

// If the database itself is unavailable, the existing expiry still hands the
// immutable key to cleanup. Nothing here can publish content or free quota.
func (s *Store) releaseWriter(ctx context.Context, p Scope, r reservation, abort bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		if _, err := s.bucket(ctx, tx, p, true); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE hosting_bucket_objects SET lease_id=NULL,
 state=CASE WHEN $7 THEN 'aborting' ELSE state END,
 retry_at=CASE WHEN $7 THEN statement_timestamp() ELSE retry_at END,
 lease_until=CASE WHEN $7 THEN NULL ELSE lease_until END, changed_at=statement_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND state='uploading' AND lease_id=$6 AND lease_until>clock_timestamp()`,
			p.Tenant, p.Project, p.Environment, p.Bucket, r.File.ID, r.lease, abort)
		return err
	})
}

func (s *Store) promote(ctx context.Context, p Scope, r reservation) (File, error) {
	f := r.File
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		b, err := s.bucket(ctx, tx, p, true)
		if err != nil {
			return err
		}
		if b.State != "ready" {
			return ErrPending
		}
		l, err := lockUsage(ctx, tx, p, b, false)
		if err != nil {
			return err
		}
		plan, err := s.authorize(ctx, tx, p, upload)
		if err != nil {
			return err
		}
		if err := l.check(plan, s.maxBucketObjects, 0, 0); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `UPDATE hosting_bucket_objects SET state='ready',
 lease_id=NULL, lease_until=NULL, retry_at=NULL, attempts=0, changed_at=clock_timestamp()
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND id=$5
 AND state='uploading' AND lease_id=$6 AND lease_until>clock_timestamp() AND writer_id=$7
 AND membership_id=$8 AND size_bytes=$9 AND sha256=decode($10,'hex') AND logical_key=$11
 RETURNING changed_at`, p.Tenant, p.Project, p.Environment, p.Bucket, f.ID, r.lease,
			p.Actor, p.Membership, f.SizeBytes, f.SHA256, f.Key).Scan(&f.ChangedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		return adjust(ctx, tx, p, delta{bytes: f.SizeBytes, objects: 1, reservedBytes: -f.SizeBytes, reservedObjects: -1})
	})
	if err != nil {
		return File{}, err
	}
	s.emit(p, f.ID, Reading{At: f.ChangedAt, BytesDelta: f.SizeBytes, ObjectsDelta: 1})
	return f, nil
}
