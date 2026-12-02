package issues

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// DisplayResolver names people in the timeline: user id to the email (or,
// without one, the name) shown for them. It only resolves members of the
// tenant's workspace, so a user id from another organization resolves to
// nothing.
type DisplayResolver interface {
	Displays(ctx context.Context, tenantID string, userIDs []string) (map[string]string, error)
}

// Resolver cache lifetimes: a name change shows within a few minutes; a
// miss (removed member, unknown id) is retried sooner.
const (
	displayTTL      = 5 * time.Minute
	displayMissTTL  = time.Minute
	displayCacheMax = 4096
)

type displayEntry struct {
	display string
	until   time.Time
}

type orgsEntry struct {
	orgs  []string
	until time.Time
}

// PGDisplayResolver reads displays from the platform database:
// <schema>.users joined to <schema>.organization_members. The workspace is
// the tenant id itself (self-hosted, where the tenant is the organization)
// or, on managed gateways, the organization that owns the instance
// (<schema>.tenant_config). Results are cached in process.
type PGDisplayResolver struct {
	db     *sqlx.DB
	schema string
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]displayEntry
	orgs    map[string]orgsEntry
}

// NewPGDisplayResolver resolves against the everstack schema of db, the
// database the console session check uses.
func NewPGDisplayResolver(db *sqlx.DB) *PGDisplayResolver {
	return newPGDisplayResolver(db, "everstack")
}

func newPGDisplayResolver(db *sqlx.DB, schema string) *PGDisplayResolver {
	return &PGDisplayResolver{db: db, schema: schema, now: time.Now,
		entries: map[string]displayEntry{}, orgs: map[string]orgsEntry{}}
}

func displayKey(tenantID, userID string) string { return tenantID + "\x00" + userID }

// Displays returns the display for each user id that is a member of the
// tenant's workspace; others are absent from the map.
func (r *PGDisplayResolver) Displays(ctx context.Context, tenantID string, userIDs []string) (map[string]string, error) {
	out := map[string]string{}
	if tenantID == "" || r == nil || r.db == nil {
		return out, nil
	}
	now := r.now()
	var misses []string
	seen := map[string]bool{}
	r.mu.Lock()
	for _, id := range userIDs {
		if id == "" || id == "system" || seen[id] {
			continue
		}
		seen[id] = true
		if e, ok := r.entries[displayKey(tenantID, id)]; ok && now.Before(e.until) {
			if e.display != "" {
				out[id] = e.display
			}
			continue
		}
		misses = append(misses, id)
	}
	r.mu.Unlock()
	if len(misses) == 0 {
		return out, nil
	}
	orgs := r.orgsFor(ctx, tenantID, now)
	var rows []struct {
		ID      string `db:"id"`
		Display string `db:"display"`
	}
	err := r.db.SelectContext(ctx, &rows, `
		SELECT u.id::text AS id,
		       COALESCE(NULLIF(btrim(u.email), ''), NULLIF(btrim(u.name), ''), '') AS display
		FROM `+r.schema+`.users u
		WHERE u.id::text = ANY($1::text[])
		  AND EXISTS (
		      SELECT 1 FROM `+r.schema+`.organization_members om
		      WHERE om.user_id = u.id AND om.organization_id::text = ANY($2::text[]))`,
		pq.Array(misses), pq.Array(orgs))
	if err != nil {
		return out, err
	}
	found := map[string]string{}
	for _, row := range rows {
		found[row.ID] = SanitizeDisplay(row.Display)
	}
	r.mu.Lock()
	if len(r.entries) > displayCacheMax {
		r.entries = map[string]displayEntry{}
	}
	for _, id := range misses {
		d := found[id]
		ttl := displayTTL
		if d == "" {
			ttl = displayMissTTL
		}
		r.entries[displayKey(tenantID, id)] = displayEntry{display: d, until: now.Add(ttl)}
		if d != "" {
			out[id] = d
		}
	}
	r.mu.Unlock()
	return out, nil
}

// orgsFor is the tenant's workspace: the tenant id, plus the organization
// owning it when the tenant is a managed instance. The tenant_config lookup
// is best effort: self-hosted databases have no such table.
func (r *PGDisplayResolver) orgsFor(ctx context.Context, tenantID string, now time.Time) []string {
	r.mu.Lock()
	if e, ok := r.orgs[tenantID]; ok && now.Before(e.until) {
		r.mu.Unlock()
		return e.orgs
	}
	r.mu.Unlock()
	orgs := []string{tenantID}
	var owners []string
	if err := r.db.SelectContext(ctx, &owners,
		`SELECT organization_id::text FROM `+r.schema+`.tenant_config WHERE instance_id::text = $1`, tenantID); err == nil {
		for _, o := range owners {
			if o = strings.TrimSpace(o); o != "" && o != tenantID {
				orgs = append(orgs, o)
			}
		}
	}
	r.mu.Lock()
	if len(r.orgs) > displayCacheMax {
		r.orgs = map[string]orgsEntry{}
	}
	r.orgs[tenantID] = orgsEntry{orgs: orgs, until: now.Add(displayTTL)}
	r.mu.Unlock()
	return orgs
}
