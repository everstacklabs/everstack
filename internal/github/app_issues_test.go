package github_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/github/githubtest"
)

func newFakeApp(t *testing.T, fake *githubtest.Server, appID int64) *github.App {
	t.Helper()
	app, err := github.NewApp(appID, githubtest.KeyPEM(), "whsec")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetAPIBaseURL(fake.URL); err != nil {
		t.Fatal(err)
	}
	return app
}

func setupFake(t *testing.T) (*githubtest.Server, *github.App) {
	t.Helper()
	fake := githubtest.New()
	t.Cleanup(fake.Close)
	fake.Apps[11] = &githubtest.App{ID: 11, Slug: "acme-everstack", Owner: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write", "metadata": "read"}, Events: []string{"issues"}}
	fake.Installations[501] = &githubtest.Installation{ID: 501, AppID: 11, Account: githubtest.Account{Login: "acme", Type: "Organization"},
		Permissions: map[string]string{"issues": "write"},
		Repos: []githubtest.Repo{
			{ID: 1, Name: "api", FullName: "acme/api", Private: true},
			{ID: 2, Name: "web.site", FullName: "acme/web.site"},
		}}
	return fake, newFakeApp(t, fake, 11)
}

func TestAppReadsAppAndInstallation(t *testing.T) {
	fake, app := setupFake(t)
	ctx := context.Background()
	info, err := app.GetApp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Slug != "acme-everstack" || info.Owner.Login != "acme" || info.Permissions["issues"] != "write" {
		t.Fatalf("app %+v", info)
	}
	inst, err := app.GetInstallationInfo(ctx, 501)
	if err != nil || inst.Permissions["issues"] != "write" || inst.Account.Login != "acme" {
		t.Fatalf("installation %+v %v", inst, err)
	}
	// Another App's installation is not visible to this App.
	if _, err := app.GetInstallationInfo(ctx, 999); github.StatusOf(err) != http.StatusNotFound {
		t.Fatalf("unknown installation: %v", err)
	}
	for _, r := range fake.RequestsSnapshot() {
		if r.AppID != 11 {
			t.Fatalf("App call %s signed as %d", r.Path, r.AppID)
		}
	}
}

func TestAppSelectedRepositoriesPaginates(t *testing.T) {
	fake, app := setupFake(t)
	fake.Lock()
	repos := []githubtest.Repo{}
	for i := 0; i < 230; i++ {
		repos = append(repos, githubtest.Repo{ID: int64(100 + i), Name: "r", FullName: "acme/r" + strings.Repeat("x", i%5) + string(rune('a'+i%26))})
	}
	fake.Installations[501].Repos = repos
	fake.Unlock()
	got, truncated, err := app.ListSelectedRepositories(context.Background(), 501, 1000)
	if err != nil || truncated || len(got) != 230 {
		t.Fatalf("got %d truncated=%v err=%v", len(got), truncated, err)
	}
	got, truncated, err = app.ListSelectedRepositories(context.Background(), 501, 150)
	if err != nil || !truncated || len(got) != 150 {
		t.Fatalf("capped: got %d truncated=%v err=%v", len(got), truncated, err)
	}
}

func TestAppCreateAndReadIssues(t *testing.T) {
	fake, app := setupFake(t)
	ctx := context.Background()
	created, err := app.CreateIssue(ctx, 501, "acme", "api", "Rate limit", "body")
	if err != nil {
		t.Fatal(err)
	}
	if created.Number != 1 || created.State != "open" || created.ID <= 0 {
		t.Fatalf("created %+v", created)
	}
	if it := fake.Item("acme/api", 1); it == nil || it.Title != "Rate limit" || it.Body != "body" {
		t.Fatalf("stored %+v", it)
	}

	fake.AddItem("acme/api", githubtest.Item{Number: 7, Title: "Fix retries", PullRequest: true, Merged: true, State: "closed"})
	got, err := app.GetIssue(ctx, 501, "acme", "api", 7)
	if err != nil || got.PullRequest == nil || got.PullRequest.MergedAt == nil {
		t.Fatalf("pr via issues %+v %v", got, err)
	}
	pr, err := app.GetPullRequest(ctx, 501, "acme", "api", 7)
	if err != nil || !pr.Merged || pr.State != "closed" {
		t.Fatalf("pr %+v %v", pr, err)
	}
	if _, err := app.GetPullRequest(ctx, 501, "acme", "api", 1); github.StatusOf(err) != http.StatusNotFound {
		t.Fatalf("an issue is not a pull request: %v", err)
	}
	// Dots in a repository name reach GitHub as they are, escaped where
	// needed; the path never changes shape.
	if _, err := app.GetIssue(ctx, 501, "acme", "web.site", 3); github.StatusOf(err) != http.StatusNotFound {
		t.Fatalf("missing issue: %v", err)
	}
	var sawDot bool
	for _, r := range fake.RequestsSnapshot() {
		if r.Path == "/repos/acme/web.site/issues/3" {
			sawDot = true
		}
	}
	if !sawDot {
		t.Fatalf("requests %+v", fake.RequestsSnapshot())
	}
}

func TestAppRefusesBadNamesBeforeCalling(t *testing.T) {
	fake, app := setupFake(t)
	ctx := context.Background()
	bad := [][2]string{
		{"acme", ".."}, {"acme", "."}, {"..", "api"}, {"acme/x", "api"}, {"acme", "api/issues"},
		{"acme", "a%2Fb"}, {"-acme", "api"}, {"acme", ""}, {"", "api"}, {"acme", "api?x=1"},
		{"acme", "api#frag"}, {strings.Repeat("a", 40), "api"}, {"acme", strings.Repeat("r", 101)},
	}
	for _, b := range bad {
		if _, err := app.GetIssue(ctx, 501, b[0], b[1], 1); err == nil {
			t.Fatalf("%q/%q accepted", b[0], b[1])
		}
		if _, err := app.CreateIssue(ctx, 501, b[0], b[1], "t", "b"); err == nil {
			t.Fatalf("create %q/%q accepted", b[0], b[1])
		}
	}
	for _, r := range fake.RequestsSnapshot() {
		if strings.HasPrefix(r.Path, "/repos/") {
			t.Fatalf("a bad name reached GitHub: %s", r.Path)
		}
	}
	if _, err := app.GetIssue(ctx, 501, "acme", "api", 0); err == nil {
		t.Fatal("number 0 accepted")
	}
}

func TestAppMalformedResponses(t *testing.T) {
	fake, app := setupFake(t)
	ctx := context.Background()
	cases := []struct {
		prefix, body string
		call         func() error
	}{
		{"/app", `{"id": "eleven"`, func() error { _, err := app.GetApp(ctx); return err }},
		{"/app", `{"slug": "no-id"}`, func() error { _, err := app.GetApp(ctx); return err }},
		{"/repos/acme/api/issues/5", `[]`, func() error { _, err := app.GetIssue(ctx, 501, "acme", "api", 5); return err }},
		{"/repos/acme/api/issues/5", `{"id": 3, "number": 6, "state": "open"}`, func() error { _, err := app.GetIssue(ctx, 501, "acme", "api", 5); return err }},
		{"/repos/acme/api/issues/5", `{"id": 3, "number": 5, "state": "weird"}`, func() error { _, err := app.GetIssue(ctx, 501, "acme", "api", 5); return err }},
		{"/repos/acme/api/issues", `{"number": 1}`, func() error { _, err := app.CreateIssue(ctx, 501, "acme", "api", "t", "b"); return err }},
		{"/repos/acme/api/pulls/5", `{"id": 1, "number": 5}`, func() error { _, err := app.GetPullRequest(ctx, 501, "acme", "api", 5); return err }},
		{"/installation/repositories", `{"repositories": [{"id": 0}]}`, func() error { _, _, err := app.ListSelectedRepositories(ctx, 501, 10); return err }},
	}
	for _, c := range cases {
		fake.Lock()
		fake.Malformed = map[string]string{c.prefix: c.body}
		fake.Unlock()
		if err := c.call(); !errors.Is(err, github.ErrMalformedResponse) {
			t.Fatalf("%s %s: want malformed, got %v", c.prefix, c.body, err)
		}
	}
}

func TestAppRetriesOnceWithFreshToken(t *testing.T) {
	fake, app := setupFake(t)
	ctx := context.Background()
	if _, err := app.GetIssue(ctx, 501, "acme", "api", 9); github.StatusOf(err) != http.StatusNotFound {
		t.Fatal(err)
	}
	fake.Lock()
	fake.Fail = map[string]int{"/repos/acme/api/issues": http.StatusForbidden}
	fake.Unlock()
	_, err := app.CreateIssue(ctx, 501, "acme", "api", "t", "b")
	if github.StatusOf(err) != http.StatusForbidden {
		t.Fatalf("want 403, got %v", err)
	}
	mints, creates := 0, 0
	for _, r := range fake.RequestsSnapshot() {
		if strings.HasSuffix(r.Path, "/access_tokens") {
			mints++
		}
		if r.Method == http.MethodPost && r.Path == "/repos/acme/api/issues" {
			creates++
		}
	}
	if mints != 2 || creates != 2 {
		t.Fatalf("mints %d creates %d: a 403 retries once with a new token", mints, creates)
	}
}

func TestAPIBaseURLValidation(t *testing.T) {
	app, err := github.NewApp(1, githubtest.KeyPEM(), "s")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ftp://x", "https://", "https://u:p@x", "https://x/?q=1", "https://x/#f", "not a url",
		"http://api.github.com", "http://10.0.0.5:8080", "http://evil.example"} {
		if err := app.SetAPIBaseURL(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	for _, good := range []string{"https://ghe.example.com/api/v3/", "http://127.0.0.1:39555", "http://localhost:9000", "http://[::1]:8080"} {
		if err := app.SetAPIBaseURL(good); err != nil {
			t.Fatalf("%q: %v", good, err)
		}
	}
}

func TestSplitFullName(t *testing.T) {
	for _, ok := range []string{"acme/api", "a/b.c", "a-b/c_d", "A1/x"} {
		if _, _, err := github.SplitFullName(ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"acme", "acme/api/x", "/api", "acme/", "acme/..", "acme/.", "ac me/api", "acme/a b", "acme%2Fapi"} {
		if _, _, err := github.SplitFullName(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

// A 403 that is GitHub's rate limit is not a stale token: no retry, no new
// token, and the error says it was rate limited.
func TestAppDoesNotRetryRateLimited403(t *testing.T) {
	for _, hdr := range []map[string]string{{"X-RateLimit-Remaining": "0"}, {"Retry-After": "60"}} {
		fake, app := setupFake(t)
		ctx := context.Background()
		if _, err := app.GetIssue(ctx, 501, "acme", "api", 9); github.StatusOf(err) != http.StatusNotFound {
			t.Fatal(err)
		}
		fake.Lock()
		fake.Fail = map[string]int{"/repos/acme/api/issues": http.StatusForbidden}
		fake.FailHeaders = map[string]map[string]string{"/repos/acme/api/issues": hdr}
		fake.Unlock()
		_, err := app.CreateIssue(ctx, 501, "acme", "api", "t", "b")
		var apiErr *github.APIError
		if !errors.As(err, &apiErr) || !apiErr.RateLimited {
			t.Fatalf("%v: want a rate-limited error, got %v", hdr, err)
		}
		mints, creates := 0, 0
		for _, r := range fake.RequestsSnapshot() {
			if strings.HasSuffix(r.Path, "/access_tokens") {
				mints++
			}
			if r.Method == http.MethodPost && r.Path == "/repos/acme/api/issues" {
				creates++
			}
		}
		if mints != 1 || creates != 1 {
			t.Fatalf("%v: mints %d creates %d, want 1 and 1", hdr, mints, creates)
		}
	}
}
