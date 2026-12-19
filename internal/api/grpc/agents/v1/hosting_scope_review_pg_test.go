package v1

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory/logtest"
	"github.com/stretchr/testify/require"
)

// scopeStreamRun is one stream served in the background until stop.
type scopeStreamRun struct {
	w      *httptest.ResponseRecorder
	done   chan struct{}
	cancel context.CancelFunc
}

func (s *scopeHTTP) startStream(t *testing.T, ctx context.Context, body string) *scopeStreamRun {
	t.Helper()
	run, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(valueCtx{run, ctx}, http.MethodPost, scopeLogsStreamPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() { defer close(done); s.router.ServeHTTP(w, r) }()
	return &scopeStreamRun{w: w, done: done, cancel: cancel}
}

// stop cancels the stream, waits for its handler and returns its body.
func (r *scopeStreamRun) stop() string {
	r.cancel()
	<-r.done
	return r.w.Body.String()
}

// signedBefore signs a page token with the gateway's own key for the view
// the handler will decide, as a token the gateway issued earlier would be.
func (s *scopeHTTP) signedBefore(t *testing.T, ctx context.Context, req scopeReadRequest, from, anchor time.Time, days int, tok scopeToken) string {
	t.Helper()
	v, err := s.server.scopeLogVisible(ctx, nil, s.a, s.server.hostingScopes, req, from, anchor, false, scopes.MaxWindows, days)
	require.NoError(t, err)
	tok.Anchor, tok.From = anchor.UnixNano(), from.UnixNano()
	return encodeScopeToken(s.server.scopeState(), s.a, v.fence, req, "before", tok)
}

// Security L1: every list is floored at now minus the caller's retention,
// whatever its token says, and only tokens this gateway signed are honored.
func TestHostingScopeLogsRetentionFloor(t *testing.T) {
	s := newScopeHTTP(t)
	_, err := s.pf.Store.DB.Exec(`UPDATE hosting_placement_intervals SET valid_from=valid_from-interval '5 days'`)
	require.NoError(t, err)
	now := time.Now().UTC()
	backend := "backend-" + s.a[:8]
	s.lines(t,
		logtest.Line{Tenant: backend, Sandbox: s.webID, TS: now.Add(-48 * time.Hour), Expires: now.Add(240 * time.Hour), Text: "two days old"},
		logtest.Line{Tenant: backend, Sandbox: s.webID, TS: now.Add(-72 * time.Hour), Expires: now.Add(240 * time.Hour), Text: "three days old"},
		logtest.Line{Tenant: backend, Sandbox: s.webID, TS: now.Add(-time.Hour), Text: "recent"})
	req := scopeReadRequest{Project: "shop"}
	anchor := now.Add(-36 * time.Hour) // before the one-day window
	from := now.Add(-5 * 24 * time.Hour)
	cursor := scopeToken{At: anchor.UnixNano(), M: s.webID, B: "zzzz"}
	page := func(days int, token string, want int) []string {
		s.days.Store(int32(days))
		body := s.post(t, s.owner, scopeLogsListPath, `{"project":"shop","before":"`+token+`"}`, want)
		if want != http.StatusOK {
			return nil
		}
		return texts(t, body)
	}
	// The same token shape reads the old lines while retention allows them,
	// so the floor below is what keeps them out.
	require.Equal(t, []string{"two days old", "three days old"}, page(7, s.signedBefore(t, s.owner, req, from, anchor, 7, cursor), http.StatusOK))
	require.Empty(t, page(1, s.signedBefore(t, s.owner, req, from, anchor, 1, cursor), http.StatusOK),
		"nothing older than now minus one day, though the token is anchored 36 hours ago")
	// Three days of retention: the two-day line, not the three-day one.
	require.Equal(t, []string{"two days old"}, page(3, s.signedBefore(t, s.owner, req, from, anchor, 3, cursor), http.StatusOK))

	// A token signed with any other key, or unsigned, is refused.
	s.days.Store(7)
	v, err := s.server.scopeLogVisible(s.owner, nil, s.a, s.server.hostingScopes, req, from, anchor, false, scopes.MaxWindows, 7)
	require.NoError(t, err)
	tok := cursor
	tok.Anchor, tok.From = anchor.UnixNano(), from.UnixNano()
	page(7, encodeScopeToken(newScopeReadState(), s.a, v.fence, req, "before", tok), http.StatusConflict)
	tok.Digest = "AAAA"
	raw, err := json.Marshal(tok)
	require.NoError(t, err)
	page(7, base64.RawURLEncoding.EncodeToString(raw), http.StatusConflict)
	// A resume token is not a page token.
	var first scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &first))
	require.NotEmpty(t, first.Resume)
	page(7, first.Resume, http.StatusBadRequest)
}

