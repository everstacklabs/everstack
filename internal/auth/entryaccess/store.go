package entryaccess

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
)

func fmtKey(db *sqlx.DB, parts []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%p", db)
	for _, p := range parts {
		fmt.Fprintf(&b, ":%d:%s", len(p), p)
	}
	return b.String()
}

func loadSnapshot(ctx context.Context, db *sqlx.DB, target Target, userID string) (snapshot, error) {
	s := snapshot{organizationID: target.OrganizationID}
	if _, err := uuid.Parse(userID); err != nil {
		return s, nil // Invalid platform IDs are nonmembers; do not query or cast.
	}
	if db == nil {
		return s, errors.New("platform database unavailable")
	}
	// One repeatable snapshot prevents mixing a default before its edit with an
	// exclusion or role after it. All policy reads use the configured org UUID.
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if s.organizationID == "" {
		s.organizationID, err = lookupInstanceOrg(ctx, tx, target)
		if errors.Is(err, sql.ErrNoRows) {
			return s, nil
		}
		if err != nil {
			return s, err
		}
	}
	if ctx.Value(membershipLookup{}) == true {
		err = tx.QueryRowxContext(ctx, `SELECT id::text, COALESCE(role,'') FROM everstack.organization_members
 WHERE organization_id=$1::uuid AND user_id=$2::uuid`, s.organizationID, userID).Scan(&s.membershipID, &s.role)
	} else {
		err = tx.GetContext(ctx, &s.role, `SELECT COALESCE(role,'') FROM everstack.organization_members WHERE organization_id=$1::uuid AND user_id=$2::uuid LIMIT 1`, s.organizationID, userID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.member = true
	if s.role == "owner" || s.role == "admin" {
		return s, tx.Commit()
	}
	if s.role != "member" && s.role != "viewer" {
		logger.WithFields("organization_id", s.organizationID, "user_id", userID).Warn("access entry: unknown organization role treated as viewer")
	}
	var present bool
	err = tx.GetContext(ctx, &present, `SELECT to_regclass('everstack.org_access_bindings') IS NOT NULL`)
	if err != nil {
		return s, err
	}
	if !present {
		s.legacy = true
		return s, tx.Commit()
	}
	// Resolve the workspace from the instance, never a token's workspace claim.
	err = tx.GetContext(ctx, &s.workspaceID, `SELECT w.id::text FROM everstack.tenant_config tc
  JOIN everstack.workspaces w ON w.organization_id=tc.organization_id AND w.id=tc.workspace_id
  WHERE tc.organization_id=$1::uuid AND tc.instance_id::text=$2 LIMIT 1`, s.organizationID, target.InstanceID)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var raw []byte
	err = tx.GetContext(ctx, &raw, policyQuery, s.organizationID)
	if err != nil {
		var pg *pgconn.PgError
		// A missing roles/exclusions table is a broken migration, not the
		// compatibility fallback. Only the bindings relation qualifies.
		if errors.As(err, &pg) && pg.Code == "42P01" && (pg.TableName == "org_access_bindings" || strings.Contains(pg.Message, `"everstack.org_access_bindings"`)) {
			s.legacy = true
			return s, nil // transaction is aborted; rollback before compatibility use
		}
		return s, err
	}
	var policy struct {
		Bindings   []access.Binding
		Exclusions []access.Exclusion
		Roles      []access.Role
	}
	if err = json.Unmarshal(raw, &policy); err != nil {
		return s, err
	}
	s.bindings, s.exclusions = policy.Bindings, policy.Exclusions
	s.roles = make(map[string]access.Role, len(policy.Roles))
	for _, role := range policy.Roles {
		s.roles[role.ID] = role
	}
	return s, tx.Commit()
}

// lookupInstanceOrg resolves the organization that owns an instance from the
// server's own tenant_config row. It is the only source of an organization ID
// when the target carries none: nothing here reads the request. The snapshot
// runs it inside its transaction and the mode lookup runs it on the pool.
func lookupInstanceOrg(ctx context.Context, q sqlx.QueryerContext, target Target) (string, error) {
	var organizationID string
	err := sqlx.GetContext(ctx, q, &organizationID, `SELECT tc.organization_id::text
   FROM everstack.tenant_config tc JOIN everstack.organizations o ON o.id=tc.organization_id
   WHERE tc.instance_id::text=$1 AND ($2='' OR o.slug=$2) LIMIT 1`, target.InstanceID, target.OrganizationSlug)
	return organizationID, err
}

// loadOrgMode reads the organization's own enforcement setting for a target.
// The organization is the target's, else the instance's tenant_config row. An
// empty mode means "inherit the floor": no organization, a null column, an
// unrecognized value, or a column that does not exist yet.
//
// The column is read through to_jsonb so a gateway rolled before the services
// migration reads null instead of failing (the same device as the
// billingidentity limit scope lookup). 42703 is handled as well in case a
// planner ever resolves the column name eagerly. This runs on the pool, never
// inside the snapshot transaction, so a failure here cannot abort that read.
func loadOrgMode(ctx context.Context, db *sqlx.DB, target Target) (string, Mode, error) {
	if db == nil {
		return "", "", errors.New("platform database unavailable")
	}
	organizationID := target.OrganizationID
	if organizationID == "" {
		if target.InstanceID == "" {
			return "", "", nil
		}
		var err error
		organizationID, err = lookupInstanceOrg(ctx, db, target)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil
		}
		if err != nil {
			return "", "", err
		}
	}
	if _, err := uuid.Parse(organizationID); err != nil {
		return organizationID, "", nil // Not a platform organization; do not query or cast.
	}
	var value string
	err := db.GetContext(ctx, &value, `SELECT COALESCE(to_jsonb(o) ->> 'access_enforcement','') FROM everstack.organizations o WHERE o.id=$1::uuid`, organizationID)
	if errors.Is(err, sql.ErrNoRows) {
		return organizationID, "", nil
	}
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "42703" {
			return organizationID, "", nil
		}
		return organizationID, "", err
	}
	return organizationID, parseOrgMode(value), nil
}

