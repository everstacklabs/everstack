package projects

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func overviewReader(ctx context.Context, perms ...string) context.Context {
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(ctx, "one"), "reader"))
	set := access.Set{}
	for _, p := range perms {
		set[p] = struct{}{}
	}
	return entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: "reader", InstanceID: "one", OrgID: "org", Mode: entryaccess.Enforce, Known: true, Allowed: true, Perms: set})
}

func overviewFixture(t *testing.T) (*Store, map[string]string, time.Time) {
	t.Helper()
	s := newStore(t)
	pgscratch.MustExec(t, s.DB, `
INSERT INTO hosting_projects(id,tenant_id,slug,name,created_by) VALUES
 ('p','one','shop','Shop','user'),('other','one','other','Other','user'),('foreign','two','shop','Shop','user');
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind)
 SELECT id,tenant_id,id,'production','Production','production' FROM hosting_projects;
INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind) VALUES('qa','one','p','qa','QA','standing');
INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation,workspace_run_id)
 SELECT n,n,'legacy',CASE WHEN n='foreign' THEN 'two' ELSE 'one' END,'firecracker','test','running','inc-'||n,'run-'||n
 FROM unnest(ARRAY['web','site','worker','other','foreign','qa']) n;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 SELECT id,instance_id,workspace_incarnation,workspace_run_id,CASE WHEN id='worker' THEN 'worker-' ELSE 'app-' END||md5(id),
 3000,'/',true,true,1 FROM sandbox_instances;
INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT id,instance_id,CASE WHEN id IN ('other','foreign') THEN id ELSE 'p' END,
 CASE WHEN id='worker' THEN 'worker' ELSE 'app' END,id,id FROM sandbox_instances;
INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placed_at)
 SELECT tenant_id,project_id,CASE WHEN id='qa' THEN 'qa' ELSE project_id END,id,kind,id,'inc-'||id,now()-interval '2 hours'
 FROM hosting_components;`)
	ids := map[string]string{}
	for _, id := range []string{"web", "site", "worker", "other", "foreign", "qa"} {
		var placement string
		require.NoError(t, s.DB.Get(&placement, "SELECT placement_id FROM hosting_placements WHERE sandbox_id=$1", id))
		ids[id] = placement
	}
	return s, ids, time.Now().UTC().Truncate(time.Minute)
}

func TestHostingOverviewTraffic(t *testing.T) {
	s, ids, end := overviewFixture(t)
	ctx := overviewReader(t.Context(), "sandboxes.read")
	window := Environment{ID: "p", Project: Project{ID: "p"}}
	traffic := func() *Traffic { return environmentTraffic(ctx, s.DB, "one", &window, end) }
	require.Nil(t, traffic())
	start := end.Add(-time.Hour)
	last := end.Add(-time.Minute)
	_, err := s.DB.Exec("UPDATE hosting_placements SET placed_at=$1 WHERE sandbox_id='site'", last.Add(time.Second))
	require.NoError(t, err)
	rec := s.NewRequestRecorder()
	defer rec.Stop()
	for _, x := range []struct {
		tenant, id string
		at         time.Time
		ms, status int
	}{
		{"one", "web", start, 9, 200}, {"one", "web", start, 11, 400}, {"one", "web", start, 12, 200},
		{"one", "site", last.Add(2 * time.Second), 1000, 504},
		{"one", "site", last, 700, 500}, // before placement in the same minute
		{"one", "web", start.Add(-time.Second), 500, 500}, {"one", "web", end, 800, 503},
		{"one", "worker", last, 400, 502}, {"one", "qa", last, 400, 502},
		{"one", "other", last, 400, 502}, {"two", "foreign", last, 400, 502}, {"two", "web", last, 400, 502},
	} {
		placement := ids[x.id]
		if x.id == "site" {
			placement = s.TrafficPlacement(ctx, x.tenant, x.id, "inc-"+x.id, x.at)
			require.Equal(t, x.at.After(last), placement != "")
		}
		rec.RecordRequest(x.tenant, placement, x.at, time.Duration(x.ms)*time.Millisecond, x.status)
	}
	rec.Stop()
	got := traffic()
	require.NotNil(t, got)
	require.Equal(t, start, got.WindowStart)
	require.Equal(t, end, got.WindowEnd)
	require.Len(t, got.Minutes, 60)
	for i, m := range got.Minutes {
		require.Equal(t, start.Add(time.Duration(i)*time.Minute), m.Start)
		switch i {
		case 0:
			require.EqualValues(t, 3, *m.Requests)
			require.Zero(t, *m.FailedRequests)
		case 59:
			require.EqualValues(t, 1, *m.Requests)
			require.EqualValues(t, 1, *m.FailedRequests)
		default:
			require.Nil(t, m.Requests)
			require.Nil(t, m.FailedRequests)
		}
	}
	require.Equal(t, 11.5, got.P50ResponseMS)
	require.Equal(t, 0.25, got.FailureFraction)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"requests":null,"failed_requests":null`)
	require.Contains(t, string(raw), `"requests":3,"failed_requests":0`)
	require.Contains(t, string(raw), `"p50_response_ms":11.5`)
	var count int
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hosting_request_minutes WHERE tenant_id='two' AND placement_id=$1", ids["web"]))
	require.Zero(t, count)

	// Fill the whole component page ahead of both apps. The aggregate must
	// continue to cover all production components.
	pgscratch.MustExec(t, s.DB, `INSERT INTO hosting_components(id,tenant_id,project_id,kind,slug,name)
 SELECT 'extra-'||i,'one','p','sandbox','aa-'||i,'test' FROM generate_series(1,201) i`)
	env, err := s.Environment(ctx, "one", "shop", "production")
	require.NoError(t, err)
	require.True(t, env.Truncated)
	require.NotNil(t, env.Traffic)
	env, err = s.Environment(overviewReader(ctx, "issues.read"), "one", "shop", "production")
	require.NoError(t, err)
	require.Nil(t, env.Traffic)

	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET workspace_incarnation='replacement' WHERE id='web'`)
	require.Equal(t, 1000.0, traffic().P50ResponseMS)
	pgscratch.MustExec(t, s.DB, `DELETE FROM hosting_placements WHERE sandbox_id='site';
 INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placed_at)
 VALUES('one','p','p','site','app','site','inc-site',now()-interval '2 hours')`)
	late := s.NewRequestRecorder()
	late.RecordRequest("one", ids["site"], last, 883*time.Microsecond, 200)
	late.Stop()
	require.Nil(t, traffic(), "a late flush cannot repopulate a replaced placement")
	pgscratch.MustExec(t, s.DB, `UPDATE hosting_request_minutes SET minute=minute-interval '3 hours'`)
	s.expireObservations()
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hosting_request_minutes"))
	require.Zero(t, count)
}

