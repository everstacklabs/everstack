package buckets

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Usage struct {
	Bytes           int64     `json:"bytes"`
	Objects         int64     `json:"objects"`
	ReservedBytes   int64     `json:"reserved_bytes"`
	ReservedObjects int64     `json:"reserved_objects"`
	PendingBytes    int64     `json:"pending_removal_bytes"`
	PendingObjects  int64     `json:"pending_removal_objects"`
	ObservedAt      time.Time `json:"observed_at"`
}

type Limits struct {
	FileBytes       int64 `json:"file_bytes"`
	BucketObjects   int64 `json:"bucket_objects"`
	InstanceBytes   int64 `json:"instance_bytes"`
	InstanceObjects int64 `json:"instance_objects"`
}

type Bucket struct {
	ID          string `json:"bucket_id"`
	ComponentID string `json:"component_id"`
	PlacementID string `json:"placement_id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Usage       Usage  `json:"usage"`
	Limits      Limits `json:"limits"`
}

type Create struct {
	RequestID string `json:"request_id"`
	Revision  int64  `json:"revision"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
}

// ClaimComponent is the project owner's cross-kind capacity and namespace
// check under the grouping lock. It must return a safe bucket error on failure.
type ClaimComponent func(ctx context.Context, tx *sqlx.Tx, scope Scope, slug, componentID string) error

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,46}[a-z0-9]$`)

func (in Create) valid() bool {
	return canonicalID(in.RequestID) && in.Revision > 0 && slugPattern.MatchString(in.Slug) &&
		len(in.Name) > 0 && len(in.Name) <= 96 && utf8.ValidString(in.Name) && strings.TrimSpace(in.Name) == in.Name &&
		strings.IndexFunc(in.Name, unicode.IsControl) < 0
}

func (s *Store) limits() Limits {
	return Limits{FileBytes: MaxFileBytes, BucketObjects: s.maxBucketObjects,
		InstanceBytes: MaxInstanceBytes, InstanceObjects: MaxInstanceObjects}
}

func lockParent(ctx context.Context, tx *sqlx.Tx, p Scope) (int64, error) {
	if tx == nil {
		return 0, ErrUnavailable
	}
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT p.revision FROM hosting_projects p
 JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.id
 WHERE p.tenant_id=$1 AND p.id=$2 AND e.id=$3 AND e.kind='production'
 FOR UPDATE OF p`, p.Tenant, p.Project, p.Environment).Scan(&revision)
	return revision, safeError(err)
}

// CreateTx is for a locked receipt miss. The caller owns the receipt and
// exclusive grouping locks, project edit, activity, and commit. Pass the
// unbumped revision. Run EditTx and RecordTx in this same transaction after
// success. Roll back on any error. No physical resource is created here.
func (s *Store) CreateTx(ctx context.Context, tx *sqlx.Tx, p Scope, in Create, claim ClaimComponent) (Bucket, error) {
	if _, err := s.check(ctx, p, create); err != nil {
		return Bucket{}, err
	}
	if p.Bucket != "" || !in.valid() {
		return Bucket{}, ErrInvalid
	}
	if claim == nil {
		return Bucket{}, ErrUnavailable
	}
	revision, err := lockParent(ctx, tx, p)
	if err != nil {
		return Bucket{}, err
	}
	if _, err = s.authorize(ctx, tx, p, create); err != nil {
		return Bucket{}, err
	}
	var used bool
	if err = tx.GetContext(ctx, &used, `SELECT EXISTS (SELECT 1 FROM hosting_bucket_creates
 WHERE tenant_id=$1 AND request_id=$2)`, p.Tenant, in.RequestID); err != nil {
		return Bucket{}, safeError(err)
	}
	if used {
		return Bucket{}, ErrRequestUsed
	}
	if revision != in.Revision {
		return Bucket{}, ErrChanged
	}
	b := Bucket{ID: uuid.NewString(), ComponentID: uuid.NewString(), PlacementID: uuid.NewString(),
		Slug: in.Slug, Name: in.Name, State: "ready", Limits: s.limits()}
	if err = claim(ctx, tx, p, in.Slug, b.ComponentID); err != nil {
		return Bucket{}, safeError(err)
	}
	// Use one timestamp for the resource and the placement's incarnation.
	err = tx.QueryRowContext(ctx, `WITH placed AS (
 INSERT INTO hosting_product_placements
 (tenant_id, project_id, environment_id, component_id, slug, name, kind, resource_id, resource_created_at, placement_id)
 VALUES ($1,$2,$3,$4,$5,$6,'bucket',$7,statement_timestamp(),$8)
 RETURNING tenant_id,project_id,environment_id,resource_id,resource_created_at)
 INSERT INTO hosting_buckets (tenant_id,project_id,environment_id,id,cell_id,created_by,created_at)
 SELECT tenant_id,project_id,environment_id,resource_id,$9,$10,resource_created_at FROM placed
 RETURNING created_at`, p.Tenant, p.Project, p.Environment, b.ComponentID, b.Slug, b.Name,
		b.ID, b.PlacementID, s.blobs.id, p.Actor).Scan(&b.Usage.ObservedAt)
	if err != nil {
		return Bucket{}, safeError(err)
	}
	err = exactlyOne(tx.ExecContext(ctx, `INSERT INTO hosting_bucket_creates
 (tenant_id,project_id,environment_id,actor_id,request_id,bucket_id,component_id)
 VALUES ($1,$2,$3,$4,$5,$6,$7)`, p.Tenant, p.Project, p.Environment, p.Actor, in.RequestID, b.ID, b.ComponentID))
	if err != nil {
		return Bucket{}, err
	}
	return b, nil
}

