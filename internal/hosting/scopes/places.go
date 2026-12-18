package scopes

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Pinned and Recent for one person (plan 4.4). Rows hold references only;
// every read resolves them again with the caller's own access, so a name
// is never served to someone who cannot read the thing today.
const (
	PinsMax    = 12
	RecentsMax = 8
)

// ErrPinsFull refuses a pin past PinsMax. Nothing is evicted to make room.
var ErrPinsFull = errors.New("pins are full")

// placeKinds are the kinds a pin or a recent may name, as the table's CHECK.
var placeKinds = []string{"project", "app", "worker", "sandbox", "postgres", "redis", "function", "site", "bucket"}

// family groups kinds that share one id space. A machine changes kind as it
// becomes an app or a worker, and a reference follows it.
func family(kind string) string {
	switch kind {
	case "app", "worker", "sandbox":
		return "machine"
	case "postgres", "redis":
		return "service"
	}
	return kind
}

// PlaceRef names one pinned or recent thing.
type PlaceRef struct {
	Kind string `db:"ref_kind"`
	ID   string `db:"ref_id"`
}

// ValidPlaceRef is the shape check for a reference from a request path.
func ValidPlaceRef(ref PlaceRef) bool {
	if !slices.Contains(placeKinds, ref.Kind) || ref.ID == "" || len(ref.ID) > 255 {
		return false
	}
	return !strings.ContainsFunc(ref.ID, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '/'
	})
}

// PlaceMark is the logo a place draws: a project borrows one app's.
type PlaceMark struct {
	Kind      string `json:"kind"`
	Image     string `json:"image,omitempty"`
	Framework string `json:"framework,omitempty"`
}

// Place is one resolved reference. Project is set for a project place so
// the console can link to it by slug.
type Place struct {
	Kind    string     `json:"kind"`
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Project *Named     `json:"project,omitempty"`
	Mark    *PlaceMark `json:"mark,omitempty"`
}

type Places struct {
	Pins    []Place `json:"pins"`
	Recents []Place `json:"recents"`
}

// PersonalFor is the Deployments personal-state set: inside the nav set.
func (s *Service) PersonalFor(tenant string) bool {
	return s.DeploymentsFor(tenant) && s.personal.Contains(tenant)
}

// EnablePersonal installs the personal-state set. Set once before serving.
func (s *Service) EnablePersonal(instances projects.Instances) {
	s.personal = maps.Clone(instances)
}

// catalog is what one caller may read now, keyed by family and id, and the
// families whose listing is complete for this caller: a reference missing
// from a complete family no longer exists in the tenant.
type catalog struct {
	places   map[string]Place
	complete map[string]bool
	// hidden exist in the tenant but are not served to this caller.
	hidden map[string]bool
}

func catalogKey(kind, id string) string { return family(kind) + "/" + id }

func (c catalog) find(ref PlaceRef) (Place, bool) {
	p, ok := c.places[catalogKey(ref.Kind, ref.ID)]
	return p, ok
}

// catalogFor reads the caller's things through the entry's own read (per
// kind access, bucket cell, private machines) and the named projects.
func (s *Service) catalogFor(ctx context.Context, q sqlx.QueryerContext, tenant, person string, projectIDs []string) (catalog, error) {
	if !s.PersonalFor(tenant) {
		return catalog{}, ErrNotFound
	}
	r, err := s.read(ctx, tenant, person, projects.FactsCount, true)
	if err != nil {
		return catalog{}, err
	}
	c := catalog{places: map[string]Place{}, complete: map[string]bool{"project": true}, hidden: map[string]bool{}}
	if !r.things.Truncated {
		for _, kind := range r.kinds {
			// A bucket outside the caller's cell exists but is not listed.
			if kind != "bucket" && kind != "agent" {
				c.complete[family(kind)] = true
			}
		}
	}
	byProject := map[string][]projects.Thing{}
	for _, t := range r.things.Items {
		if !slices.Contains(r.kinds, t.Kind) {
			continue
		}
		if t.ProjectID != "" {
			byProject[t.ProjectID] = append(byProject[t.ProjectID], t)
		}
		// A private machine's own page answers 404 to this caller.
		if r.private[t.ID] {
			c.hidden[catalogKey(t.Kind, t.ID)] = true
			continue
		}
		c.places[catalogKey(t.Kind, t.ID)] = Place{Kind: t.Kind, ID: t.ID, Name: t.Name,
			Mark: &PlaceMark{Kind: t.Kind, Image: t.Image, Framework: t.Framework}}
	}
	if len(projectIDs) == 0 {
		return c, nil
	}
	var named []Named
	if err := sqlx.SelectContext(ctx, q, &named, `SELECT id,slug,name,'' AS kind FROM hosting_projects
 WHERE tenant_id=$1 AND id=ANY($2::text[])`, tenant, pq.Array(projectIDs)); err != nil {
		return catalog{}, err
	}
	for _, p := range named {
		project := p
		place := Place{Kind: "project", ID: p.ID, Name: p.Name, Project: &project}
		if things := byProject[p.ID]; len(things) > 0 {
			place.Mark = projectMark(things)
		}
		c.places[catalogKey("project", p.ID)] = place
	}
	return c, nil
}

