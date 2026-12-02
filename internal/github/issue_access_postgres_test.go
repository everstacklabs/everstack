package github_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/github/githubtest"
)

// testGitHubDB opens a throwaway schema with the GitHub integration tables:
//
//	EVS_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable \
//	  go test -run Postgres ./internal/github/
func testGitHubDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("EVS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set EVS_TEST_POSTGRES_DSN for PostgreSQL integration tests")
	}
	base, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "github_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := base.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(dsn)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = base.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); base.Close() })
	dir := filepath.Join("..", "database", "migrations", "sql", "postgres")
	for _, pattern := range []string{"github_integrations_*", "github_manifest_apps_*"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern, "up.sql"))
		if len(matches) != 1 {
			t.Fatalf("migration %s: %v", pattern, matches)
		}
		data, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(data)); err != nil {
			t.Fatalf("migration %s: %v", pattern, err)
		}
	}
	return db
}

func insertInstallation(t *testing.T, store *github.Store, tenant string, id, appID int64, login, accountType string, perms map[string]string) {
	t.Helper()
	raw, _ := json.Marshal(perms)
	if err := store.UpsertInstallation(context.Background(), &github.Installation{
		TenantID: tenant, InstallationID: id, AccountLogin: login, AccountType: accountType, AppID: appID,
		Permissions: raw, RepositorySelection: "selected", Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
}

// accessFixture: org-a has the shared App's installation 501 (app 11) and
// its own App's installation 601 (app 22); installation 701 is of app 33, an
// App org-a replaced long ago.
func accessFixture(t *testing.T) (*githubtest.Server, *github.Store, *github.IssueIntegration) {
	t.Helper()
	githubtest.CredentialEnv(t)
	db := testGitHubDB(t)
	store := github.NewStore(db)
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	t.Setenv("EVS_GITHUB_API_URL", fake.URL)

	key := githubtest.KeyPEM()
	if _, err := store.UpsertTenantApp(context.Background(), "org-a", 22, "acme-evs", "acme-evs", key, "whsec-22", "hook-22", "", "https://github.com/apps/acme-evs"); err != nil {
		t.Fatal(err)
	}
	legacy := newFakeApp(t, fake, 11)

	fake.Apps[11] = &githubtest.App{ID: 11, Slug: "everstack", Owner: githubtest.Account{Login: "everstacklabs", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"}}
	fake.Apps[22] = &githubtest.App{ID: 22, Slug: "acme-evs", Owner: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"}}
	fake.Installations[501] = &githubtest.Installation{ID: 501, AppID: 11, Account: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"}}
	fake.Installations[601] = &githubtest.Installation{ID: 601, AppID: 22, Account: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"}}

	insertInstallation(t, store, "org-a", 501, 11, "acme", "Organization", map[string]string{"issues": "write"})
	insertInstallation(t, store, "org-a", 601, 22, "acme", "Organization", map[string]string{"issues": "write"})
	insertInstallation(t, store, "org-a", 701, 33, "acme", "Organization", map[string]string{"issues": "write"})
	return fake, store, github.NewIssueIntegration(store, legacy)
}

func access(t *testing.T, g *github.IssueIntegration, org string, id int64, refresh bool) github.IssueAccess {
	t.Helper()
	inst, err := g.Installation(context.Background(), org, id)
	if err != nil {
		t.Fatalf("installation %d: %v", id, err)
	}
	return g.Access(context.Background(), org, *inst, refresh)
}

func TestIssueAccessChoosesAppByInstallation_Postgres(t *testing.T) {
	fake, _, g := accessFixture(t)
	if a := access(t, g, "org-a", 501, false); a.State != github.AccessReady || !a.SharedApp {
		t.Fatalf("501: %+v", a)
	}
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessReady || a.SharedApp {
		t.Fatalf("601: %+v", a)
	}
	// 701's App (33) is neither the shared App nor org-a's current App: it
	// is never served by org-a's current App.
	if a := access(t, g, "org-a", 701, false); a.State != github.AccessUnavailable || a.Message == "" {
		t.Fatalf("701: %+v", a)
	}
	for _, r := range fake.RequestsSnapshot() {
		if strings.HasPrefix(r.Path, "/app/installations/501") && r.AppID != 11 {
			t.Fatalf("501 read as App %d", r.AppID)
		}
		if strings.HasPrefix(r.Path, "/app/installations/601") && r.AppID != 22 {
			t.Fatalf("601 read as App %d", r.AppID)
		}
		if strings.Contains(r.Path, "701") {
			t.Fatalf("701 reached GitHub: %+v", r)
		}
	}
	// Another organization reaches none of org-a's installations.
	if _, err := g.Installation(context.Background(), "org-b", 501); err == nil {
		t.Fatal("org-b sees 501")
	}
}

func TestIssueAccessStates_Postgres(t *testing.T) {
	fake, _, g := accessFixture(t)
	now := time.Now()
	g.SetNow(func() time.Time { return now })

	fake.Lock()
	fake.Apps[22].Permissions = map[string]string{"metadata": "read"}
	fake.Apps[11].Permissions = map[string]string{"metadata": "read"}
	fake.Unlock()
	a := access(t, g, "org-a", 601, false)
	if a.State != github.AccessAppLacksPermission || a.FixURL != "https://github.com/organizations/acme/settings/apps/acme-evs/permissions" {
		t.Fatalf("own app lacks: %+v", a)
	}
	// The shared App is Everstack's to fix: a message, no URL.
	if a := access(t, g, "org-a", 501, false); a.State != github.AccessAppLacksPermission || a.FixURL != "" || !a.SharedApp {
		t.Fatalf("shared app lacks: %+v", a)
	}

	// The owner adds the permission; the installation has not approved it.
	fake.Lock()
	fake.Apps[22].Permissions = map[string]string{"issues": "write"}
	fake.Installations[601].Permissions = map[string]string{"metadata": "read"}
	fake.Unlock()
	// Cached negative answer until refreshed.
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessAppLacksPermission {
		t.Fatalf("cached: %+v", a)
	}
	a = access(t, g, "org-a", 601, true)
	if a.State != github.AccessInstallationNotApproved || a.FixURL != "https://github.com/organizations/acme/settings/installations/601" {
		t.Fatalf("not approved: %+v", a)
	}

	// Approved on GitHub. A second forced re-check within 15 seconds is
	// throttled; after the short negative cache it reads ready.
	fake.Lock()
	fake.Installations[601].Permissions = map[string]string{"issues": "write"}
	fake.Unlock()
	if a := access(t, g, "org-a", 601, true); a.State != github.AccessInstallationNotApproved {
		t.Fatalf("refresh not throttled: %+v", a)
	}
	now = now.Add(31 * time.Second)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessReady {
		t.Fatalf("after the negative cache: %+v", a)
	}

	// GitHub cannot read the installation: the stored permissions decide.
	fake.Lock()
	fake.Fail = map[string]int{"/app/installations/601": http.StatusBadGateway}
	fake.Unlock()
	now = now.Add(10 * time.Minute)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessReady || !a.InstallationGranted {
		t.Fatalf("stored fallback: %+v", a)
	}
	// GitHub cannot read the App at all: unavailable, not a guess.
	fake.Lock()
	fake.Fail = map[string]int{"/app": http.StatusBadGateway}
	fake.Unlock()
	now = now.Add(10 * time.Minute)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessUnavailable {
		t.Fatalf("app read failed: %+v", a)
	}
}

func TestIssueAccessPersonalAccountURLs_Postgres(t *testing.T) {
	fake, store, g := accessFixture(t)
	fake.Lock()
	fake.Apps[22].Owner = githubtest.Account{Login: "sam", Type: "User"}
	fake.Apps[22].Permissions = map[string]string{}
	fake.Installations[602] = &githubtest.Installation{ID: 602, AppID: 22, Account: githubtest.Account{Login: "sam", Type: "User"},
		Permissions: map[string]string{}}
	fake.Unlock()
	insertInstallation(t, store, "org-a", 602, 22, "sam", "User", map[string]string{})
	if a := access(t, g, "org-a", 602, false); a.FixURL != "https://github.com/settings/apps/acme-evs/permissions" {
		t.Fatalf("personal app: %+v", a)
	}
	fake.Lock()
	fake.Apps[22].Permissions = map[string]string{"issues": "write"}
	fake.Unlock()
	if a := access(t, g, "org-a", 602, true); a.State != github.AccessInstallationNotApproved || a.FixURL != "https://github.com/settings/installations/602" {
		t.Fatalf("personal installation: %+v", a)
	}
}

func TestSelectedRepositoryIsTheInstallationsOwn_Postgres(t *testing.T) {
	fake, _, g := accessFixture(t)
	fake.Lock()
	fake.Installations[601].Repos = []githubtest.Repo{{ID: 1, Name: "api", FullName: "acme/api", Private: true}}
	fake.Unlock()
	inst, err := g.Installation(context.Background(), "org-a", 601)
	if err != nil {
		t.Fatal(err)
	}
	r, err := g.SelectedRepository(context.Background(), "org-a", inst, "ACME/API")
	if err != nil || r.ID != 1 || !r.Private {
		t.Fatalf("selected %+v %v", r, err)
	}
	if _, err := g.SelectedRepository(context.Background(), "org-a", inst, "torvalds/linux"); err != github.ErrRepositoryNotSelected {
		t.Fatalf("public unselected: %v", err)
	}
}

func signedWebhook(t *testing.T, h http.Handler, secret, event string, payload any) int {
	t.Helper()
	body, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	r := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("X-GitHub-Delivery", uuid.NewString())
	r.Header.Set("X-GitHub-Event", event)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestWebhookNewPermissionsAcceptedUpdatesOnlyPermissions_Postgres(t *testing.T) {
	db := testGitHubDB(t)
	store := github.NewStore(db)
	legacy, err := github.NewApp(11, githubtest.KeyPEM(), "whsec-legacy")
	if err != nil {
		t.Fatal(err)
	}
	insertInstallation(t, store, "org-a", 501, 11, "acme", "Organization", map[string]string{"metadata": "read"})
	if err := store.SuspendInstallation(context.Background(), 501); err != nil {
		t.Fatal(err)
	}
	h := github.NewWebhookHandler(legacy, store)

	event := func(appID int64, perms map[string]string) map[string]any {
		return map[string]any{
			"action": "new_permissions_accepted",
			"installation": map[string]any{
				"id": 501, "app_id": appID, "permissions": perms,
				"account": map[string]string{"login": "someone-else", "type": "User"},
			},
		}
	}
	// Signed by the shared App but naming another App: ignored.
	if code := signedWebhook(t, h, "whsec-legacy", "installation", event(99, map[string]string{"issues": "write"})); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	var perms string
	_ = db.Get(&perms, `SELECT permissions::text FROM github_app_installations WHERE installation_id = 501`)
	if strings.Contains(perms, "issues") {
		t.Fatalf("another App's event changed permissions: %s", perms)
	}
	if code := signedWebhook(t, h, "whsec-legacy", "installation", event(11, map[string]string{"issues": "write", "metadata": "read"})); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	var row struct {
		Tenant  string `db:"tenant_id"`
		Status  string `db:"status"`
		Login   string `db:"account_login"`
		Perms   string `db:"permissions"`
		Type    string `db:"account_type"`
		Install int64  `db:"installation_id"`
	}
	if err := db.Get(&row, `SELECT tenant_id, status, account_login, account_type, permissions::text AS permissions, installation_id FROM github_app_installations WHERE installation_id = 501`); err != nil {
		t.Fatal(err)
	}
	if row.Tenant != "org-a" || row.Status != "suspended" || row.Login != "acme" || row.Type != "Organization" {
		t.Fatalf("only permissions may change: %+v", row)
	}
	var got map[string]string
	_ = json.Unmarshal([]byte(row.Perms), &got)
	if got["issues"] != "write" {
		t.Fatalf("permissions %s", row.Perms)
	}
	// A bad signature changes nothing.
	if code := signedWebhook(t, h, "wrong", "installation", event(11, map[string]string{})); code != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", code)
	}
}

// GET /app is read once per App however many installations re-check, and a
// GitHub failure is remembered for 30 seconds instead of asked again on
// every panel load.
func TestIssueAccessThrottlesPerAppAndCachesFailures_Postgres(t *testing.T) {
	fake, store, g := accessFixture(t)
	now := time.Now()
	g.SetNow(func() time.Time { return now })
	fake.Lock()
	fake.Installations[602] = &githubtest.Installation{ID: 602, AppID: 22, Account: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"}}
	fake.Unlock()
	insertInstallation(t, store, "org-a", 602, 22, "acme", "Organization", map[string]string{"issues": "write"})
	appReads := func(appID int64) int {
		n := 0
		for _, r := range fake.RequestsSnapshot() {
			if r.Path == "/app" && r.AppID == appID {
				n++
			}
		}
		return n
	}
	access(t, g, "org-a", 601, true)
	access(t, g, "org-a", 602, true)
	if n := appReads(22); n != 1 {
		t.Fatalf("GET /app read %d times for two installations of one App", n)
	}

	fake.Lock()
	fake.Fail = map[string]int{"/app": http.StatusBadGateway}
	fake.Unlock()
	now = now.Add(10 * time.Minute)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessUnavailable {
		t.Fatalf("outage: %+v", a)
	}
	fake.Lock()
	fake.Fail = map[string]int{}
	fake.Unlock()
	before := appReads(22)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessUnavailable || appReads(22) != before {
		t.Fatalf("failure not cached: %+v", a)
	}
	now = now.Add(31 * time.Second)
	if a := access(t, g, "org-a", 601, false); a.State != github.AccessReady {
		t.Fatalf("after the failure cache: %+v", a)
	}
}

// A delivery is recorded only once processed: when the permissions update
// fails, GitHub's redelivery of the same delivery is processed; once it has
// succeeded, a duplicate is ignored.
func TestWebhookRedeliveryAfterFailure_Postgres(t *testing.T) {
	db := testGitHubDB(t)
	store := github.NewStore(db)
	legacy, err := github.NewApp(11, githubtest.KeyPEM(), "whsec-legacy")
	if err != nil {
		t.Fatal(err)
	}
	insertInstallation(t, store, "org-a", 501, 11, "acme", "Organization", map[string]string{"metadata": "read"})
	h := github.NewWebhookHandler(legacy, store)
	send := func(delivery string, perms map[string]string) int {
		body, _ := json.Marshal(map[string]any{"action": "new_permissions_accepted",
			"installation": map[string]any{"id": 501, "app_id": 11, "permissions": perms}})
		mac := hmac.New(sha256.New, []byte("whsec-legacy"))
		mac.Write(body)
		r := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-GitHub-Delivery", delivery)
		r.Header.Set("X-GitHub-Event", "installation")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	perms := func() string {
		var p string
		_ = db.Get(&p, `SELECT permissions::text FROM github_app_installations WHERE installation_id = 501`)
		return p
	}
	// Make the update fail: the table is briefly gone.
	if _, err := db.Exec(`ALTER TABLE github_app_installations RENAME TO github_app_installations_away`); err != nil {
		t.Fatal(err)
	}
	if code := send("d-1", map[string]string{"issues": "write"}); code != http.StatusInternalServerError {
		t.Fatalf("failed update answered %d", code)
	}
	if _, err := db.Exec(`ALTER TABLE github_app_installations_away RENAME TO github_app_installations`); err != nil {
		t.Fatal(err)
	}
	if code := send("d-1", map[string]string{"issues": "write"}); code != http.StatusOK || !strings.Contains(perms(), "issues") {
		t.Fatalf("redelivery not processed: %d %s", code, perms())
	}
	// Processed: the same delivery again changes nothing.
	if code := send("d-1", map[string]string{"metadata": "read"}); code != http.StatusOK || !strings.Contains(perms(), "issues") {
		t.Fatalf("duplicate processed: %d %s", code, perms())
	}
}
