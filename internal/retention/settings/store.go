package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/api/tenancy"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

var (
	ErrScope   = errors.New("data retention requires a verified organization and instance")
	ErrOwner   = errors.New("only the organization owner can change data retention")
	ErrMember  = errors.New("organization membership is required")
	ErrVersion = errors.New("data retention settings changed; reload and try again")
)

type Scope struct {
	OrganizationID string
	InstanceID     string
}

type Setting struct {
	Enabled bool  `db:"enabled"`
	Version int64 `db:"version"`
}

type Settings struct {
	Scope              Scope
	Organization       Setting
	Instance           Setting
	CanManage          bool
	unscopedProtection bool
}

func (s Settings) Enabled() bool {
	return s.Organization.Enabled || s.Instance.Enabled || s.unscopedProtection
}

// Store uses the platform/auth database, not a tenant's search_path. Qualified
// tables make organization inheritance identical across instances and replicas.
type Store struct {
	db      *sqlx.DB
	managed bool
	local   *tenancy.LocalScopeResolver
}

func NewStore(db, instanceDB *sqlx.DB, managed bool) *Store {
	return &Store{db: db, managed: managed, local: tenancy.NewLocalScopeResolver(instanceDB, false)}
}

func (s *Store) Scope(ctx context.Context) (Scope, error) {
	id := contextkeys.ExtractTenantID(ctx)
	if tc := tenant.ConfigFromContext(ctx); tc != nil && tc.OrganizationID != "" && tc.InstanceID != "" {
		if id != "" && id != tc.InstanceID && id != tc.OrganizationID {
			return Scope{}, ErrScope
		}
		return Scope{tc.OrganizationID, tc.InstanceID}, nil
	}
	if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok {
		if id == scope.InstanceID || id == scope.OrganizationID {
			return Scope{scope.OrganizationID, scope.InstanceID}, nil
		}
		return Scope{}, ErrScope
	}
	if id == "" || s == nil || s.db == nil {
		return Scope{}, ErrScope
	}
	if s.managed {
		// Background jobs and API keys may carry either an instance or an
		// organization identity. A generic gateway request has no instance.
		var org string
		err := s.db.GetContext(ctx, &org, `SELECT organization_id::text FROM everstack.managed_instances WHERE id::text = $1 AND deleted_at IS NULL`, id)
		if errors.Is(err, sql.ErrNoRows) {
			err = s.db.GetContext(ctx, &org, `SELECT id::text FROM everstack.organizations WHERE id::text = $1`, id)
			if err == nil {
				return Scope{OrganizationID: org}, nil
			}
		}
		if err != nil {
			return Scope{}, fmt.Errorf("resolve retention scope: %w", err)
		}
		return Scope{org, id}, nil
	}
	localID := contextkeys.ExtractTenantID(s.local.Inject(context.Background()))
	if id == localID {
		// Anonymous/local jobs have an instance ID, not an organization. Only
		// infer an organization in the unambiguous single-organization case.
		var orgs []string
		if err := s.db.SelectContext(ctx, &orgs, `SELECT id::text FROM everstack.organizations ORDER BY created_at LIMIT 2`); err != nil {
			return Scope{}, err
		}
		if len(orgs) != 1 {
			return Scope{}, ErrScope
		}
		id = orgs[0]
	}
	return Scope{id, localID}, nil
}