// Item 8: a member closing after page one does not refuse page two, whose
// lines did not change; a private marker added between pages refuses it
// rather than leak or silently drop lines.
func TestHostingScopeLogsPagingChurn(t *testing.T) {
	s := newScopeHTTP(t)
	now := time.Now().UTC()
	var batch []logtest.Line
	for i := 0; i < loghistory.ScopePageLimit+20; i++ {
		batch = append(batch, logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: now.Add(-time.Duration(i+1) * time.Second),
			Text: "paged", Block: "b", Seq: uint32(i)})
	}
	s.lines(t, batch...)
	list := func(ctx context.Context, before string, want int) scopePageJSON {
		var page scopePageJSON
		body := `{"project":"shop"}`
		if before != "" {
			body = `{"project":"shop","before":"` + before + `"}`
		}
		got := s.post(t, ctx, scopeLogsListPath, body, want)
		if want == http.StatusOK {
			require.NoError(t, json.Unmarshal([]byte(got), &page))
		}
		return page
	}
	first := list(s.owner, "", http.StatusOK)
	require.Len(t, first.Rows, loghistory.ScopePageLimit)
	_, err := s.pf.Store.DB.Exec(`DELETE FROM hosting_placements WHERE sandbox_id=$1`, s.webID)
	require.NoError(t, err)
	var open bool
	require.NoError(t, s.pf.Store.DB.Get(&open, `SELECT bool_or(valid_until IS NULL) FROM hosting_placement_intervals WHERE sandbox_id=$1`, s.webID))
	require.False(t, open, "the member closed")
	second := list(s.owner, first.Before, http.StatusOK)
	require.Len(t, second.Rows, 20)

	viewer := s.viewer(t)
	first = list(viewer, "", http.StatusOK)
	require.Len(t, first.Rows, loghistory.ScopePageLimit)
	_, err = s.pf.Store.DB.Exec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id) VALUES($1,'inc-1',$2)`, s.webID, s.a)
	require.NoError(t, err)
	list(viewer, first.Before, http.StatusConflict)
	require.Empty(t, texts(t, s.post(t, viewer, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)))
}

// Item 11: only page one of the default window carries a resume token, and
// the stream accepts it; a custom window carries none.
func TestHostingScopeLogsResumeOnlyDefaultWindow(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	now := time.Now().UTC()
	var custom, def scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath,
		`{"project":"shop","from":"`+now.Add(-3*time.Hour).Format(time.RFC3339Nano)+`","to":"`+now.Add(-time.Minute).Format(time.RFC3339Nano)+`"}`,
		http.StatusOK)), &custom))
	require.Empty(t, custom.Resume)
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop","from":"`+now.Add(-3*time.Hour).Format(time.RFC3339Nano)+`"}`,
		http.StatusOK)), &custom))
	require.Empty(t, custom.Resume)
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &def))
	require.NotEmpty(t, def.Resume)
	run := s.startStream(t, s.owner, `{"project":"shop","resume":"`+def.Resume+`"}`)
	time.Sleep(1500 * time.Millisecond)
	got := run.stop()
	require.Contains(t, got, "event: checkpoint\n", got)
	require.NotContains(t, got, "event: gap", got)
}