// loadEnforcingOrganizations reads every organization whose setting is
// "enforce", and those organizations' instances. Before the services
// migration has added the column (42703), or on a database with no platform
// tables at all (42P01), nothing enforces: that is an empty list, read
// successfully, not a failure.
func loadEnforcingOrganizations(ctx context.Context, db *sqlx.DB) (enforcingSet, error) {
	set := enforcingSet{organizations: map[string]struct{}{}, instances: map[string]string{}}
	if db == nil {
		return set, errors.New("platform database unavailable")
	}
	absent := func(err error) bool {
		var pg *pgconn.PgError
		return errors.As(err, &pg) && (pg.Code == "42703" || pg.Code == "42P01")
	}
	var organizations []string
	err := db.SelectContext(ctx, &organizations, `SELECT o.id::text FROM everstack.organizations o WHERE o.access_enforcement = 'enforce'`)
	if absent(err) {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	for _, id := range organizations {
		set.organizations[strings.ToLower(id)] = struct{}{}
	}
	if len(organizations) == 0 {
		return set, nil
	}
	var instances []struct {
		InstanceID     string `db:"instance_id"`
		OrganizationID string `db:"organization_id"`
	}
	err = db.SelectContext(ctx, &instances, `SELECT tc.instance_id::text AS instance_id, tc.organization_id::text AS organization_id
   FROM everstack.tenant_config tc JOIN everstack.organizations o ON o.id = tc.organization_id
   WHERE o.access_enforcement = 'enforce'`)
	if absent(err) {
		// Organizations without an instance table: the ids alone still match
		// every target that names its organization.
		return set, nil
	}
	if err != nil {
		return set, err
	}
	for _, row := range instances {
		// An instance of an organization that started enforcing between the
		// two reads is still listed; the next refresh adds the organization.
		set.instances[strings.ToLower(row.InstanceID)] = strings.ToLower(row.OrganizationID)
	}
	return set, nil
}

const policyQuery = `SELECT jsonb_build_object(
 'Bindings', COALESCE((SELECT jsonb_agg(jsonb_build_object('UserID',COALESCE(user_id::text,''), 'BuiltinRole',COALESCE(builtin_role,''), 'RoleID',COALESCE(role_id::text,''), 'WorkspaceID',COALESCE(workspace_id::text,''))) FROM everstack.org_access_bindings WHERE organization_id=$1::uuid), '[]'::jsonb),
 'Exclusions', COALESCE((SELECT jsonb_agg(jsonb_build_object('UserID',user_id::text, 'WorkspaceID',COALESCE(workspace_id::text,''))) FROM everstack.org_access_exclusions WHERE organization_id=$1::uuid), '[]'::jsonb),
 'Roles', COALESCE((SELECT jsonb_agg(jsonb_build_object('ID',id::text, 'Permissions',permissions)) FROM everstack.org_roles WHERE organization_id=$1::uuid), '[]'::jsonb))`

// errIdentityUnresolved is a definitive answer (no such person, or more than
// one), unlike a store error, which says nothing about the person.
var errIdentityUnresolved = errors.New("platform identity unresolved")

// The cloud's OIDC/launch-code subject is users.id; legacy exchange tokens
// carry users.external_id. Both are authoritative platform identifiers. Refuse
// ambiguous matches rather than guessing. No email-based linking happens here.
func resolveCloudIdentity(ctx context.Context, db *sqlx.DB, identity string) (string, error) {
	if identity == "" {
		return "", errIdentityUnresolved
	}
	if db == nil {
		return "", errors.New("platform identity unavailable")
	}
	var ids []string
	err := db.SelectContext(ctx, &ids, `SELECT id::text FROM everstack.users WHERE id::text=$1 OR external_id=$1`, identity)
	if err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", errIdentityUnresolved
	}
	if _, err := uuid.Parse(ids[0]); err != nil {
		return "", err
	}
	return ids[0], nil
}

// LocalUserIs reports whether a gateway-local user is the platform person
// platformID, through the cloud identity persisted on the local account. With
// separate databases one browser can hold a local session and a platform
// cookie, and the two name the same person by different ids. False is a
// definitive answer; a failed lookup is an error and says nothing.
func LocalUserIs(ctx context.Context, platformDB, localDB *sqlx.DB, localID, platformID string) (bool, error) {
	id, err := uuid.Parse(localID)
	if err != nil || id.String() != localID || platformID == "" {
		return false, nil
	}
	if platformDB == nil || localDB == nil {
		return false, errors.New("platform identity unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var identity sql.NullString
	err = localDB.GetContext(ctx, &identity, `SELECT external_id FROM everstack.users WHERE id=$1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	resolved, err := resolveCloudIdentity(ctx, platformDB, identity.String)
	if errors.Is(err, errIdentityUnresolved) {
		return false, nil
	}
	return err == nil && resolved == platformID, err
}