func (s *Store) Read(ctx context.Context, scope Scope) (Settings, error) {
	out := Settings{Scope: scope}
	if s == nil || s.db == nil || scope.OrganizationID == "" {
		return out, ErrScope
	}
	var rows []struct {
		InstanceID string `db:"instance_id"`
		Setting
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT instance_id, enabled, version FROM everstack.data_retention_policies WHERE organization_id = $1 AND ($2 = '' OR instance_id IN ('', $2))`, scope.OrganizationID, scope.InstanceID)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		if row.InstanceID == "" {
			out.Organization = row.Setting
		} else if scope.InstanceID != "" {
			out.Instance = row.Setting
		} else if row.Enabled {
			out.unscopedProtection = true
		}
	}
	return out, nil
}

func (s *Store) Resolve(ctx context.Context) (bool, error) {
	scope, err := s.Scope(ctx)
	if err != nil {
		return false, err
	}
	if scope.InstanceID == "" {
		// Without an instance boundary, do not let an organization alias
		// bypass an instance policy. Other organizations remain unaffected.
		var enabled bool
		err := s.db.GetContext(ctx, &enabled, `SELECT EXISTS (SELECT 1 FROM everstack.data_retention_policies WHERE organization_id = $1 AND enabled)`, scope.OrganizationID)
		return enabled, err
	}
	settings, err := s.Read(ctx, scope)
	return settings.Enabled(), err
}

// AnyEnabled protects logs from libraries that cannot carry request context.
// Do not cache a false result: another replica may enable a policy at any time.
func (s *Store) AnyEnabled(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, ErrScope
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var enabled bool
	err := s.db.GetContext(ctx, &enabled, `SELECT EXISTS (SELECT 1 FROM everstack.data_retention_policies WHERE enabled)`)
	return enabled, err
}

// sessionUserID returns the signed-in user behind a management request, or ""
// for API keys and anonymous callers. Dashboard sessions carry their user under
// different context keys depending on which middleware verified the cookie: the
// managed gateway's cookie-session middleware sets only the cloud user ID, so
// reading the API-key/JWT key alone rejected every managed dashboard request.
// Both keys are written only after session verification, and callers still
// recheck membership and role against the database.
func sessionUserID(ctx context.Context) string {
	if contextkeys.GetAPIKeyHash(ctx) != "" {
		return ""
	}
	return contextkeys.GetAuthenticatedUserID(ctx)
}

// Settings is a management read. API keys cannot edit policy by supplying a
// role, organization ID or user ID in a header or request body.
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	if s == nil || s.db == nil {
		return Settings{}, ErrScope
	}
	scope, err := s.Scope(ctx)
	if err != nil {
		return Settings{}, err
	}
	userID := sessionUserID(ctx)
	if userID == "" {
		return Settings{}, ErrMember
	}
	var role string
	if err := s.db.GetContext(ctx, &role, `SELECT role FROM everstack.organization_members WHERE organization_id::text = $1 AND user_id::text = $2`, scope.OrganizationID, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Settings{}, ErrMember
		}
		return Settings{}, err
	}
	out, err := s.Read(ctx, scope)
	out.CanManage = role == "owner"
	return out, err
}

// Update rechecks ownership and uses compare-and-swap. The audit record contains
// only actor, scope, boolean policy and version, never customer content.
func (s *Store) Update(ctx context.Context, organization bool, enabled bool, version int64) (Settings, error) {
	if s == nil || s.db == nil {
		return Settings{}, ErrScope
	}
	scope, err := s.Scope(ctx)
	if err != nil {
		return Settings{}, err
	}
	userID := sessionUserID(ctx)
	if userID == "" {
		return Settings{}, ErrOwner
	}
	instanceID := scope.InstanceID
	if organization {
		instanceID = ""
	} else if instanceID == "" {
		return Settings{}, ErrScope
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	var role string
	err = tx.GetContext(ctx, &role, `SELECT role FROM everstack.organization_members WHERE organization_id::text = $1 AND user_id::text = $2 FOR SHARE`, scope.OrganizationID, userID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && role != "owner") {
		return Settings{}, ErrOwner
	}
	if err != nil {
		return Settings{}, err
	}
	var next int64
	err = tx.GetContext(ctx, &next, `
		INSERT INTO everstack.data_retention_policies (organization_id, instance_id, enabled, version, updated_by)
		SELECT $1, $2, $3, 1, $4 WHERE $5::bigint = 0
		ON CONFLICT (organization_id, instance_id) DO NOTHING
		RETURNING version`, scope.OrganizationID, instanceID, enabled, userID, version)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.GetContext(ctx, &next, `UPDATE everstack.data_retention_policies SET enabled = $3, version = version + 1, updated_by = $4, updated_at = NOW() WHERE organization_id = $1 AND instance_id = $2 AND version = $5 RETURNING version`, scope.OrganizationID, instanceID, enabled, userID, version)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, ErrVersion
	}
	if err != nil {
		return Settings{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO everstack.data_retention_audit (organization_id, instance_id, enabled, version, actor_id) VALUES ($1, $2, $3, $4, $5)`, scope.OrganizationID, instanceID, enabled, next, userID); err != nil {
		return Settings{}, err
	}
	if err = tx.Commit(); err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}