// Item 4: a poll with more than a page of new lines streams them all, in
// order of ingestion, instead of ending with gap.
func TestHostingScopeLogsStreamBusy(t *testing.T) {
	s := newScopeHTTP(t)
	run := s.startStream(t, s.owner, `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	now := time.Now().UTC()
	const n = 3*loghistory.ScopePageLimit + 37
	var batch []logtest.Line
	for i := 0; i < n; i++ {
		batch = append(batch, logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: now, Ingested: now,
			Text: fmt.Sprintf("busy %d", i), Block: "busy", Seq: uint32(i)})
	}
	s.lines(t, batch...)
	time.Sleep(7 * time.Second)
	got := run.stop()
	require.NotContains(t, got, "event: gap", "%.300s", got)
	require.Equal(t, n, strings.Count(got, "event: line\n"))
	for _, i := range []int{0, loghistory.ScopePageLimit, n - 1} {
		require.Contains(t, got, fmt.Sprintf(`"busy %d"`, i))
	}

	// More new lines in one poll than a stream carries ends with gap.
	old := scopeStreamMaxFresh
	scopeStreamMaxFresh = 100
	defer func() { scopeStreamMaxFresh = old }()
	run = s.startStream(t, s.owner, `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	now = time.Now().UTC()
	batch = batch[:0]
	for i := 0; i < 150; i++ {
		batch = append(batch, logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: now, Ingested: now,
			Text: fmt.Sprintf("flood %d", i), Block: "flood", Seq: uint32(i)})
	}
	s.lines(t, batch...)
	time.Sleep(5 * time.Second)
	got = run.stop()
	require.True(t, strings.HasSuffix(got, "event: gap\ndata: {\"reason\":\"resync\"}\n\n"), "%.300s", got)
	require.NotContains(t, got, "flood")
}

