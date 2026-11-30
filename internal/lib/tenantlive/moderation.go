package tenantlive

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Staff bans and organisation suspensions (everstack.user_bans and
// everstack.organization_suspensions in the platform database; see
// internal/moderation) reach API keys here. Key authentication asks
// Moderated next to every Deleted check, on cache hits too, so a banned
// user's or a suspended organisation's key stops working before the
// gateway's revoke sweep (cmd/serve/moderation_keys.go) runs.
//
// Answers come from a snapshot refreshed in the background, never from the
// database on the request path. A refresh that fails keeps the last
// snapshot. A gateway that has never loaded one refuses nothing (and logs
// once): with the platform database down at boot, refusing every key would
// take every tenant offline, while the sweep and the tenant pause still
// stop a suspended organisation once the database is back.

var moderationCheck atomic.Pointer[func(tenantID, keyID, userID string) bool]

// SetModerationCheck installs the check (managed gateways only). nil
// removes it, so self-hosted gateways refuse nothing.
func SetModerationCheck(fn func(tenantID, keyID, userID string) bool) {
	if fn == nil {
		moderationCheck.Store(nil)
		return
	}
	moderationCheck.Store(&fn)
}

// Moderated reports whether an API key must be refused: its tenant (an
// instance id or organisation id) belongs to a suspended organisation, or
// the key (by id) or its owner (by user id) belongs to a banned user. Any
// argument may be empty when the caller does not have it.
func Moderated(tenantID, keyID, userID string) bool {
	fn := moderationCheck.Load()
	if fn == nil {
		return false
	}
	return (*fn)(tenantID, keyID, userID)
}

// ModerationTargets is what bans and suspensions in force cover.
type ModerationTargets struct {
	// BannedPrincipals are every id a banned person's keys and SSH keys may
	// carry: Everstack user id, external id, identity user ids.
	BannedPrincipals []string
	// SuspendedOrganizations are organisation ids with a suspension in force.
	SuspendedOrganizations []string
	// SuspendedInstances are every managed instance of those organisations.
	SuspendedInstances []string
	// MissingTables names the moderation tables the platform database does
	// not have. Missing means nobody is banned or suspended, which is right
	// on a self-hosted gateway and a misconfiguration on a managed one, so
	// the snapshot logs it.
	MissingTables []string
}

// Empty reports whether nothing is banned or suspended.
func (t ModerationTargets) Empty() bool {
	return len(t.BannedPrincipals) == 0 && len(t.SuspendedOrganizations) == 0 && len(t.SuspendedInstances) == 0
}

// missingRelation is undefined_table or invalid_schema_name.
func missingRelation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "3F000")
}

func relationExists(ctx context.Context, db *sqlx.DB, name string) (bool, error) {
	var ok bool
	if err := db.GetContext(ctx, &ok, `SELECT to_regclass($1) IS NOT NULL`, name); err != nil {
		return false, err
	}
	return ok, nil
}

// LoadModerationTargets reads the bans and suspensions in force from the
// platform database. A person matches a ban the way identity matches one
// (services/identity/src/account-bans.ts): by the account on the ban, and
// by an account whose current email is the address on the ban.
func LoadModerationTargets(ctx context.Context, platformDB *sqlx.DB) (ModerationTargets, error) {
	var t ModerationTargets
	// Accounts behind each ban in force, with their external ids.
	accounts := `
		SELECT u.id, u.external_id, lower(u.email) AS email
		  FROM everstack.user_bans b
		  JOIN everstack.users u ON u.id = b.user_id OR lower(u.email) = b.email_lower
		 WHERE b.lifted_at IS NULL`
	principalsQuery := `
		WITH accounts AS (` + accounts + `)
		SELECT id::text FROM accounts
		UNION SELECT external_id FROM accounts`
	exists := map[string]bool{}
	for _, name := range []string{
		"everstack.user_bans", "everstack.organization_suspensions",
		`identity."user"`, "everstack.identity_links",
	} {
		ok, err := relationExists(ctx, platformDB, name)
		if err != nil {
			return t, fmt.Errorf("look up %s: %w", name, err)
		}
		exists[name] = ok
		if !ok && (name == "everstack.user_bans" || name == "everstack.organization_suspensions") {
			t.MissingTables = append(t.MissingTables, name)
		}
	}
	if exists[`identity."user"`] && exists["everstack.identity_links"] {
		principalsQuery = `
		WITH accounts AS (` + accounts + `),
		     emails AS (
		       SELECT email_lower AS email FROM everstack.user_bans WHERE lifted_at IS NULL
		       UNION SELECT email FROM accounts)
		SELECT id::text FROM accounts
		UNION SELECT external_id FROM accounts
		UNION SELECT iu.id FROM identity."user" iu
		       WHERE lower(iu.email) IN (SELECT email FROM emails)
		          OR 'identity:better-auth:' || iu.id IN (SELECT external_id FROM accounts)
		          OR iu.id IN (SELECT l.provider_subject FROM everstack.identity_links l
		                        WHERE l.provider = 'better-auth' AND l.user_id IN (SELECT id FROM accounts))`
	}
	// A table that does not exist (a gateway ahead of the migration) has
	// banned or suspended nobody; every other error is an error, so a
	// half-read never passes for "nobody banned".
	if exists["everstack.user_bans"] {
		var principals []string
		if err := platformDB.SelectContext(ctx, &principals, principalsQuery); err != nil {
			return t, fmt.Errorf("read bans: %w", err)
		}
		t.BannedPrincipals = cleanIDs(principals)
	}
	if exists["everstack.organization_suspensions"] {
		var orgs []string
		if err := platformDB.SelectContext(ctx, &orgs, `
			SELECT organization_id::text FROM everstack.organization_suspensions
			 WHERE lifted_at IS NULL AND organization_id IS NOT NULL`); err != nil {
			return t, fmt.Errorf("read suspensions: %w", err)
		}
		t.SuspendedOrganizations = cleanIDs(orgs)
	}
	if len(t.SuspendedOrganizations) > 0 {
		var instances []string
		if err := platformDB.SelectContext(ctx, &instances, `
			SELECT id::text FROM everstack.managed_instances
			 WHERE organization_id::text = ANY($1::text[])`, pq.Array(t.SuspendedOrganizations)); err != nil {
			return t, fmt.Errorf("read suspended instances: %w", err)
		}
		t.SuspendedInstances = cleanIDs(instances)
	}
	return t, nil
}

