package issues

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/github/githubtest"
	issuepkg "github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	issuespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/jmoiron/sqlx"
)

// ghFixture: workspace tA has two installations on the account acme:
//   - 501, made by Everstack's shared App (11), with acme/api (private)
//     and acme/site (public) selected;
//   - 601, made by tA's own App (22), with acme/infra (private) selected.
//
// acme/other is a repository neither installation selected.
type ghFixture struct {
	s    *Server
	db   *sqlx.DB
	fake *githubtest.Server
}

func newGitHubFixture(t *testing.T) *ghFixture {
	t.Helper()
	githubtest.CredentialEnv(t)
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	t.Setenv("EVS_GITHUB_API_URL", fake.URL)
	s, db := testServerDB(t)
	store := github.NewStore(db)
	legacy, err := github.NewApp(11, githubtest.KeyPEM(), "whsec")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertTenantApp(context.Background(), "tA", 22, "acme-evs", "acme-evs", githubtest.KeyPEM(), "whsec-22", "hook-22", "", ""); err != nil {
		t.Fatal(err)
	}
	perms := json.RawMessage(`{"issues":"write","metadata":"read"}`)
	for _, inst := range []github.Installation{
		{TenantID: "tA", InstallationID: 501, AccountLogin: "acme", AccountType: "Organization", AppID: 11, Permissions: perms, RepositorySelection: "selected", Status: "active"},
		{TenantID: "tA", InstallationID: 601, AccountLogin: "acme", AccountType: "Organization", AppID: 22, Permissions: perms, RepositorySelection: "selected", Status: "active"},
	} {
		inst := inst
		if err := store.UpsertInstallation(context.Background(), &inst); err != nil {
			t.Fatal(err)
		}
	}
	write := map[string]string{"issues": "write", "metadata": "read"}
	fake.Apps[11] = &githubtest.App{ID: 11, Slug: "everstack", Owner: githubtest.Account{Login: "everstacklabs", Type: "Organization"}, Permissions: write}
	fake.Apps[22] = &githubtest.App{ID: 22, Slug: "acme-evs", Owner: githubtest.Account{Login: "acme", Type: "Organization"}, Permissions: write}
	fake.Installations[501] = &githubtest.Installation{ID: 501, AppID: 11, Account: githubtest.Account{Login: "acme", Type: "Organization"}, Permissions: write,
		Repos: []githubtest.Repo{{ID: 1, Name: "api", FullName: "acme/api", Private: true}, {ID: 2, Name: "site", FullName: "acme/site"}}}
	fake.Installations[601] = &githubtest.Installation{ID: 601, AppID: 22, Account: githubtest.Account{Login: "acme", Type: "Organization"}, Permissions: write,
		Repos: []githubtest.Repo{{ID: 3, Name: "infra", FullName: "acme/infra", Private: true}}}

	// inst-2 is a managed instance of tA whose request context does not name
	// its organization; the resolver does (as tenant_config would).
	instanceOrg := func(_ context.Context, id string) string {
		if id == "inst-2" {
			return "tA"
		}
		return id
	}
	s.WithGitHub(issuepkg.NewGitHubService(s.svc, github.NewIssueIntegration(store, legacy), "https://console.acme.dev", instanceOrg))
	// Linking needs the issue to exist; triage state is the cheap proof (the
	// tests run without ClickHouse).
	for _, tenant := range []string{"tA", "tB", "inst-1", "inst-2", "inst-9"} {
		if _, err := db.Exec(`INSERT INTO issue_states (tenant_id, fingerprint, status) VALUES ($1, $2, 'unresolved')`, tenant, testFP); err != nil {
			t.Fatal(err)
		}
	}
	return &ghFixture{s: s, db: db, fake: fake}
}

func (f *ghFixture) create(ctx context.Context, inst int64, repo string, confirm bool) (*connect.Response[issuespb.CreateGitHubIssueResponse], error) {
	return f.s.CreateGitHubIssue(ctx, connect.NewRequest(&issuespb.CreateGitHubIssueRequest{
		Fingerprint: testFP, InstallationId: inst, Repository: repo, Title: "Rate limit on gpt-5.5",
		Body: "Seen 40 times. api_key=sk-proj-abcdefghijklmnopqrstuvwx", ConfirmPublic: confirm,
	}))
}

