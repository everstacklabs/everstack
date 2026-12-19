package scopes

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func newPlacesEnv(t *testing.T) *overviewEnv {
	e := newOverviewEnv(t, false)
	e.svc.EnablePersonal(projects.Instances{e.a: {}, e.b: {}})
	return e
}

func (e *overviewEnv) places(t *testing.T, tenant, person string) (Places, string) {
	t.Helper()
	ctx := e.ownerA
	if tenant == e.b {
		ctx = e.ownerB
	}
	p, err := e.svc.Places(ctx, tenant, person)
	require.NoError(t, err)
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	return p, string(raw)
}

func (e *overviewEnv) stored(table, tenant, person string) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.db.Get(&n, `SELECT count(*) FROM `+table+` WHERE tenant_id=$1 AND platform_user_id=$2`, tenant, person))
	return n
}

func refs(ps []Place) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Kind+"/"+p.ID)
	}
	return out
}

func TestPlacesPinAndRecent(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	project := PlaceRef{Kind: "project", ID: "p-" + x}
	web := PlaceRef{Kind: "app", ID: "o-" + x}
	lone := PlaceRef{Kind: "sandbox", ID: "lone-" + x}
	db := PlaceRef{Kind: "postgres", ID: "svc-" + x}

	empty, raw := e.places(t, e.a, e.person)
	require.Empty(t, empty.Pins)
	require.Empty(t, empty.Recents)
	require.JSONEq(t, `{"pins":[],"recents":[]}`, raw)

	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, project))
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, lone))
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, project), "pinning twice is a no-op")
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, db))
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, web))

	got, _ := e.places(t, e.a, e.person)
	require.Equal(t, []string{"project/p-" + x, "sandbox/lone-" + x}, refs(got.Pins))
	require.Equal(t, []string{"app/o-" + x, "postgres/svc-" + x}, refs(got.Recents), "newest first")
	// Names come from the live tables, never from the request.
	require.Equal(t, "SHOP", got.Pins[0].Name)
	require.Equal(t, &Named{ID: "p-" + x, Slug: "shop", Name: "SHOP"}, got.Pins[0].Project)
	require.Equal(t, "app", got.Pins[0].Mark.Kind, "a project borrows its app's logo")
	require.Equal(t, "lone-"+x, got.Pins[1].Name)
	require.Equal(t, "web", got.Recents[0].Name)

	// Opening again moves it first and evicts nothing.
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, db))
	got, _ = e.places(t, e.a, e.person)
	require.Equal(t, []string{"postgres/svc-" + x, "app/o-" + x}, refs(got.Recents))

	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, e.person, project))
	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, e.person, project), "unpinning twice is the same success")
	got, _ = e.places(t, e.a, e.person)
	require.Equal(t, []string{"sandbox/lone-" + x}, refs(got.Pins))

	// A shape the table cannot hold, a missing thing and another
	// instance's thing get the same answer and write nothing.
	xb := e.b[:4]
	for _, ref := range []PlaceRef{
		{Kind: "agent", ID: "o-" + x}, {Kind: "app", ID: ""}, {Kind: "app", ID: "a/b"}, {Kind: "app", ID: "missing"},
		{Kind: "app", ID: "o-" + xb}, {Kind: "project", ID: "p-" + xb}, {Kind: "sandbox", ID: "lone-" + xb},
		{Kind: "sandbox", ID: "o-" + x}, // the right id under another machine kind
		{Kind: "app", ID: "r-" + x},     // a replica is part of its app, never a place
	} {
		require.ErrorIs(t, e.svc.Pin(e.ownerA, e.a, e.person, ref), ErrNotFound, ref)
		require.ErrorIs(t, e.svc.Recent(e.ownerA, e.a, e.person, ref), ErrNotFound, ref)
	}
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
	require.Equal(t, 2, e.stored("hosting_user_recents", e.a, e.person))

	// Outside the personal set nothing is read or written.
	off := New(e.db, projects.Instances{e.a: {}, e.b: {}}, e.pf.Store)
	off.EnableDeployments(projects.Instances{e.a: {}, e.b: {}}, false)
	_, err := off.Places(e.ownerA, e.a, e.person)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, off.Pin(e.ownerA, e.a, e.person, lone), ErrNotFound)
	require.ErrorIs(t, off.Recent(e.ownerA, e.a, e.person, lone), ErrNotFound)
	require.ErrorIs(t, off.Unpin(e.ownerA, e.a, e.person, lone), ErrNotFound)
}

