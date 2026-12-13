package apps

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

type scopedGitHub struct{ app *github.App }

func (g scopedGitHub) OpenGitHubRepository(ctx context.Context, tenant, repo string, installationID int64) (*github.RepositoryAccess, error) {
	if tenant != "t" || repo != deployment().Source.Repo {
		return nil, github.ErrRepositoryAccess
	}
	return g.app.OpenRepository(ctx, installationID, "example", "app")
}

func TestPGPrivateDeploymentMetadataAndSecretHandling(t *testing.T) {
	s, g := setup(t)
	const token = "ghs_release_test_secret"
	subject := strings.Repeat("x", 1023)
	var mints, revocations atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/42/access_tokens":
			mints.Add(1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "expires_at": time.Now().Add(time.Hour),
				"repositories": []github.Repository{{FullName: "example/app"}},
				"permissions":  map[string]string{"contents": "read", "metadata": "read"}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/example/app/git/commits/"+sha:
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("commit lookup did not use the scoped credential")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": subject + "🌱\n\nCommit body", "author": map[string]string{"name": "Release author"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/installation/token":
			revocations.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()
	t.Setenv("EVS_GITHUB_API_URL", api.URL)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	app, err := github.NewApp(1, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "")
	if err != nil {
		t.Fatal(err)
	}
	s.GitHub = scopedGitHub{app}
	req := deployment()
	req.CreatedBy = "deployment-user"
	req.Source.InstallationID = 42
	d, err := s.Deploy(t.Context(), "t", "main", req)
	if err != nil || d.State != ReleaseBuilding {
		t.Fatal(d, err)
	}
	r := cycle(t, s).History[0]
	if r.State != ReleaseLive || r.CreatedBy != req.CreatedBy || r.InstallationID != 42 || r.Build != "npm ci" ||
		r.Start != "npm start" || r.CommitSHA != sha || r.CommitMessage != subject || r.CommitAuthor != "Release author" ||
		r.QueuedAt.IsZero() || r.StartedAt == nil || r.CheckoutAt == nil || r.BuildAt == nil || r.ReadinessAt == nil ||
		r.LiveAt == nil || r.FinishedAt == nil || r.DurationMs == nil || *r.DurationMs < 0 ||
		r.StartedAt.Before(r.QueuedAt) || r.CheckoutAt.Before(*r.StartedAt) || r.BuildAt.Before(*r.CheckoutAt) ||
		r.ReadinessAt.Before(*r.BuildAt) || r.LiveAt.Before(*r.ReadinessAt) {
		t.Fatalf("unexpected release metadata: %+v", r)
	}
	var persisted string
	if err := s.DB.Get(&persisted, `SELECT row_to_json(r)::text FROM sandbox_app_releases r WHERE id=$1`, r.ID); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	captured := persisted + strings.Join(g.commands, "\n")
	if strings.Contains(captured, token) || strings.Contains(captured, encoded) {
		t.Fatal("checkout credential appeared in the release row or recorded commands")
	}
	if g.authenticatedCheckouts != 1 {
		t.Fatalf("expected gateway checkout, got %d", g.authenticatedCheckouts)
	}
	if mints.Load() != 2 || revocations.Load() != mints.Load() {
		t.Fatalf("expected separate authorization and checkout credentials, both revoked: %d issued, %d revoked", mints.Load(), revocations.Load())
	}
	for _, tc := range []struct {
		err    error
		detail string
	}{
		{sandbox.ErrGitCheckoutBusy, "Too many deployments are running on this gateway; try again shortly"},
		{sandbox.ErrHostGitCheckoutUnsupported, "Authenticated Git checkout is unsupported on this gateway platform"},
	} {
		g.checkoutErr = tc.err
		req.Port++
		if _, err := s.Deploy(t.Context(), "t", "main", req); err != nil {
			t.Fatal(err)
		}
		failed := cycle(t, s)
		if failed.History[0].State != ReleaseFailed || failed.History[0].Detail != tc.detail || failed.Active != r.ID {
			t.Fatalf("expected a user-safe checkout failure with the live release preserved: %+v", failed)
		}
	}
}

func TestCommitSubject(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{"", ""},
		{"A subject\n\nA commit body", "A subject"},
		{"A subject\r\nA commit body", "A subject"},
		{strings.Repeat("x", 1025), strings.Repeat("x", 1024)},
		{strings.Repeat("x", 1023) + "🌱", strings.Repeat("x", 1023)},
	} {
		if got := commitSubject(tc.message); got != tc.want {
			t.Fatalf("subject length=%d, want %d", len(got), len(tc.want))
		}
	}
}

