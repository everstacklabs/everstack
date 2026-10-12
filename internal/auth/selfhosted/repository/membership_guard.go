package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/selfhosted/domain"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Membership writes whose safety depends on what else is in the table (the
// last owner, the first organization) check and write in one transaction
// under a lock, so two concurrent requests cannot both pass the check.

// ErrLastOwner refuses a removal or demotion that would leave an
// organization with no owner.
var ErrLastOwner = errors.New("cannot remove the last owner")

// ErrInviterCannotGrant refuses an invitation whose inviter, at the moment
// it is accepted, is not a member of the organization or may not grant the
// invited role there.
var ErrInviterCannotGrant = errors.New("inviter can no longer grant this role")

// bootstrapLockKey serializes first-run bootstrap across every gateway
// process sharing the database.
const bootstrapLockKey = "everstack.selfhosted.instance_bootstrap"

func (r *OrganizationRepository) BootstrapFirstOrganization(ctx context.Context, userID uuid.UUID, slug, name string) (*domain.Organization, bool, error) {
	var org *domain.Organization
	err := r.inTx(ctx, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, bootstrapLockKey); err != nil {
			return fmt.Errorf("bootstrap lock: %w", err)
		}
		var hasOrg bool
		if err := tx.GetContext(ctx, &hasOrg, `SELECT EXISTS (SELECT 1 FROM everstack.organizations)`); err != nil {
			return err
		}
		if hasOrg {
			return nil
		}
		now := time.Now()
		o := &domain.Organization{ID: uuid.New(), Slug: slug, Name: name, CreatedAt: now, UpdatedAt: now}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO everstack.organizations (id, slug, name, created_at, updated_at) VALUES ($1, $2, $3, $4, $5)`,
			o.ID, o.Slug, o.Name, o.CreatedAt, o.UpdatedAt); err != nil {
		}
		org = o
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return org, org != nil, nil
}

// RemoveMemberKeepingOwner removes userID from orgID unless that would leave
// the organization with no owner (ErrLastOwner). The organization's owner
// rows are locked first, so concurrent removals and demotions see each
// other's writes. When revokeSessionsIfLast is set and this was the user's
// last membership, their sessions are deleted in the same transaction.
func (r *OrganizationRepository) RemoveMemberKeepingOwner(ctx context.Context, orgID, userID uuid.UUID, revokeSessionsIfLast bool) error {
	return r.inTx(ctx, func(tx *sqlx.Tx) error {
		role, err := lockMemberAndOwners(ctx, tx, orgID, userID)
		if err != nil || role == "" {
			return err
		}
		if role == domain.RoleOwner {
			if err := requireAnotherOwner(ctx, tx, orgID, userID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM everstack.organization_members WHERE organization_id = $1 AND user_id = $2`, orgID, userID); err != nil {
			return err
		}
		if !revokeSessionsIfLast {
			return nil
		}
		var remaining bool
		if err := tx.GetContext(ctx, &remaining,
			`SELECT EXISTS (SELECT 1 FROM everstack.organization_members WHERE user_id = $1)`, userID); err != nil {
			return err
		}
		if remaining {
			return nil
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM everstack.sessions WHERE user_id = $1`, userID)
		return err
	})
}

// UpdateMemberRoleKeepingOwner changes userID's role in orgID unless that
// would demote the organization's last owner (ErrLastOwner). It locks like
// RemoveMemberKeepingOwner.
func (r *OrganizationRepository) UpdateMemberRoleKeepingOwner(ctx context.Context, orgID, userID uuid.UUID, newRole string) error {
	return r.inTx(ctx, func(tx *sqlx.Tx) error {
		role, err := lockMemberAndOwners(ctx, tx, orgID, userID)
		if err != nil || role == "" {
			return err
		}
		if role == domain.RoleOwner && newRole != domain.RoleOwner {
			if err := requireAnotherOwner(ctx, tx, orgID, userID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx,
			`UPDATE everstack.organization_members SET role = $1 WHERE organization_id = $2 AND user_id = $3`,
			newRole, orgID, userID)
		return err
	})
}

// AddInvitedMember adds userID to orgID with role on inviterID's invitation,
// provided inviterID can still grant that role there (ErrInviterCannotGrant
// otherwise). The inviter's membership row is read under a share lock in the
// same transaction as the insert, so a concurrent demotion or removal of the
// inviter either commits first and is seen, or waits for the acceptance.
func (r *OrganizationRepository) AddInvitedMember(ctx context.Context, orgID, userID uuid.UUID, role string, inviterID uuid.UUID) error {
	return r.inTx(ctx, func(tx *sqlx.Tx) error {
		var inviterRole string
		if err := tx.GetContext(ctx, &inviterRole,
			`SELECT role FROM everstack.organization_members
			 WHERE organization_id = $1 AND user_id = $2
			 FOR SHARE`, orgID, inviterID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInviterCannotGrant
			}
			return fmt.Errorf("lock inviter: %w", err)
		}
		if !domain.CanGrantRole(inviterRole, role) {
			return ErrInviterCannotGrant
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO everstack.organization_members (id, organization_id, user_id, role, invited_by, joined_at)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.New(), orgID, userID, role, inviterID, time.Now())
		return err
	})
}

// lockMemberAndOwners locks orgID's owner rows (in a fixed order, so
// concurrent callers cannot deadlock) and then userID's own row, and returns
// userID's current role, or "" when they are not a member.
func lockMemberAndOwners(ctx context.Context, tx *sqlx.Tx, orgID, userID uuid.UUID) (string, error) {
	var owners []uuid.UUID
	if err := tx.SelectContext(ctx, &owners,
		`SELECT user_id FROM everstack.organization_members
		 WHERE organization_id = $1 AND role = 'owner'
		 ORDER BY user_id
		 FOR UPDATE`, orgID); err != nil {
		return "", fmt.Errorf("lock owners: %w", err)
	}
	var role string
	if err := tx.GetContext(ctx, &role,
		`SELECT role FROM everstack.organization_members
		 WHERE organization_id = $1 AND user_id = $2
		 FOR UPDATE`, orgID, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("lock member: %w", err)
	}
	return role, nil
}

// requireAnotherOwner returns ErrLastOwner unless orgID has an owner other
// than userID. Callers hold the owner-row locks.
func requireAnotherOwner(ctx context.Context, tx *sqlx.Tx, orgID, userID uuid.UUID) error {
	var others int
	if err := tx.GetContext(ctx, &others,
		`SELECT COUNT(*) FROM everstack.organization_members
		 WHERE organization_id = $1 AND role = 'owner' AND user_id <> $2`, orgID, userID); err != nil {
		return err
	}
	if others == 0 {
		return ErrLastOwner
	}
	return nil
}

func (r *OrganizationRepository) inTx(ctx context.Context, fn func(tx *sqlx.Tx) error) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