// Tenant B never lists or writes tenant A's pins, even for the same person
// id, and another person in A starts empty.
func TestPlacesTenantAndPersonIsolation(t *testing.T) {
	e := newPlacesEnv(t)
	x, xb := e.a[:4], e.b[:4]
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "project", ID: "p-" + x}))
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, PlaceRef{Kind: "app", ID: "o-" + x}))

	b, raw := e.places(t, e.b, e.person)
	require.Empty(t, b.Pins)
	require.Empty(t, b.Recents)
	for _, foreign := range []string{"p-" + x, "o-" + x, "SHOP"} {
		require.NotContains(t, raw, foreign)
	}
	// B's caller naming A's ids, and A's caller writing into B.
	require.ErrorIs(t, e.svc.Pin(e.ownerB, e.b, e.person, PlaceRef{Kind: "project", ID: "p-" + x}), ErrNotFound)
	require.ErrorIs(t, e.svc.Recent(e.ownerB, e.b, e.person, PlaceRef{Kind: "app", ID: "o-" + x}), ErrNotFound)
	require.ErrorIs(t, e.svc.Pin(e.ownerA, e.b, e.person, PlaceRef{Kind: "project", ID: "p-" + xb}), ErrNotFound)
	_, err := e.svc.Places(e.ownerA, e.b, e.person)
	require.ErrorIs(t, err, ErrNotFound, "a session of A reads nothing of B")
	// Unpinning from B never touches A's rows.
	require.NoError(t, e.svc.Unpin(e.ownerB, e.b, e.person, PlaceRef{Kind: "project", ID: "p-" + x}))
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
	require.Zero(t, e.stored("hosting_user_pins", e.b, e.person))

	other, _ := e.places(t, e.a, "someone-else")
	require.Empty(t, other.Pins)
	require.Empty(t, other.Recents)
	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, "someone-else", PlaceRef{Kind: "project", ID: "p-" + x}))
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person), "another person never removes mine")

	_, err = e.svc.Places(e.ownerA, e.a, "")
	require.ErrorIs(t, err, ErrNotFound, "no verified person, nothing")
}