func (f *ghFixture) link(ctx context.Context, url string) (*connect.Response[issuespb.LinkGitHubIssueResponse], error) {
	return f.s.LinkGitHubIssue(ctx, connect.NewRequest(&issuespb.LinkGitHubIssueRequest{Fingerprint: testFP, Url: url}))
}

func (f *ghFixture) repoCalls(method string) int {
	n := 0
	for _, r := range f.fake.RequestsSnapshot() {
		if r.Method == method && strings.HasPrefix(r.Path, "/repos/") {
			n++
		}
	}
	return n
}

func TestGitHubRPCAuth_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	member := sessionCtx("tA", "u-member", "member")
	viewer := sessionCtx("tA", "u-viewer", "viewer")
	key := apiKeyCtx("tA")
	f.fake.AddItem("acme/api", githubtest.Item{Number: 40, Title: "Existing bug"})

	// No user: every write is refused, whatever the key may otherwise reach.
	_, err := f.create(key, 501, "acme/api", false)
	wantCode(t, err, connect.CodePermissionDenied, "api key create")
	_, err = f.link(key, "https://github.com/acme/api/issues/40")
	wantCode(t, err, connect.CodePermissionDenied, "api key link")
	_, err = f.s.UnlinkGitHubIssue(key, connect.NewRequest(&issuespb.UnlinkGitHubIssueRequest{Id: "00000000-0000-0000-0000-000000000000"}))
	wantCode(t, err, connect.CodePermissionDenied, "api key unlink")
	// A key with a role set is still not a user.
	_, err = f.create(contextkeys.WithUserRole(key, "owner"), 501, "acme/api", false)
	wantCode(t, err, connect.CodePermissionDenied, "api key with a role")

	// A key that carries its creator's user id is still a key: no role.
	userKey := contextkeys.WithUserID(key, "u-member")
	_, err = f.create(userKey, 501, "acme/api", false)
	wantCode(t, err, connect.CodePermissionDenied, "api key with a user id")
	_, err = f.link(contextkeys.WithUserRole(userKey, "owner"), "https://github.com/acme/api/issues/40")
	wantCode(t, err, connect.CodePermissionDenied, "api key with a user id and a role")

	// A person whose role is not recorded: let through on a self-hosted
	// gateway, refused on a managed one.
	noRole := sessionCtx("tA", "u-member", "")
	enterprise.SetManagedGateway(true)
	_, err = f.link(noRole, "https://github.com/acme/api/issues/40")
	enterprise.SetManagedGateway(false)
	wantCode(t, err, connect.CodePermissionDenied, "no role on a managed gateway")
	if r, err := f.link(noRole, "https://github.com/acme/api/issues/40"); err != nil || r.Msg.GetLink().GetNumber() != 40 {
		t.Fatalf("no role on self-hosted: %v %v", r, err)
	}
	var linked []string
	_ = f.db.Select(&linked, `SELECT id::text FROM issue_github_links WHERE number = 40`)
	if len(linked) != 1 {
		t.Fatal("no-role link not stored")
	}
	if _, err := f.s.UnlinkGitHubIssue(noRole, connect.NewRequest(&issuespb.UnlinkGitHubIssueRequest{Id: linked[0]})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`DELETE FROM issue_activity`); err != nil {
		t.Fatal(err)
	}

	// Viewers read, never write.
	_, err = f.create(viewer, 501, "acme/api", false)
	wantCode(t, err, connect.CodePermissionDenied, "viewer create")
	_, err = f.link(viewer, "https://github.com/acme/api/issues/40")
	wantCode(t, err, connect.CodePermissionDenied, "viewer link")
	_, err = f.s.UnlinkGitHubIssue(viewer, connect.NewRequest(&issuespb.UnlinkGitHubIssueRequest{Id: "00000000-0000-0000-0000-000000000000"}))
	wantCode(t, err, connect.CodePermissionDenied, "viewer unlink")
	if f.repoCalls(http.MethodPost) != 0 || f.repoCalls(http.MethodGet) != 1 {
		t.Fatal("a refused write reached GitHub (the one GET is the no-role self-hosted link)")
	}

	for _, c := range []struct {
		name string
		ctx  context.Context
		want bool
	}{{"member", member, true}, {"viewer", viewer, false}, {"api key", key, false}} {
		r, err := f.s.GetGitHubIssueAccess(c.ctx, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{}))
		if err != nil {
			t.Fatalf("%s access: %v", c.name, err)
		}
		if r.Msg.GetCanWrite() != c.want || r.Msg.GetAccess() != issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_READY || len(r.Msg.GetInstallations()) != 2 {
			t.Fatalf("%s access %+v", c.name, r.Msg)
		}
	}

	// A member creates in a private selected repository.
	res, err := f.create(member, 501, "acme/api", false)
	if err != nil {
		t.Fatal(err)
	}
	link := res.Msg.GetLink()
	if link.GetRepository() != "acme/api" || link.GetState() != issuespb.GitHubLinkState_GITHUB_LINK_STATE_OPEN ||
		link.GetKind() != issuespb.GitHubLinkKind_GITHUB_LINK_KIND_ISSUE || !strings.HasPrefix(link.GetUrl(), "https://github.com/acme/api/issues/") {
		t.Fatalf("link %+v", link)
	}
	// The edited body was scrubbed again server-side.
	if it := f.fake.Item("acme/api", int(link.GetNumber())); it == nil || strings.Contains(it.Body, "sk-proj-") || !strings.Contains(it.Body, "Seen 40 times") {
		t.Fatalf("posted body %+v", it)
	}

	// A repository the installation did not select, even one GitHub would
	// let the token read, is refused before any API call.
	before := f.repoCalls(http.MethodPost)
	_, err = f.create(member, 501, "acme/other", true)
	wantCode(t, err, connect.CodePermissionDenied, "unselected repo create")
	_, err = f.create(member, 501, "acme/infra", false) // 601's, not 501's
	wantCode(t, err, connect.CodePermissionDenied, "another installation's repo")
	_, err = f.link(member, "https://github.com/torvalds/linux/issues/1")
	wantCode(t, err, connect.CodePermissionDenied, "unselected repo link")
	if f.repoCalls(http.MethodPost) != before {
		t.Fatal("an unselected repository reached GitHub")
	}

	// A public repository needs confirmation.
	_, err = f.create(member, 501, "acme/site", false)
	wantCode(t, err, connect.CodeFailedPrecondition, "public without confirm")
	if _, err := f.create(member, 501, "acme/site", true); err != nil {
		t.Fatalf("public with confirm: %v", err)
	}

	// Bad input.
	_, err = f.create(member, 501, "acme/../api", false)
	wantCode(t, err, connect.CodeInvalidArgument, "bad repo name")
	_, err = f.link(member, "https://github.com.evil.com/acme/api/issues/40")
	wantCode(t, err, connect.CodeInvalidArgument, "bad url")
	_, err = f.link(member, "https://github.com/acme/api/issues/404")
	wantCode(t, err, connect.CodeNotFound, "missing item")

	// Another workspace reaches none of tA's installations or links.
	otherMember := sessionCtx("tB", "u-member", "owner")
	_, err = f.create(otherMember, 501, "acme/api", false)
	wantCode(t, err, connect.CodeNotFound, "tB uses tA's installation")
	_, err = f.s.UnlinkGitHubIssue(otherMember, connect.NewRequest(&issuespb.UnlinkGitHubIssueRequest{Id: link.GetId()}))
	wantCode(t, err, connect.CodeNotFound, "tB unlinks tA's link")
	if r, err := f.s.GetGitHubIssueAccess(otherMember, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{})); err != nil ||
		r.Msg.GetAccess() != issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_NOT_INSTALLED {
		t.Fatalf("tB access %v %v", r, err)
	}

	// The owner of the link's workspace unlinks it; the timeline records
	// create and unlink with the URL.
	if _, err := f.s.UnlinkGitHubIssue(member, connect.NewRequest(&issuespb.UnlinkGitHubIssueRequest{Id: link.GetId()})); err != nil {
		t.Fatal(err)
	}
	var notes []string
	if err := f.db.Select(&notes, `SELECT action || ' ' || note FROM issue_activity WHERE tenant_id = 'tA' AND fingerprint = $1 ORDER BY id`, testFP); err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 || !strings.HasPrefix(notes[0], "github_created https://github.com/acme/api/issues/") ||
		!strings.HasPrefix(notes[2], "github_unlinked "+link.GetUrl()) {
		t.Fatalf("activity %v", notes)
	}
}