// Security item 3: open streams are bounded per user and per tenant, with a
// clear 429; a closed stream frees its slot; other tenants are unaffected.
func TestHostingScopeLogsStreamCaps(t *testing.T) {
	s := newScopeHTTP(t)
	user, tenant := scopeStreamsPerUser, scopeStreamsPerTenant
	defer func() { scopeStreamsPerUser, scopeStreamsPerTenant = user, tenant }()
	scopeStreamsPerUser, scopeStreamsPerTenant = 2, 10
	running := func(r *scopeStreamRun) {
		t.Helper()
		got := r.stop()
		require.Contains(t, got, "event: checkpoint\n", got)
	}
	// A refusal answers at once; a stream that was let through ends after
	// five seconds with 200 and fails the check.
	refused := func(ctx context.Context, want int) string {
		t.Helper()
		run, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return s.post(t, valueCtx{run, ctx}, scopeLogsStreamPath, `{"project":"shop"}`, want)
	}
	one := s.startStream(t, s.owner, `{"project":"shop"}`)
	two := s.startStream(t, s.owner, `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	got := refused(s.owner, http.StatusTooManyRequests)
	require.JSONEq(t, `{"code":"too_many_streams","error":"`+scopeStreamsMessage+`"}`, got)
	// A refused caller takes no slot: the reader check runs first.
	s.blocked.Store(true)
	refused(s.owner, http.StatusForbidden)
	s.blocked.Store(false)
	running(one)
	three := s.startStream(t, s.owner, `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	refused(s.owner, http.StatusTooManyRequests)
	running(two)
	running(three)

	// Per tenant: one open stream fills instance a; instance b still streams.
	scopeStreamsPerUser, scopeStreamsPerTenant = 10, 1
	four := s.startStream(t, s.owner, `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	refused(s.owner, http.StatusTooManyRequests)
	other := s.startStream(t, s.login(s.pf.Login(t, s.b)), `{"project":"shop"}`)
	time.Sleep(1500 * time.Millisecond)
	running(other)
	running(four)
	st := s.server.scopeState()
	st.mu.Lock()
	defer st.mu.Unlock()
	require.Empty(t, st.byUser, "every slot was released")
	require.Empty(t, st.byTenant)
}

// A reader with no free history slot is busy, not over the stream limit:
// the list, the count and the stream all say so by code, and a refused
// stream keeps no stream slot.
func TestHostingScopeLogsHistoryBusy(t *testing.T) {
	s := newScopeHTTP(t)
	h := s.server.sandboxLogHistory
	for range maxHistoryQueriesPerTenant {
		require.True(t, h.acquire(t.Context(), s.a))
	}
	for _, path := range []string{scopeLogsListPath, scopeLogsCountPath, scopeLogsStreamPath} {
		require.JSONEq(t, `{"code":"history_busy","error":"History busy."}`,
			s.post(t, s.owner, path, `{"project":"shop"}`, http.StatusTooManyRequests), path)
	}
	for range maxHistoryQueriesPerTenant {
		h.release(s.a)
	}
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)
	st := s.server.scopeState()
	st.mu.Lock()
	defer st.mu.Unlock()
	require.Empty(t, st.byUser)
}

// The count cache keeps a trail for a minute per caller view: the owner's
// cached trail is never another caller's, another tenant's, or served past
// a retention refusal or a revoked session.
func TestHostingScopeLogsCountCache(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	count := func(ctx context.Context, body string, want int) map[string]uint64 {
		got := s.post(t, ctx, scopeLogsCountPath, body, want)
		if want != http.StatusOK {
			return nil
		}
		var c countsJSON
		require.NoError(t, json.Unmarshal([]byte(got), &c))
		out := map[string]uint64{}
		for _, row := range c.Counts {
			require.NotNil(t, row.Count, row.Level)
			out[row.Level] = *row.Count
		}
		return out
	}
	web := `{"project":"shop",` + s.resource(s.web) + `}`
	owner := map[string]uint64{"resource": 3, "environment": 4, "project": 4, "instance": 4}
	require.Equal(t, owner, count(s.owner, web, http.StatusOK))
	s.lines(t, logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: time.Now().UTC().Add(-time.Minute), Text: "late web line"})
	require.Equal(t, owner, count(s.owner, web, http.StatusOK), "served from the cache")
	// The viewer's view is its own key: read fresh, without the private line.
	require.Equal(t, map[string]uint64{"resource": 4, "environment": 4, "project": 4, "instance": 4}, count(s.viewer(t), web, http.StatusOK))
	// Instance b has a project with the same slug: its own trail.
	require.Equal(t, map[string]uint64{"project": 2, "instance": 2}, count(s.login(s.pf.Login(t, s.b)), `{"project":"shop"}`, http.StatusOK))
	// Zero retention refuses before any lookup.
	s.blocked.Store(true)
	count(s.owner, web, http.StatusForbidden)
	s.blocked.Store(false)
	// The minute passes: read again.
	ttl := scopeCountTTL
	scopeCountTTL = 0
	require.Equal(t, map[string]uint64{"resource": 4, "environment": 5, "project": 5, "instance": 5}, count(s.owner, web, http.StatusOK))
	scopeCountTTL = ttl
	require.Equal(t, map[string]uint64{"resource": 4, "environment": 5, "project": 5, "instance": 5}, count(s.owner, web, http.StatusOK))
	// A revoked session is refused before any lookup.
	s.pf.Platform.RevokeIdentitySession(t, s.pf.Upstream)
	count(s.owner, web, http.StatusNotFound)
}

// Item 7: a count trail over more windows than a page reads still counts;
// an instance with too many machines leaves its own total null and keeps
// the narrow levels; a placed machine that is also a current machine is one
// window toward the cap.
func TestHostingScopeLogsCountAtCaps(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	ttl := scopeCountTTL
	scopeCountTTL = 0
	defer func() { scopeCountTTL = ttl }()
	db := s.pf.Store.DB
	const placed = scopes.MaxWindows + 50
	_, err := db.Exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,resource_id,
 sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,valid_until)
 SELECT $1,gen_random_uuid(),$2,$3,'cap-c'||i,'sandbox','cap-'||i,'cap-'||i,'inc-1',$1,false,now()-interval '2 hours',now()-interval '1 hour',now()-interval '1 hour'
 FROM generate_series(1,$4) i`, s.a, s.shop.ID, s.shop.ProductionID, placed)
	require.NoError(t, err)
	s.lines(t, logtest.Line{Tenant: s.a, Sandbox: "cap-7", TS: time.Now().UTC().Add(-90 * time.Minute), Text: "capped line"})
	counts := func(body string) map[string]*uint64 {
		var c countsJSON
		require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsCountPath, body, http.StatusOK)), &c))
		out := map[string]*uint64{}
		for _, row := range c.Counts {
			out[row.Level] = row.Count
			if row.Count == nil {
				require.True(t, row.About, row.Level)
			}
		}
		return out
	}
	value := func(n *uint64) any {
		if n == nil {
			return nil
		}
		return *n
	}
	// A page cannot read the project; its count can.
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusUnprocessableEntity)
	got := counts(`{"project":"shop"}`)
	require.Equal(t, uint64(5), value(got["project"]))
	require.Equal(t, uint64(5), value(got["instance"]))
	web := counts(`{"project":"shop",` + s.resource(s.web) + `}`)
	require.Equal(t, uint64(3), value(web["resource"]))

	// Many current machines on the instance: no instance total, the rest stays.
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT 'many-'||i,'many-'||i,$1,$1,'firecracker','image','running','inc-1' FROM generate_series(1,$2) i`, s.a, scopes.MaxCountWindows)
	require.NoError(t, err)
	got = counts(`{"project":"shop",` + s.resource(s.web) + `}`)
	require.Equal(t, uint64(3), value(got["resource"]))
	require.Equal(t, uint64(5), value(got["project"]))
	require.Contains(t, got, "instance")
	require.Nil(t, got["instance"])

	// The placed machines are also current machines: each is one window,
	// so an instance half with room for them once, not twice, still counts.
	_, err = db.Exec(`DELETE FROM sandbox_instances WHERE id LIKE 'many-%'`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT 'cap-'||i,'cap-'||i,$1,$1,'firecracker','image','running','inc-1' FROM generate_series(1,$2) i`, s.a, placed)
	require.NoError(t, err)
	// Narrow: the placed machines, web and secret. The instance half has
	// room for them once (plus 100), not twice.
	total := scopeCountWindows
	scopeCountWindows = 2*(placed+2) + 100
	defer func() { scopeCountWindows = total }()
	got = counts(`{"project":"shop"}`)
	require.Equal(t, uint64(5), value(got["project"]))
	require.Equal(t, uint64(5), value(got["instance"]))
	scopeCountWindows = total

	// Near the real cap: about 3,900 windows through Postgres and one
	// ClickHouse read, inside the handler's budget, for the owner and for a
	// viewer (whose hidden-machine check covers every id).
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT 'many-'||i,'many-'||i,$1,$1,'firecracker','image','running','inc-1' FROM generate_series(1,$2) i`, s.a, 3000)
	require.NoError(t, err)
	s.lines(t, logtest.Line{Tenant: s.a, Sandbox: "many-2999", TS: time.Now().UTC().Add(-time.Minute), Text: "current machine line"})
	for name, ctx := range map[string]context.Context{"owner": s.owner, "viewer": s.viewer(t)} {
		started := time.Now()
		var c countsJSON
		require.NoError(t, json.Unmarshal([]byte(s.post(t, ctx, scopeLogsCountPath, `{"project":"shop"}`, http.StatusOK)), &c))
		t.Logf("%s count trail near the cap: %s", name, time.Since(started))
		levels := map[string]any{}
		for _, row := range c.Counts {
			levels[row.Level] = value(row.Count)
		}
		if name == "owner" {
			require.Equal(t, map[string]any{"project": uint64(5), "instance": uint64(6)}, levels)
		} else {
			require.Equal(t, map[string]any{"project": uint64(4), "instance": uint64(5)}, levels)
		}
	}
}

// Tokens are signed with the verified tenant: one member of two instances
// of the same organization has the same membership (and so the same access
// fence) on both, yet a token from instance a is refused on instance b.
func TestHostingScopeTokensBoundToTenant(t *testing.T) {
	s := newScopeHTTP(t)
	other := s.login(s.pf.Login(t, s.b))
	var onA, onB scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &onA))
	require.NoError(t, json.Unmarshal([]byte(s.post(t, other, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &onB))
	require.NotEmpty(t, onA.Resume)

	// The precondition that makes this test meaningful: the same caller
	// view on both instances, so only the tenant tells the tokens apart.
	viewA, err := s.server.machineScopeView(s.owner, s.a, "observability.read", "sandboxes.read")
	require.NoError(t, err)
	viewB, err := s.server.machineScopeView(other, s.b, "observability.read", "sandboxes.read")
	require.NoError(t, err)
	require.Equal(t, scopeAccessFence(viewA, 7), scopeAccessFence(viewB, 7))

	s.post(t, other, scopeLogsStreamPath, `{"project":"shop","resume":"`+onA.Resume+`"}`, http.StatusConflict)
	s.post(t, s.owner, scopeLogsStreamPath, `{"project":"shop","resume":"`+onB.Resume+`"}`, http.StatusConflict)
	run := s.startStream(t, other, `{"project":"shop","resume":"`+onB.Resume+`"}`)
	time.Sleep(1500 * time.Millisecond)
	require.Contains(t, run.stop(), "event: checkpoint\n", "b's own token still works")

	tok, err := decodeScopeToken(onA.Resume)
	require.NoError(t, err)
	st, req := s.server.scopeState(), scopeStreamRequest(scopeReadRequest{Project: "shop"})
	require.True(t, tok.valid(st, s.a, scopeAccessFence(viewA, 7), req, "resume"))
	require.False(t, tok.valid(st, s.b, scopeAccessFence(viewA, 7), req, "resume"))
}