// cleanIDs trims ids and drops blanks and duplicates, so a blank can never
// match a key with no user or org. Case is kept: identity user ids are
// case-sensitive, and the sweep matches them in SQL.
func cleanIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// setOf indexes ids lower-cased, as Refused looks them up (tenant and key
// ids are UUIDs that may arrive in either case).
func setOf(ids []string) map[string]struct{} {
	m := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		m[strings.ToLower(id)] = struct{}{}
	}
	return m
}

type moderationState struct {
	tenants  map[string]struct{}
	keys     map[string]struct{}
	users    map[string]struct{}
	loadedAt time.Time
}

// ModerationSnapshot answers Moderated from memory.
type ModerationSnapshot struct {
	platformDB, gatewayDB *sqlx.DB
	state                 atomic.Pointer[moderationState]
	neverLoadedLogged     atomic.Bool
	// lastSummary is the last logged "tenants/keys/users/missing" summary;
	// a change is logged so an empty snapshot caused by a wrong database or
	// a missing migration is visible, not silent.
	lastSummary atomic.Pointer[string]
}

// NewModerationSnapshot reads bans and suspensions from platformDB and the
// ids of banned users' keys from gatewayDB's api_keys (the table key
// authentication reads).
func NewModerationSnapshot(platformDB, gatewayDB *sqlx.DB) *ModerationSnapshot {
	return &ModerationSnapshot{platformDB: platformDB, gatewayDB: gatewayDB}
}

// Refresh reloads the snapshot. On error the previous snapshot stays.
func (m *ModerationSnapshot) Refresh(ctx context.Context) error {
	targets, err := LoadModerationTargets(ctx, m.platformDB)
	if err != nil {
		return err
	}
	var keys []string
	if len(targets.BannedPrincipals) > 0 && m.gatewayDB != nil {
		if err := m.gatewayDB.SelectContext(ctx, &keys, `
			SELECT id::text FROM api_keys WHERE user_id::text = ANY($1::text[])`,
			pq.Array(targets.BannedPrincipals)); err != nil && !missingRelation(err) {
			return fmt.Errorf("read keys of banned users: %w", err)
		}
	}
	tenants := append(append([]string{}, targets.SuspendedOrganizations...), targets.SuspendedInstances...)
	m.state.Store(&moderationState{
		tenants:  setOf(tenants),
		keys:     setOf(cleanIDs(keys)),
		users:    setOf(targets.BannedPrincipals),
		loadedAt: time.Now(),
	})
	m.logIfChanged(targets.MissingTables)
	return nil
}

func (m *ModerationSnapshot) logIfChanged(missing []string) {
	tenants, keys, users := m.Size()
	summary := fmt.Sprintf("%d/%d/%d/%s", tenants, keys, users, strings.Join(missing, ","))
	if prev := m.lastSummary.Load(); prev != nil && *prev == summary {
		return
	}
	m.lastSummary.Store(&summary)
	fields := []interface{}{"refused_tenants", tenants, "refused_keys", keys, "refused_users", users}
	if len(missing) > 0 {
		logger.WithFields(append(fields, "missing_tables", strings.Join(missing, ","))...).
			Warn("tenantlive: moderation tables missing in the platform database; nobody is treated as banned or suspended")
		return
	}
	logger.WithFields(fields...).Info("tenantlive: moderation snapshot changed")
}

// Loaded reports whether a snapshot has ever loaded.
func (m *ModerationSnapshot) Loaded() bool { return m.state.Load() != nil }

// Refused is the check SetModerationCheck installs.
func (m *ModerationSnapshot) Refused(tenantID, keyID, userID string) bool {
	s := m.state.Load()
	if s == nil {
		if m.neverLoadedLogged.CompareAndSwap(false, true) {
			logger.Warn("tenantlive: moderation snapshot not loaded yet; keys of banned users and suspended organisations are not refused until it loads")
		}
		return false
	}
	has := func(set map[string]struct{}, id string) bool {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" {
			return false
		}
		_, ok := set[id]
		return ok
	}
	return has(s.tenants, tenantID) || has(s.keys, keyID) || has(s.users, userID)
}

// Size reports how many tenants, keys and users the snapshot refuses.
func (m *ModerationSnapshot) Size() (tenants, keys, users int) {
	s := m.state.Load()
	if s == nil {
		return 0, 0, 0
	}
	return len(s.tenants), len(s.keys), len(s.users)
}