// A pin the caller can no longer read is left out of the answer, name
// and all, and kept; one the tenant no longer has is deleted.
func TestPlacesDropUnreadableDeleteGone(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	o := e.overview(e.ownerA)
	site := cardFor(o, "site", "landing")
	require.NotNil(t, site)
	siteRef := PlaceRef{Kind: "site", ID: site.Thing.ID}
	lone := PlaceRef{Kind: "sandbox", ID: "lone-" + x}
	web := PlaceRef{Kind: "app", ID: "o-" + x}
	for _, ref := range []PlaceRef{siteRef, lone, web} {
		require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, ref))
		require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, ref))
	}
	cell := WithBucketCell(e.ownerA, e.cell)
	bucket := PlaceRef{Kind: "bucket", ID: e.bucket}
	require.ErrorIs(t, e.svc.Pin(e.ownerA, e.a, e.person, bucket), ErrNotFound, "no bucket cell, no bucket")
	require.NoError(t, e.svc.Pin(cell, e.a, e.person, bucket))

	// Without sites.read the site is dropped; without the cell, the bucket.
	restricted := producttest.Restrict(t, e.ownerA, "member", "sites.read")
	p, err := e.svc.Places(restricted, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, []string{"sandbox/lone-" + x, "app/o-" + x}, refs(p.Pins))
	raw, _ := json.Marshal(p)
	require.NotContains(t, string(raw), "landing")
	require.NotContains(t, string(raw), site.Thing.ID)
	require.NotContains(t, string(raw), e.bucket)
	require.Equal(t, 4, e.stored("hosting_user_pins", e.a, e.person), "unreadable is not gone: %v",
		e.rows(`SELECT ref_kind||'/'||ref_id FROM hosting_user_pins WHERE tenant_id=$1`, e.a))
	full, err := e.svc.Places(cell, e.a, e.person)
	require.NoError(t, err)
	require.Len(t, full.Pins, 4, "readable again, shown again")

	// A private machine outside any project answers 404 on its own page,
	// so its place is dropped too, without its name.
	e.marker("lone-"+x, e.a)
	p, err = e.svc.Places(cell, e.a, e.person)
	require.NoError(t, err)
	raw, _ = json.Marshal(p)
	require.NotContains(t, string(raw), "lone-"+x)
	require.Equal(t, 4, e.stored("hosting_user_pins", e.a, e.person))
	e.exec(`DELETE FROM sandbox_app_private_machines WHERE sandbox_id=$1`, "lone-"+x)

	// Destroyed: gone from the tenant, so deleted from both lists.
	e.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id=$1`, "lone-"+x)
	p, err = e.svc.Places(cell, e.a, e.person)
	require.NoError(t, err)
	require.NotContains(t, refs(p.Pins), "sandbox/lone-"+x)
	require.NotContains(t, refs(p.Recents), "sandbox/lone-"+x)
	require.Equal(t, 3, e.stored("hosting_user_pins", e.a, e.person))
	require.Equal(t, 2, e.stored("hosting_user_recents", e.a, e.person))

	// A machine pinned as a sandbox that became an app follows it, once.
	e.exec(`INSERT INTO hosting_user_pins(tenant_id,platform_user_id,ref_kind,ref_id,position) VALUES($1,$2,'sandbox',$3,99)`,
		e.a, e.person, "o-"+x)
	p, err = e.svc.Places(cell, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, 1, countOf(refs(p.Pins), "app/o-"+x))
}

func countOf(list []string, want string) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

// Pins cap at 12 and a thirteenth is refused; recents keep the newest 8.
func TestPlacesCaps(t *testing.T) {
	e := newPlacesEnv(t)
	for i := range PinsMax + 2 {
		id := fmt.Sprintf("m-%02d", i)
		e.machine(id, e.a)
		e.exec(`UPDATE sandbox_instances SET name=$1 WHERE id=$1`, id)
		ref := PlaceRef{Kind: "sandbox", ID: id}
		if i < PinsMax {
			require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, ref))
		} else {
			require.ErrorIs(t, e.svc.Pin(e.ownerA, e.a, e.person, ref), ErrPinsFull)
		}
		require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, ref))
	}
	require.Equal(t, PinsMax, e.stored("hosting_user_pins", e.a, e.person))
	require.Equal(t, RecentsMax, e.stored("hosting_user_recents", e.a, e.person))
	p, _ := e.places(t, e.a, e.person)
	require.Len(t, p.Pins, PinsMax)
	require.Equal(t, "sandbox/m-00", refs(p.Pins)[0], "pins keep their order")
	require.Equal(t, "sandbox/m-13", refs(p.Recents)[0])
	require.Equal(t, "sandbox/m-06", refs(p.Recents)[RecentsMax-1])
	// Re-opening one at the cap evicts nothing.
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "m-06"}))
	p, _ = e.places(t, e.a, e.person)
	require.Len(t, p.Recents, RecentsMax)
	require.Equal(t, "sandbox/m-06", refs(p.Recents)[0])
	require.Equal(t, "sandbox/m-07", refs(p.Recents)[RecentsMax-1])
	// Unpinning frees a slot.
	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "m-03"}))
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "m-12"}))
	p, _ = e.places(t, e.a, e.person)
	require.Equal(t, "sandbox/m-12", refs(p.Pins)[PinsMax-1], "a new pin goes last")
}

// Twenty pins at once, each on its own connection, still stop at twelve.
func TestPlacesCapUnderParallelPins(t *testing.T) {
	e := newPlacesEnv(t)
	const n = 20
	for i := range n {
		e.machine(fmt.Sprintf("par-%02d", i), e.a)
	}
	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: fmt.Sprintf("par-%02d", i)})
		}()
	}
	close(start)
	wg.Wait()
	full := 0
	for _, err := range errs {
		if err != nil {
			require.ErrorIs(t, err, ErrPinsFull)
			full++
		}
	}
	require.Equal(t, n-PinsMax, full)
	require.Equal(t, PinsMax, e.stored("hosting_user_pins", e.a, e.person))
	positions := e.rows(`SELECT position::text FROM hosting_user_pins WHERE tenant_id=$1 ORDER BY position`, e.a)
	require.Len(t, positions, PinsMax)
	require.Len(t, slices.Compact(positions), PinsMax, "every pin has its own place in the order")
}

// A machine changes kind as it becomes an app. Pinning and unpinning match
// the machine, not the kind it had when it was pinned.
func TestPlacesUnpinByFamily(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	e.exec(`INSERT INTO hosting_user_pins(tenant_id,platform_user_id,ref_kind,ref_id,position) VALUES($1,$2,'sandbox',$3,0)`,
		e.a, e.person, "o-"+x)
	web := PlaceRef{Kind: "app", ID: "o-" + x}
	p, _ := e.places(t, e.a, e.person)
	require.Equal(t, []string{"app/o-" + x}, refs(p.Pins))

	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, web), "already pinned, under its old kind")
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
	// Another family with the same id is another thing.
	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, e.person, PlaceRef{Kind: "project", ID: web.ID}))
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
	require.NoError(t, e.svc.Unpin(e.ownerA, e.a, e.person, web))
	require.Zero(t, e.stored("hosting_user_pins", e.a, e.person))

	// A recent follows the machine too, and holds one row.
	e.exec(`INSERT INTO hosting_user_recents(tenant_id,platform_user_id,ref_kind,ref_id,opened_at) VALUES($1,$2,'sandbox',$3,now()-interval '1 hour')`,
		e.a, e.person, "o-"+x)
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, web))
	require.Equal(t, []string{"app/o-" + x}, e.rows(`SELECT ref_kind||'/'||ref_id FROM hosting_user_recents WHERE tenant_id=$1`, e.a))
}

// Pins the person cannot see now never fill the cap, and come back whole.
func TestPlacesHiddenPinsLeaveRoom(t *testing.T) {
	e := newPlacesEnv(t)
	pin := func(id string) error { return e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: id}) }
	for i := range PinsMax + 4 {
		e.machine(fmt.Sprintf("h-%02d", i), e.a)
	}
	for i := range PinsMax {
		require.NoError(t, pin(fmt.Sprintf("h-%02d", i)))
	}
	require.ErrorIs(t, pin("h-12"), ErrPinsFull)
	// Three turn private: kept, not served, not counted.
	for i := range 3 {
		e.marker(fmt.Sprintf("h-%02d", i), e.a)
	}
	for i := range 3 {
		require.NoError(t, pin(fmt.Sprintf("h-%02d", PinsMax+i)))
	}
	require.ErrorIs(t, pin("h-15"), ErrPinsFull, "twelve are served again")
	p, raw := e.places(t, e.a, e.person)
	require.Len(t, p.Pins, PinsMax)
	for i := range 3 {
		require.NotContains(t, raw, fmt.Sprintf("h-%02d", i))
	}
	require.Equal(t, PinsMax+3, e.stored("hosting_user_pins", e.a, e.person))
	// Readable again: nothing was lost, and all of them can be unpinned.
	e.exec(`DELETE FROM sandbox_app_private_machines WHERE tenant_id=$1 AND sandbox_id LIKE 'h-%'`, e.a)
	p, _ = e.places(t, e.a, e.person)
	require.Len(t, p.Pins, PinsMax+3)
	require.ErrorIs(t, pin("h-15"), ErrPinsFull)
}

// An access lookup that failed is not an answer about the thing: it is an
// error for that kind alone, whatever the id, and nothing is dropped.
func TestPlacesLookupFailureIsNotGone(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	site := PlaceRef{Kind: "site", ID: cardFor(e.overview(e.ownerA), "site", "landing").Thing.ID}
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, site))
	e.pf.Down.Store(true)
	for _, ref := range []PlaceRef{site, {Kind: "site", ID: "missing"}} {
		for name, write := range map[string]func(PlaceRef) error{
			"pin":    func(r PlaceRef) error { return e.svc.Pin(e.ownerA, e.a, e.person, r) },
			"recent": func(r PlaceRef) error { return e.svc.Recent(e.ownerA, e.a, e.person, r) },
		} {
			err := write(ref)
			require.Error(t, err, "%s %v", name, ref)
			require.NotErrorIs(t, err, ErrNotFound, "%s %v", name, ref)
		}
	}
	p, _ := e.places(t, e.a, e.person)
	require.Empty(t, p.Pins, "only the pin that could not be checked is left out")
	require.Equal(t, []string{"function", "site"}, p.Unchecked)
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
	// Machines do not depend on that lookup.
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "lone-" + x}))
	require.ErrorIs(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "missing"}), ErrNotFound)
	e.pf.Down.Store(false)
	p, _ = e.places(t, e.a, e.person)
	require.Equal(t, []string{"site/" + site.ID, "sandbox/lone-" + x}, refs(p.Pins))

	// Without the right the answer is the uniform one, as before.
	restricted := producttest.Restrict(t, e.ownerA, "member", "sites.read")
	require.ErrorIs(t, e.svc.Pin(restricted, e.a, e.person, site), ErrNotFound)
}

// A thing past the entry's listing limit can be pinned, opened and named.
func TestPlacesPastTheListingLimit(t *testing.T) {
	e := newPlacesEnv(t)
	e.machine("oldest", e.a)
	e.exec(`UPDATE sandbox_instances SET name='oldest',created_at=now()-interval '30 days' WHERE id='oldest'`)
	e.exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,desired_state,workspace_incarnation)
 SELECT 'bulk-'||n,'bulk-'||n,s.tenant_id,s.instance_id,s.backend,s.image,s.lifecycle_state,s.desired_state,'inc-1'
 FROM sandbox_instances s, generate_series(1,520) n WHERE s.id='oldest'`)
	ref := PlaceRef{Kind: "sandbox", ID: "oldest"}
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, ref))
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, ref))
	p, _ := e.places(t, e.a, e.person)
	require.Equal(t, []string{"sandbox/oldest"}, refs(p.Pins))
	require.Equal(t, []string{"sandbox/oldest"}, refs(p.Recents))
	e.marker("oldest", e.a)
	require.ErrorIs(t, e.svc.Pin(e.ownerA, e.a, e.person, ref), ErrNotFound)
	_, raw := e.places(t, e.a, e.person)
	require.NotContains(t, raw, "oldest")
}