// projectMark picks the logo by id, so it stays put as cards reorder: the
// first app or worker, else the first thing.
func projectMark(things []projects.Thing) *PlaceMark {
	sorted := slices.SortedFunc(slices.Values(things), func(a, b projects.Thing) int { return strings.Compare(a.ID, b.ID) })
	pick := sorted[0]
	for _, t := range sorted {
		if t.Kind == "app" || t.Kind == "worker" {
			pick = t
			break
		}
	}
	return &PlaceMark{Kind: pick.Kind, Image: pick.Image, Framework: pick.Framework}
}

// placesLock serializes one person's writes, so the caps hold under races.
const placesLock = `SELECT pg_advisory_xact_lock(hashtextextended('hosting-places/'||$1||'/'||$2,0))`

// Places serves one person's Pinned and Recent. A reference the caller
// cannot read now is left out; one that no longer exists in the tenant is
// deleted. The person is the verified platform user id, never request data.
func (s *Service) Places(ctx context.Context, tenant, person string) (Places, error) {
	if !s.PersonalFor(tenant) || person == "" {
		return Places{}, ErrNotFound
	}
	var pins, recents []PlaceRef
	if err := s.db.SelectContext(ctx, &pins, `SELECT ref_kind,ref_id FROM hosting_user_pins
 WHERE tenant_id=$1 AND platform_user_id=$2 ORDER BY position,created_at,ref_kind,ref_id LIMIT $3`, tenant, person, PinsMax); err != nil {
		return Places{}, err
	}
	if err := s.db.SelectContext(ctx, &recents, `SELECT ref_kind,ref_id FROM hosting_user_recents
 WHERE tenant_id=$1 AND platform_user_id=$2 ORDER BY opened_at DESC,ref_kind,ref_id LIMIT $3`, tenant, person, RecentsMax); err != nil {
		return Places{}, err
	}
	var projectIDs []string
	for _, ref := range slices.Concat(pins, recents) {
		if ref.Kind == "project" {
			projectIDs = append(projectIDs, ref.ID)
		}
	}
	c, err := s.catalogFor(ctx, s.db, tenant, person, projectIDs)
	if err != nil {
		return Places{}, err
	}
	out := Places{Pins: []Place{}, Recents: []Place{}}
	var gone []PlaceRef
	resolve := func(refs []PlaceRef, into *[]Place) {
		seen := map[string]bool{}
		for _, ref := range refs {
			if p, ok := c.find(ref); ok {
				// Two references to one machine (pinned as a sandbox, now an
				// app) show once, under its current kind.
				if key := catalogKey(p.Kind, p.ID); !seen[key] {
					seen[key] = true
					*into = append(*into, p)
				}
			} else if c.complete[family(ref.Kind)] && !c.hidden[catalogKey(ref.Kind, ref.ID)] {
				gone = append(gone, ref)
			}
		}
	}
	resolve(pins, &out.Pins)
	resolve(recents, &out.Recents)
	if len(gone) > 0 {
		kinds, ids := make([]string, len(gone)), make([]string, len(gone))
		for i, ref := range gone {
			kinds[i], ids[i] = ref.Kind, ref.ID
		}
		// Only this person's own rows, and only references the tenant no
		// longer has. A failure here leaves them for the next read.
		for _, table := range []string{"hosting_user_pins", "hosting_user_recents"} {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE tenant_id=$1 AND platform_user_id=$2
 AND (ref_kind,ref_id) IN (SELECT * FROM unnest($3::text[],$4::text[]))`, tenant, person, pq.Array(kinds), pq.Array(ids))
		}
	}
	return out, nil
}

// readablePlace answers ErrNotFound unless the caller may read ref now:
// a missing, foreign and unreadable reference are the same answer.
func (s *Service) readablePlace(ctx context.Context, tenant, person string, ref PlaceRef) error {
	if !s.PersonalFor(tenant) || person == "" || !ValidPlaceRef(ref) {
		return ErrNotFound
	}
	var ids []string
	if ref.Kind == "project" {
		ids = []string{ref.ID}
	}
	c, err := s.catalogFor(ctx, s.db, tenant, person, ids)
	if err != nil {
		return err
	}
	if p, ok := c.find(ref); !ok || p.Kind != ref.Kind {
		return ErrNotFound
	}
	return nil
}

// Pin adds ref at the end of the person's pins. Pinning twice is a no-op;
// a pin past PinsMax is refused with ErrPinsFull rather than evicting one
// the person chose.
func (s *Service) Pin(ctx context.Context, tenant, person string, ref PlaceRef) error {
	if err := s.readablePlace(ctx, tenant, person, ref); err != nil {
		return err
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, placesLock, tenant, person); err != nil {
		return err
	}
	// The lock holds the cap: count, then add at the end.
	var pinned bool
	var count int
	err = tx.QueryRowxContext(ctx, `SELECT count(*),COALESCE(bool_or(ref_kind=$3 AND ref_id=$4),false)
 FROM hosting_user_pins WHERE tenant_id=$1 AND platform_user_id=$2`, tenant, person, ref.Kind, ref.ID).Scan(&count, &pinned)
	if err != nil || pinned {
		return err
	}
	if count >= PinsMax {
		return ErrPinsFull
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO hosting_user_pins (tenant_id,platform_user_id,ref_kind,ref_id,position)
 SELECT $1,$2,$3,$4,COALESCE(max(position)+1,0) FROM hosting_user_pins WHERE tenant_id=$1 AND platform_user_id=$2`,
		tenant, person, ref.Kind, ref.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Unpin removes ref from the person's pins. A reference that is not pinned
// is the same success, so the answer says nothing about the tenant.
func (s *Service) Unpin(ctx context.Context, tenant, person string, ref PlaceRef) error {
	if !s.PersonalFor(tenant) || person == "" || !ValidPlaceRef(ref) {
		return ErrNotFound
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM hosting_user_pins
 WHERE tenant_id=$1 AND platform_user_id=$2 AND ref_kind=$3 AND ref_id=$4`, tenant, person, ref.Kind, ref.ID)
	return err
}

// Recent puts ref first in the person's recents and keeps the newest
// RecentsMax, in one statement. Opening a recent again evicts nothing.
func (s *Service) Recent(ctx context.Context, tenant, person string, ref PlaceRef) error {
	if err := s.readablePlace(ctx, tenant, person, ref); err != nil {
		return err
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, placesLock, tenant, person); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `WITH up AS (
 INSERT INTO hosting_user_recents AS r (tenant_id,platform_user_id,ref_kind,ref_id,opened_at)
 VALUES ($1,$2,$3,$4,statement_timestamp())
 ON CONFLICT (tenant_id,platform_user_id,ref_kind,ref_id) DO UPDATE SET opened_at=GREATEST(r.opened_at,statement_timestamp())
), keep AS (
 SELECT ref_kind,ref_id FROM (
  SELECT ref_kind,ref_id,opened_at FROM hosting_user_recents
   WHERE tenant_id=$1 AND platform_user_id=$2 AND NOT (ref_kind=$3 AND ref_id=$4)
  UNION ALL SELECT $3,$4,statement_timestamp()
 ) x ORDER BY opened_at DESC,ref_kind,ref_id LIMIT $5
)
DELETE FROM hosting_user_recents d WHERE d.tenant_id=$1 AND d.platform_user_id=$2
 AND (d.ref_kind,d.ref_id) NOT IN (SELECT ref_kind,ref_id FROM keep)`, tenant, person, ref.Kind, ref.ID, RecentsMax)
	if err != nil {
		return err
	}
	return tx.Commit()
}