const bucketSQL = `SELECT b.id::text,p.component_id,p.placement_id::text,p.slug,p.name,b.state,b.cell_id,
 b.bytes,b.objects,b.reserved_bytes,b.reserved_objects,clock_timestamp()
 FROM hosting_buckets b
 JOIN hosting_product_placements p ON p.tenant_id=b.tenant_id AND p.project_id=b.project_id
  AND p.environment_id=b.environment_id AND p.kind='bucket' AND p.resource_id=b.id
  AND p.resource_created_at=b.created_at
 JOIN hosting_environments e ON e.tenant_id=b.tenant_id AND e.project_id=b.project_id
  AND e.id=b.environment_id AND e.kind='production'
 WHERE b.tenant_id=$1 AND b.project_id=$2 AND b.environment_id=$3 AND b.id=$4`

// All data writers take this lock first. Read-side SHARE gives the file
// lookup and the counters one consistent scope without holding it over I/O.
func (s *Store) bucket(ctx context.Context, tx *sqlx.Tx, p Scope, write bool) (Bucket, error) {
	lock := " FOR SHARE OF b"
	if write {
		lock = " FOR UPDATE OF b"
	}
	var b Bucket
	var cell string
	err := tx.QueryRowContext(ctx, bucketSQL+lock, p.Tenant, p.Project, p.Environment, p.Bucket).
		Scan(&b.ID, &b.ComponentID, &b.PlacementID, &b.Slug, &b.Name, &b.State, &cell,
			&b.Usage.Bytes, &b.Usage.Objects, &b.Usage.ReservedBytes, &b.Usage.ReservedObjects, &b.Usage.ObservedAt)
	if err != nil {
		return Bucket{}, safeError(err)
	}
	if cell != s.blobs.id {
		return Bucket{}, ErrUnavailable
	}
	b.Limits = s.limits()
	return b, nil
}

func (s *Store) Get(ctx context.Context, p Scope) (Bucket, error) {
	if _, err := s.check(ctx, p, read); err != nil {
		return Bucket{}, err
	}
	var b Bucket
	err := s.transaction(ctx, p.Tenant, func(tx *sqlx.Tx) error {
		var err error
		b, err = s.bucket(ctx, tx, p, false)
		if err != nil {
			return err
		}
		if _, err = s.authorize(ctx, tx, p, read); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT COALESCE(sum(size_bytes),0), count(*)
 FROM hosting_bucket_objects WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3
 AND bucket_id=$4 AND state='deleting'`, p.Tenant, p.Project, p.Environment, p.Bucket).
			Scan(&b.Usage.PendingBytes, &b.Usage.PendingObjects)
	})
	if err != nil {
		return Bucket{}, err
	}
	// The ledger retains committed usage until verified physical absence.
	// Show visible and pending removal counts separately.
	b.Usage.Bytes -= b.Usage.PendingBytes
	b.Usage.Objects -= b.Usage.PendingObjects
	if b.Usage.Bytes < 0 || b.Usage.Objects < 0 {
		return Bucket{}, ErrUnavailable
	}
	return b, nil
}

// ReplayTx validates immutable IDs from a verified, unexpired shared receipt.
// The caller must check that receipt's actor, membership, scope and intent
// first. A write-only caller can replay the original creation safely without
// learning current usage or borrowing storage.read.
func (s *Store) ReplayTx(ctx context.Context, tx *sqlx.Tx, p Scope, requestID, componentID, placementID string) error {
	if _, err := s.check(ctx, p, create); err != nil {
		return err
	}
	if tx == nil || !canonicalID(p.Bucket) || !canonicalID(requestID) || !canonicalID(componentID) || !canonicalID(placementID) {
		return ErrInvalid
	}
	b, err := s.bucket(ctx, tx, p, false)
	if err != nil {
		return err
	}
	if _, err = s.authorize(ctx, tx, p, create); err != nil {
		return err
	}
	if b.ComponentID != componentID || b.PlacementID != placementID {
		return ErrNotFound
	}
	var ok bool
	if err = tx.GetContext(ctx, &ok, `SELECT EXISTS (SELECT 1 FROM hosting_bucket_creates
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND bucket_id=$4 AND request_id=$5
 AND component_id=$6 AND actor_id=$7 AND deleted_at IS NULL)`,
		p.Tenant, p.Project, p.Environment, p.Bucket, requestID, componentID, p.Actor); err != nil {
		return safeError(err)
	}
	if !ok {
		return ErrNotFound
	}
	if b.State != "ready" {
		return ErrPending
	}
	return nil
}