// A browser's kept recents go under the server's, in order, and never move
// or evict one the person opened since.
func TestPlacesOlderRecent(t *testing.T) {
	e := newPlacesEnv(t)
	ref := func(i int) PlaceRef { return PlaceRef{Kind: "sandbox", ID: fmt.Sprintf("old-%02d", i)} }
	for i := range RecentsMax + 4 {
		e.machine(ref(i).ID, e.a)
	}
	older := func(i int) { t.Helper(); require.NoError(t, e.svc.OlderRecent(e.ownerA, e.a, e.person, ref(i))) }
	shown := func() []string { p, _ := e.places(t, e.a, e.person); return refs(p.Recents) }
	// Newest first, each goes under the one before it.
	older(0)
	older(1)
	require.Equal(t, []string{"sandbox/old-00", "sandbox/old-01"}, shown())
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, ref(2)))
	older(3)
	older(1) // already listed: stays where it is
	older(2)
	require.Equal(t, []string{"sandbox/old-02", "sandbox/old-00", "sandbox/old-01", "sandbox/old-03"}, shown())
	for i := 4; i < RecentsMax+4; i++ {
		older(i)
	}
	full := shown()
	require.Len(t, full, RecentsMax)
	require.Equal(t, "sandbox/old-02", full[0])
	require.Equal(t, RecentsMax, e.stored("hosting_user_recents", e.a, e.person))
	// The next page opened still goes first.
	require.NoError(t, e.svc.Recent(e.ownerA, e.a, e.person, ref(11)))
	require.Equal(t, "sandbox/old-11", shown()[0])
	// The same one answer for a missing and a foreign thing.
	require.ErrorIs(t, e.svc.OlderRecent(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "missing"}), ErrNotFound)
	require.ErrorIs(t, e.svc.OlderRecent(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "lone-" + e.b[:4]}), ErrNotFound)
	require.ErrorIs(t, e.svc.OlderRecent(e.ownerB, e.b, e.person, ref(0)), ErrNotFound)
}