func TestPGHistoryPagingAndRunningPort(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	if _, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000}); err != nil {
		t.Fatal(err)
	}
	active, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3001, CreatedBy: "port-user"})
	if err != nil || active.State != ReleaseLive || active.Active != active.History[0].ID ||
		active.History[0].Kind != "running_port" || active.History[0].CreatedBy != "port-user" || active.History[1].State != ReleaseRetired {
		t.Fatalf("unexpected running port history: %+v %v", active, err)
	}
	g.broken["main"] = true
	s.CheckHealth(ctx, "main", &active)
	if active.State != ReleaseUnhealthy || active.History[0].State != ReleaseUnhealthy {
		t.Fatalf("unreachable running port was not marked unhealthy: %+v", active)
	}
	if _, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3005}); !errors.Is(err, ErrUnhealthy) {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT gen_random_uuid()::text,label,'{}','failed' FROM sandbox_apps CROSS JOIN generate_series(1,26)`)
	byID := map[string]ReleaseState{}
	page := HistoryPage{}
	for i := 0; i < 3; i++ {
		d, err := s.StatusPage(ctx, "t", "main", page)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (len(d.History) != 13 || d.History[12].ID != d.Active) {
			t.Fatalf("first page lost the active release: %+v", d.History)
		}
		for _, r := range d.History {
			if _, duplicate := byID[r.ID]; duplicate {
				t.Fatalf("duplicate release %s", r.ID)
			}
			byID[r.ID] = r.State
		}
		page.Cursor = d.NextCursor
		if (i == 2) != (page.Cursor == "") {
			t.Fatalf("unexpected next cursor on page %d: %q", i+1, page.Cursor)
		}
	}
	if len(byID) != 29 {
		t.Fatalf("got %d releases across three pages", len(byID))
	}
	if _, err := s.StatusPage(ctx, "x", "other", HistoryPage{Cursor: active.Active}); !errors.Is(err, ErrHistoryPage) {
		t.Fatalf("foreign cursor accepted: %v", err)
	}
}

func TestPGManagedReleaseHealthAndBackends(t *testing.T) {
	s, g := setup(t)
	ctx := t.Context()
	for _, backend := range []string{"docker", "kubernetes", "future-backend"} {
		if _, err := s.DB.ExecContext(ctx, `UPDATE sandbox_instances SET backend=$1 WHERE id='main'`, backend); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Deploy(ctx, "t", "main", deployment()); !errors.Is(err, ErrManagedBackend) {
			t.Fatalf("expected %s rejection, got %v", backend, err)
		}
	}
	if len(g.commands) != 0 {
		t.Fatal("managed deployment invoked guest commands on an unsupported backend")
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET backend='firecracker' WHERE id='main'`,
		`UPDATE sandbox_instances SET backend='kubernetes' WHERE id='replica'`)
	req := deployment()
	req.Source.Pool = []string{"replica"}
	if _, err := s.Deploy(ctx, "t", "main", req); !errors.Is(err, ErrManagedBackend) {
		t.Fatalf("queue accepted an unsupported replica: %v", err)
	}
	pgscratch.MustExec(t, s.DB, `UPDATE sandbox_instances SET backend='firecracker-agent' WHERE id='replica'`)
	if _, err := s.Deploy(ctx, "t", "main", req); err != nil {
		t.Fatal(err)
	}
	j, err := s.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var run string
	if err := s.DB.Get(&run, `SELECT workspace_run_id FROM sandbox_instances WHERE id='main'`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"main", "replica"} {
		if _, err := s.DB.ExecContext(ctx, `UPDATE sandbox_instances SET backend='kubernetes' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.promote(ctx, j, run); !errors.Is(err, ErrManagedBackend) {
			t.Fatalf("promote accepted an unsupported backend for %s: %v", id, err)
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE sandbox_instances SET backend='firecracker-agent' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.finish(ctx, j, "test changed backend"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deploy(ctx, "t", "main", deployment()); err != nil {
		t.Fatal(err)
	}
	active := cycle(t, s)
	verify := func(want ReleaseState) {
		t.Helper()
		d, err := s.Status(ctx, "t", "main")
		if err != nil || d.State != want || d.History[0].State != want || d.Healthy == nil || *d.Healthy != (want == ReleaseLive) {
			t.Fatalf("wanted %s, got %+v and %v", want, d, err)
		}
	}
	probe := func() {
		t.Helper()
		pgscratch.MustExec(t, s.DB, `UPDATE sandbox_app_targets SET ready_until=now()+interval '30 seconds',next_probe=now()`)
		probe, err := s.nextProbe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		probe()
	}
	verify(ReleaseLive)
	delete(g.units, "main/evs-release-"+active.Active+".service")
	probe()
	verify(ReleaseUnhealthy) // HTTP still succeeds, but the managed unit is gone.
	g.units["main/evs-release-"+active.Active+".service"] = true
	probe()
	verify(ReleaseLive)
	g.broken["main"] = true
	probe()
	verify(ReleaseUnhealthy) // Unit still runs, but HTTP readiness is failing.
}

func TestPGRunningPortSpecWorksOnOlderGatewayAndRollback(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	d, err := s.Deploy(ctx, "t", "main", Request{Public: true, Port: 3000})
	if err != nil {
		t.Fatal(err)
	}
	var minimum, rpm int
	if err := s.DB.QueryRowContext(ctx, `SELECT (spec->>'minimum')::int,(spec->>'rpm')::int
 FROM sandbox_app_releases WHERE id=$1`, d.Active).Scan(&minimum, &rpm); err != nil || minimum != 0 || rpm != 0 {
		t.Fatalf("older gateway cannot read running-port spec: minimum=%d rpm=%d err=%v", minimum, rpm, err)
	}
	pgscratch.MustExec(t, s.DB, `INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'managed',label,'{"start":"npm start","minimum":1,"rpm":600}'::jsonb,'retired' FROM sandbox_apps
 UNION ALL SELECT 'old-running-port',label,'{}','retired' FROM sandbox_apps`)
	down, err := os.ReadFile("../../database/migrations/sql/postgres/sandbox_release_details_20261213002000/down.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.DB, string(down))
	var remaining []string
	if err := s.DB.Select(&remaining, `SELECT id FROM sandbox_app_releases`); err != nil || len(remaining) != 1 || remaining[0] != "managed" {
		t.Fatalf("rollback must preserve only managed releases: %v %v", remaining, err)
	}
}
