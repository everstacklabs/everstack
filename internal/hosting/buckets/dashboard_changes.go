package buckets

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

type creationIDs struct {
	BucketID    string `json:"bucket_id"`
	ComponentID string `json:"component_id"`
	PlacementID string `json:"placement_id"`
}

// Created always describes the original creation. No current usage or
// bucket details are exposed to a write-only principal on replay.
type Created struct {
	creationIDs
	Kind     string `json:"kind"`
	Revision int64  `json:"revision"`
	Usage    struct {
		Bytes         int64 `json:"bytes"`
		Objects       int64 `json:"objects"`
		ReservedBytes int64 `json:"reserved_bytes"`
	} `json:"usage"`
}

func changeError(err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, projects.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, projects.ErrInvalid), errors.Is(err, receipts.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, projects.ErrConflict), errors.Is(err, receipts.ErrConflict):
		return ErrConflict
	case errors.Is(err, projects.ErrLimit):
		return ErrQuota
	case errors.Is(err, projects.ErrChanged):
		return ErrChanged
	case errors.Is(err, projects.ErrBusy), errors.As(err, &pg) && pg.Code == "55P03":
		return ErrBusy
	default:
		return safeError(err)
	}
}

func claimComponent(ctx context.Context, tx *sqlx.Tx, p Scope, slug, id string) error {
	return changeError(projects.ClaimComponentTx(ctx, tx, projects.ComponentScope{
		Tenant: p.Tenant, Project: p.Project, Environment: p.Environment,
	}, slug, id))
}

// edit owns the lock order for both structural mutations. Resolve the exact
// Production parent before exposing conflicts, including a receipt belonging
// to a different request. No blob operation runs inside this transaction.
func (d *Dashboard) edit(ctx context.Context, p Scope, op operation, key *receipts.Key, fn func(*sqlx.Tx) error) error {
	if d.ProjectsFor(p.Tenant) == nil {
		return ErrNotFound
	}
	if _, err := d.check(ctx, p, op); err != nil {
		return err
	}
	tx, err := projects.BeginReservationTx(ctx, d.db)
	if err != nil {
		return ErrUnavailable
	}
	defer tx.Rollback()
	if err = database.SetTenantGUC(ctx, tx, p.Tenant); err != nil {
		return ErrUnavailable
	}
	locks := projects.NewLocks(tx, p.Tenant)
	if key != nil {
		if locks.Enter(projects.StepReceipt) != nil {
			return ErrUnavailable
		}
		if err = d.config.Receipts.LockTx(ctx, tx, *key); err != nil {
			return changeError(err)
		}
	}
	if err = locks.Grouping(ctx, true); err != nil {
		return changeError(err)
	}
	if locks.Enter(projects.StepProjects) != nil {
		return ErrUnavailable
	}
	if _, err = lockParent(ctx, tx, p); err != nil {
		return err
	}
	if locks.Enter(projects.StepServices) != nil {
		return ErrUnavailable
	}
	if err = fn(tx); err != nil {
		return changeError(err)
	}
	return changeError(tx.Commit())
}

func (d *Dashboard) Create(ctx context.Context, p Scope, in Create) (Created, error) {
	if p.Bucket != "" || !in.valid() {
		return Created{}, ErrInvalid
	}
	key := receipts.Key{Tenant: p.Tenant, RequestID: in.RequestID}
	claim := receipts.Claim{
		Operation: "hosting.bucket.create", Actor: p.Actor, Membership: p.Membership,
		Project: p.Project, Environment: p.Environment, Input: in,
	}
	var ids creationIDs
	err := d.edit(ctx, p, create, &key, func(tx *sqlx.Tx) error {
		if _, err := d.checkMembership(ctx, p, create); err != nil {
			return err
		}
		result, hit, err := d.config.Receipts.CheckTx(ctx, tx, key, claim)
		if err != nil {
			return err
		}
		if hit {
			if json.Unmarshal(result, &ids) != nil || !canonicalID(ids.BucketID) ||
				!canonicalID(ids.ComponentID) || !canonicalID(ids.PlacementID) {
				return ErrUnavailable
			}
			p.Bucket = ids.BucketID
			return d.ReplayTx(ctx, tx, p, in.RequestID, ids.ComponentID, ids.PlacementID)
		}
		b, err := d.CreateTx(ctx, tx, p, in, claimComponent)
		if err != nil {
			return err
		}
		ids = creationIDs{BucketID: b.ID, ComponentID: b.ComponentID, PlacementID: b.PlacementID}
		if _, err = d.record(ctx, tx, p, in.Revision, b, projects.MembershipPlaced); err != nil {
			return err
		}
		if err = d.config.Receipts.RecordTx(ctx, tx, key, claim, ids); err != nil {
			return err
		}
		p.Bucket = b.ID
		_, err = d.authorize(ctx, tx, p, create)
		return err
	})
	if err != nil {
		return Created{}, err
	}
	return Created{creationIDs: ids, Kind: "bucket", Revision: in.Revision + 1}, nil
}

// Remove commits a closing fence alone when cleanup is pending. Only final
// removal advances the project revision or emits a membership change.
func (d *Dashboard) Remove(ctx context.Context, p Scope, in Removal) (projects.Project, bool, error) {
	if in.Revision < 1 || in.Confirm == "" {
		return projects.Project{}, false, ErrInvalid
	}
	var project projects.Project
	var closing bool
	err := d.edit(ctx, p, deleteBucket, nil, func(tx *sqlx.Tx) error {
		b, wait, err := d.RemoveTx(ctx, tx, p, in)
		if err != nil {
			return err
		}
		closing = wait
		if !closing {
			project, err = d.record(ctx, tx, p, in.Revision, b, projects.MembershipRemoved)
			if err != nil {
				return err
			}
		}
		_, err = d.authorize(ctx, tx, p, deleteBucket)
		return err
	})
	if err != nil {
		return projects.Project{}, false, err
	}
	return project, closing, nil
}

func (d *Dashboard) record(ctx context.Context, tx *sqlx.Tx, p Scope, revision int64, b Bucket, kind projects.MembershipKind) (projects.Project, error) {
	project, err := d.config.Projects.EditTx(ctx, tx, p.Tenant, p.Project, revision)
	if err != nil {
		return projects.Project{}, err
	}
	if project.ProductionID != p.Environment {
		return projects.Project{}, ErrNotFound
	}
	action := "resource_added"
	if kind == projects.MembershipRemoved {
		action = "resource_removed"
	}
	if err = exactlyOne(tx.ExecContext(ctx, `INSERT INTO hosting_activity
 (tenant_id,project_id,environment_id,placement_id,actor_id,action,component_id,component_name,resource_kind)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'bucket')`, p.Tenant, p.Project, p.Environment, b.PlacementID, p.Actor,
		action, b.ComponentID, loghistory.RedactJobText(b.Name))); err != nil {
		return projects.Project{}, err
	}
	d.config.Projects.MembershipTx(ctx, tx, projects.MembershipChange{
		Kind: kind, Tenant: p.Tenant, Project: p.Project, Environment: p.Environment,
		Component: b.ComponentID, PlacementID: b.PlacementID, ResourceKind: "bucket", ResourceID: b.ID,
	})
	return project, nil
}