// A failed bucket check is unknown for buckets, not a missing bucket.
func TestPlacesBucketLookupFailure(t *testing.T) {
	e := newPlacesEnv(t)
	bucket := PlaceRef{Kind: "bucket", ID: e.bucket}
	require.NoError(t, e.svc.Pin(WithBucketCell(e.ownerA, e.cell), e.a, e.person, bucket))
	down := WithBucketUnknown(e.ownerA)
	for _, ref := range []PlaceRef{bucket, {Kind: "bucket", ID: "missing"}} {
		err := e.svc.Pin(down, e.a, e.person, ref)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrNotFound)
	}
	p, err := e.svc.Places(down, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, []string{"bucket"}, p.Unchecked)
	p, raw := e.places(t, e.a, e.person)
	require.Empty(t, p.Pins, "refused is not unknown: dropped, and kept in storage")
	require.NotContains(t, raw, "unchecked")
	require.Equal(t, 1, e.stored("hosting_user_pins", e.a, e.person))
}

// One pin whose access check keeps failing, as a drained bucket's does,
// never takes the rest of the list with it. It is left out without its name
// or id, its row stays, and the answer says which kinds were not checked.
func TestPlacesUncheckedPinLeavesTheRest(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	up, down := WithBucketCell(e.ownerA, e.cell), WithBucketUnknown(e.ownerA)
	project := PlaceRef{Kind: "project", ID: "p-" + x}
	bucket := PlaceRef{Kind: "bucket", ID: e.bucket}
	lone := PlaceRef{Kind: "sandbox", ID: "lone-" + x}
	web := PlaceRef{Kind: "app", ID: "o-" + x}
	for _, ref := range []PlaceRef{project, bucket, lone, web} {
		require.NoError(t, e.svc.Pin(up, e.a, e.person, ref))
		require.NoError(t, e.svc.Recent(up, e.a, e.person, ref))
	}
	whole, err := e.svc.Places(up, e.a, e.person)
	require.NoError(t, err)
	require.Len(t, whole.Pins, 4)
	require.Empty(t, whole.Unchecked)
	var name string
	for _, p := range whole.Pins {
		if p.Kind == "bucket" {
			name = p.Name
		}
	}
	require.NotEmpty(t, name)

	// A machine that is really gone is still cleaned up meanwhile.
	e.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id=$1`, lone.ID)
	for range 3 {
		p, err := e.svc.Places(down, e.a, e.person)
		require.NoError(t, err)
		require.Equal(t, []string{"project/p-" + x, "app/o-" + x}, refs(p.Pins))
		require.Equal(t, []string{"app/o-" + x, "project/p-" + x}, refs(p.Recents))
		require.Equal(t, []string{"bucket"}, p.Unchecked)
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		require.Contains(t, string(raw), `"unchecked":["bucket"]`)
		require.NotContains(t, string(raw), e.bucket)
		require.NotContains(t, string(raw), `"`+name+`"`)
	}
	require.Equal(t, 3, e.stored("hosting_user_pins", e.a, e.person))
	require.Equal(t, 3, e.stored("hosting_user_recents", e.a, e.person))
	// The writes still say that the check failed, never that it is gone.
	for _, write := range []func(PlaceRef) error{
		func(r PlaceRef) error { return e.svc.Pin(down, e.a, e.person, r) },
		func(r PlaceRef) error { return e.svc.Recent(down, e.a, e.person, r) },
		func(r PlaceRef) error { return e.svc.OlderRecent(down, e.a, e.person, r) },
	} {
		require.ErrorIs(t, write(bucket), errPlacesUnknown)
	}
	back, err := e.svc.Places(up, e.a, e.person)
	require.NoError(t, err)
	require.Equal(t, []string{"project/p-" + x, "bucket/" + e.bucket, "app/o-" + x}, refs(back.Pins), "back in its place")
}

// Where the project and thing pages are on, a placed thing carries its
// project and environment, which its own page's address needs. Off, the
// answer names nothing the old address does not use.
func TestPlacesCarryPlacementOnlyWithPages(t *testing.T) {
	e := newPlacesEnv(t)
	x := e.a[:4]
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "app", ID: "o-" + x}))
	require.NoError(t, e.svc.Pin(e.ownerA, e.a, e.person, PlaceRef{Kind: "sandbox", ID: "lone-" + x}))
	off, _ := e.places(t, e.a, e.person)
	for _, p := range off.Pins {
		require.Nil(t, p.Project)
		require.Empty(t, p.EnvironmentID)
	}
	e.svc.EnablePages(projects.Instances{e.a: {}})
	on, _ := e.places(t, e.a, e.person)
	require.Equal(t, &Named{ID: "p-" + x, Slug: "shop", Name: "SHOP"}, on.Pins[0].Project)
	require.Equal(t, "prod-"+x, on.Pins[0].EnvironmentID)
	require.Nil(t, on.Pins[1].Project, "a loose machine is in no project")
	require.Empty(t, on.Pins[1].EnvironmentID)
}