func TestGitHubChoosesAppByInstallation_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	member := sessionCtx("tA", "u-member", "member")
	if _, err := f.create(member, 501, "acme/api", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.create(member, 601, "acme/infra", false); err != nil {
		t.Fatal(err)
	}
	mintedBy := map[string]int64{}
	for _, r := range f.fake.RequestsSnapshot() {
		if strings.HasSuffix(r.Path, "/access_tokens") {
			mintedBy[r.Path] = r.AppID
		}
		if r.Method == http.MethodPost && r.Path == "/repos/acme/api/issues" && r.InstallationID != 501 {
			t.Fatalf("acme/api created with installation %d", r.InstallationID)
		}
		if r.Method == http.MethodPost && r.Path == "/repos/acme/infra/issues" && r.InstallationID != 601 {
			t.Fatalf("acme/infra created with installation %d", r.InstallationID)
		}
	}
	// 501 is the shared App's installation even though tA has its own App:
	// the App is the installation's, never "the tenant's current App".
	if mintedBy["/app/installations/501/access_tokens"] != 11 || mintedBy["/app/installations/601/access_tokens"] != 22 {
		t.Fatalf("tokens minted by %v", mintedBy)
	}
}

func TestGitHubManagedInstanceResolvesItsOrg_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	f.fake.AddItem("acme/api", githubtest.Item{Number: 12, Title: "Fix retries", PullRequest: true, Merged: true, State: "closed"})

	// inst-1: the gateway's cookie auth recorded the instance's organization.
	inst1 := contextkeys.WithRequestInstanceScope(sessionCtx("inst-1", "u-member", "member"),
		contextkeys.RequestInstanceScope{InstanceID: "inst-1", OrganizationID: "tA", OrganizationSlug: "acme"})
	r, err := f.s.GetGitHubIssueAccess(inst1, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{}))
	if err != nil || len(r.Msg.GetInstallations()) != 2 {
		t.Fatalf("inst-1 access %v %v", r, err)
	}
	res, err := f.link(inst1, "https://github.com/acme/api/pull/12")
	if err != nil {
		t.Fatal(err)
	}
	if l := res.Msg.GetLink(); l.GetKind() != issuespb.GitHubLinkKind_GITHUB_LINK_KIND_PULL_REQUEST || l.GetState() != issuespb.GitHubLinkState_GITHUB_LINK_STATE_MERGED || l.GetTitle() != "Fix retries" {
		t.Fatalf("pr link %+v", l)
	}
	again, err := f.link(inst1, "https://github.com/acme/api/pull/12")
	if err != nil || !again.Msg.GetAlreadyLinked() {
		t.Fatalf("relink %v %v", again, err)
	}
	// Links are the instance's (the issues tenant), not the organization's.
	var tenants []string
	_ = f.db.Select(&tenants, `SELECT tenant_id FROM issue_github_links`)
	if len(tenants) != 1 || tenants[0] != "inst-1" {
		t.Fatalf("link tenants %v", tenants)
	}

	// inst-2: nothing in the context names the organization; the instance
	// resolver does.
	inst2 := sessionCtx("inst-2", "u-member", "member")
	r, err = f.s.GetGitHubIssueAccess(inst2, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{}))
	if err != nil || len(r.Msg.GetInstallations()) != 2 {
		t.Fatalf("inst-2 access %v %v", r, err)
	}
	// An unrelated instance resolves to itself and sees nothing.
	r, err = f.s.GetGitHubIssueAccess(sessionCtx("inst-9", "u-member", "member"), connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{}))
	if err != nil || r.Msg.GetAccess() != issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_NOT_INSTALLED {
		t.Fatalf("inst-9 access %v %v", r, err)
	}
}