func TestHostingOverviewSnapshot(t *testing.T) {
	s, _, _ := overviewFixture(t)
	reader := overviewReader(t.Context(), "sandboxes.read")
	tx, err := s.DB.Beginx()
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("LOCK TABLE hosting_request_minutes,hosting_activity IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	type result struct {
		env Environment
		err error
	}
	ch := make(chan result, 1)
	go func() { env, err := s.Environment(reader, "one", "shop", "production"); ch <- result{env, err} }()
	// Wait until the map has been read and the first panel is blocked.
	require.Eventually(t, func() bool {
		var blocked bool
		err := tx.Get(&blocked, `SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND relation IN ('hosting_request_minutes'::regclass,'hosting_activity'::regclass)
 AND NOT granted AND pid<>pg_backend_pid())`)
		return err == nil && blocked
	}, time.Second, 10*time.Millisecond)
	_, err = tx.Exec(`INSERT INTO hosting_request_minutes(tenant_id,placement_id,minute,replica_id,requests,histogram,failed_requests)
 SELECT tenant_id,placement_id,date_trunc('minute',now())-interval '2 minutes',gen_random_uuid(),1,'{"1":1}',0
 FROM hosting_placements WHERE tenant_id='one' AND sandbox_id='site'`)
	require.NoError(t, err)
	require.NoError(t, placementActivity(reader, tx, "one", "p", "p", "site", "resource_added"))
	require.NoError(t, tx.Commit())
	first := <-ch
	require.NoError(t, first.err)
	require.Nil(t, first.env.Traffic)
	require.Empty(t, first.env.Activity)
	next, err := s.Environment(reader, "one", "shop", "production")
	require.NoError(t, err)
	require.NotNil(t, next.Traffic)
	require.Len(t, next.Activity, 1)
}
func TestHostingOverviewMinuteBound(t *testing.T) {
	s, ids, now := overviewFixture(t)
	at := now.Add(-time.Minute)
	const events = 50000
	hot := s.NewRequestRecorder()
	other := s.NewRequestRecorder()
	defer hot.Stop()
	defer other.Stop()
	for i := 0; i < events; i++ {
		status := 200
		if i%5 == 0 {
			status = 503
		}
		hot.RecordRequest("one", ids["web"], at, 17*time.Millisecond, status)
	}
	hot.RecordRequest("two", ids["foreign"], at, 3*time.Millisecond, 499)
	other.RecordRequest("one", ids["web"], at, 2*time.Second, 502)
	hot.Stop()
	other.Stop()
	var n int
	require.NoError(t, s.DB.Get(&n, "SELECT count(*) FROM hosting_request_minutes WHERE placement_id=$1", ids["web"]))
	require.Equal(t, 2, n, "each replica stores one row per minute regardless of request count")
	require.NoError(t, s.DB.Get(&n, "SELECT count(*) FROM hosting_request_minutes WHERE placement_id=$1", ids["foreign"]))
	require.Equal(t, 1, n)
	traffic := environmentTraffic(t.Context(), s.DB, "one", &Environment{ID: "p", Project: Project{ID: "p"}}, now)
	require.NotNil(t, traffic)
	require.EqualValues(t, events+1, *traffic.Minutes[59].Requests)
	require.EqualValues(t, events/5+1, *traffic.Minutes[59].FailedRequests)
	require.Equal(t, 17.0, traffic.P50ResponseMS, "the median is weighted across replicas")
}