func TestGitHubDetailRefreshIsReadOnly_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	member := sessionCtx("tA", "u-member", "member")
	f.fake.AddItem("acme/api", githubtest.Item{Number: 40, Title: "Existing bug"})
	res, err := f.link(member, "https://github.com/acme/api/issues/40")
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.GetLink().GetId()
	f.fake.Lock()
	f.fake.Items["acme/api"][40].State = "closed"
	f.fake.Items["acme/api"][40].StateReason = "completed"
	f.fake.Unlock()

	// Read within 5 minutes of the link: the stored state, no GitHub call.
	reads := func() int { return f.repoCalls(http.MethodGet) }
	n := reads()
	links := f.s.gh.DetailLinks(member, "tA", testFP)
	if len(links) != 1 || links[0].State != issuepkg.GitHubStateOpen || reads() != n {
		t.Fatalf("fresh link refreshed: %+v", links)
	}
	// Older than 5 minutes: refreshed once.
	if _, err := f.db.Exec(`UPDATE issue_github_links SET last_synced_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	links = f.s.gh.DetailLinks(member, "tA", testFP)
	if len(links) != 1 || links[0].State != issuepkg.GitHubStateClosed || links[0].StateReason != "completed" {
		t.Fatalf("stale link not refreshed: %+v", links)
	}
	// Another tenant's detail never touches it.
	if other := f.s.gh.DetailLinks(sessionCtx("tB", "u", "owner"), "tB", testFP); len(other) != 0 {
		t.Fatalf("tB sees %v", other)
	}
	// Closing on GitHub does not resolve the Everstack issue in phase 3.
	var changed int
	_ = f.db.Get(&changed, `SELECT count(*) FROM issue_states WHERE status <> 'unresolved'`)
	if changed != 0 {
		t.Fatal("a GitHub state change wrote Everstack triage state")
	}
	// A link whose installation moved to another App is not refreshed with
	// the new one.
	if _, err := f.db.Exec(`UPDATE issue_github_links SET last_synced_at = NOW() - INTERVAL '10 minutes', app_id = 99 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	f.fake.Lock()
	f.fake.Items["acme/api"][40].State = "open"
	f.fake.Unlock()
	// Past the per-link attempt throttle, so only the App check stops it.
	later := time.Now().Add(6 * time.Minute)
	f.s.gh.SetNow(func() time.Time { return later })
	n = reads()
	links = f.s.gh.DetailLinks(member, "tA", testFP)
	if links[0].State != issuepkg.GitHubStateClosed || reads() != n {
		t.Fatalf("refreshed through another App: %+v", links)
	}
	// Back on its own App it refreshes again.
	if _, err := f.db.Exec(`UPDATE issue_github_links SET app_id = 11 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	later = later.Add(6 * time.Minute)
	if links = f.s.gh.DetailLinks(member, "tA", testFP); links[0].State != issuepkg.GitHubStateOpen {
		t.Fatalf("not refreshed on its own App: %+v", links)
	}
}

func TestGitHubWriteGuards_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	member := sessionCtx("tA", "u-member", "member")
	viewer := sessionCtx("tA", "u-viewer", "viewer")

	// A fingerprint with no issue behind it is refused before GitHub.
	_, err := f.s.LinkGitHubIssue(member, connect.NewRequest(&issuespb.LinkGitHubIssueRequest{Fingerprint: "ffff", Url: "https://github.com/acme/api/issues/1"}))
	wantCode(t, err, connect.CodeNotFound, "link to a missing issue")
	_, err = f.s.CreateGitHubIssue(member, connect.NewRequest(&issuespb.CreateGitHubIssueRequest{Fingerprint: "ffff", InstallationId: 501, Repository: "acme/api", Title: "t", Body: "b"}))
	wantCode(t, err, connect.CodeNotFound, "create for a missing issue")

	// The repository picker is for writers.
	_, err = f.s.ListGitHubIssueRepositories(viewer, connect.NewRequest(&issuespb.ListGitHubIssueRepositoriesRequest{InstallationId: 501}))
	wantCode(t, err, connect.CodePermissionDenied, "viewer lists repositories")
	if r, err := f.s.ListGitHubIssueRepositories(member, connect.NewRequest(&issuespb.ListGitHubIssueRepositoriesRequest{InstallationId: 501})); err != nil || len(r.Msg.GetRepositories()) != 2 {
		t.Fatalf("member lists %v %v", r, err)
	}

	// A viewer's refresh is ignored: GitHub is not asked again.
	if _, err := f.s.GetGitHubIssueAccess(member, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{})); err != nil {
		t.Fatal(err)
	}
	appReads := func() int {
		n := 0
		for _, r := range f.fake.RequestsSnapshot() {
			if r.Path == "/app" {
				n++
			}
		}
		return n
	}
	before := appReads()
	if _, err := f.s.GetGitHubIssueAccess(viewer, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{Refresh: true})); err != nil {
		t.Fatal(err)
	}
	if appReads() != before {
		t.Fatal("a viewer's refresh reached GitHub")
	}
	if _, err := f.s.GetGitHubIssueAccess(member, connect.NewRequest(&issuespb.GetGitHubIssueAccessRequest{Refresh: true})); err != nil {
		t.Fatal(err)
	}
	if appReads() == before {
		t.Fatal("a writer's refresh did not reach GitHub")
	}

	// At the link cap, create refuses before anything exists on GitHub.
	for i := 1; i <= issuepkg.MaxGitHubLinksPerIssue; i++ {
		if _, err := f.db.Exec(`INSERT INTO issue_github_links (id, tenant_id, fingerprint, installation_id, app_id, repository_id,
			repository_full_name, issue_id, number, kind, url, state) VALUES (gen_random_uuid(), 'tA', $1, 501, 11, 1, 'acme/api', $2, $3, 'issue', 'u', 'open')`,
			testFP, int64(5000+i), 5000+i); err != nil {
			t.Fatal(err)
		}
	}
	posts := f.repoCalls(http.MethodPost)
	_, err = f.create(member, 501, "acme/api", false)
	wantCode(t, err, connect.CodeFailedPrecondition, "create at the cap")
	if f.repoCalls(http.MethodPost) != posts {
		t.Fatal("an issue was created on GitHub at the cap")
	}
}

// A link is one GitHub item, by GitHub's id. When its repository and
// number come to answer with another item, the link is marked moved, keeps
// its last state, and is not read again.
func TestGitHubLinkMoved_Postgres(t *testing.T) {
	f := newGitHubFixture(t)
	member := sessionCtx("tA", "u-member", "member")
	f.fake.AddItem("acme/api", githubtest.Item{Number: 40, Title: "Existing bug"})
	res, err := f.link(member, "https://github.com/acme/api/issues/40")
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.GetLink().GetId()
	f.fake.Lock()
	f.fake.Items["acme/api"][40].ID = 123456789
	f.fake.Items["acme/api"][40].State = "closed"
	f.fake.Unlock()
	if _, err := f.db.Exec(`UPDATE issue_github_links SET last_synced_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	links := f.s.gh.DetailLinks(member, "tA", testFP)
	if len(links) != 1 || links[0].StateReason != issuepkg.GitHubReasonMoved || links[0].State != issuepkg.GitHubStateOpen {
		t.Fatalf("moved link %+v", links)
	}
	later := time.Now().Add(time.Hour)
	f.s.gh.SetNow(func() time.Time { return later })
	n := f.repoCalls(http.MethodGet)
	if links = f.s.gh.DetailLinks(member, "tA", testFP); links[0].StateReason != issuepkg.GitHubReasonMoved || f.repoCalls(http.MethodGet) != n {
		t.Fatalf("a moved link was read again: %+v", links)
	}
	// The new item at that number is a different GitHub item: it links
	// separately.
	again, err := f.link(member, "https://github.com/acme/api/issues/40")
	if err != nil || again.Msg.GetAlreadyLinked() || again.Msg.GetLink().GetId() == id {
		t.Fatalf("relink of the new item %v %v", again, err)
	}
}
