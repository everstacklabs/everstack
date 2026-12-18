package sandbox

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/github"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

func gitPlanContext(ctx context.Context, id, tier string) context.Context {
	return tenant.WithConfig(ctx, &tenant.Config{InstanceID: id, PlanTier: &tier})
}

// testPrivateRepoPolicy stands in for gitplan.ForTenant, which this package
// cannot import: paid tiers from the request's tenant config may fetch
// private repositories.
func testPrivateRepoPolicy(ctx context.Context, _ string) bool {
	cfg := tenant.ConfigFromContext(ctx)
	if cfg == nil || cfg.PlanTier == nil {
		return false
	}
	switch *cfg.PlanTier {
	case "basic", "pro", "enterprise":
		return true
	}
	return false
}

func TestSandboxPrivateRepoPlan(t *testing.T) {
	m := &SandboxManager{}
	if access, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "instance", "free"), "instance", "acme/source", 0); err != nil || access != nil {
		t.Fatalf("public checkout must not require a plan or GitHub App: %v", err)
	}
}

func TestSandboxGitRepositoryScopesTenantAndCredentials(t *testing.T) {
	const token = "ghs_checkout_token"
	var mints atomic.Int32
	var wrongRepo, public, missingVisibility, privateHidden, sizeLookup atomic.Bool
	const repo = "acme/source"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/"+repo:
			if sizeLookup.Load() {
				if r.Header.Get("Authorization") != "Bearer "+token {
					t.Error("private repository size lookup must use the scoped credential")
				}
				_, _ = w.Write([]byte(`{"full_name":"acme/source","private":true,"size":2048}`))
				return
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("visibility lookup exposed credentials")
			}
			switch {
			case privateHidden.Load():
				w.WriteHeader(http.StatusNotFound)
			case missingVisibility.Load():
				_, _ = w.Write([]byte(`{"full_name":"acme/source"}`))
			case public.Load():
				_, _ = w.Write([]byte(`{"full_name":"acme/source","private":false,"size":2048}`))
			default:
				_, _ = w.Write([]byte(`{"full_name":"acme/source","private":true}`))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/42/access_tokens":
			mints.Add(1)
			var body struct {
				Repositories []string          `json:"repositories"`
				Permissions  map[string]string `json:"permissions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
				len(body.Repositories) != 1 || body.Repositories[0] != "source" ||
				len(body.Permissions) != 1 || body.Permissions["contents"] != "read" ||
				!strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
				t.Error("expected a JWT and a single read-only repository scope")
			}
			repository := repo
			if wrongRepo.Load() {
				repository = "someone-else/source"
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token": token, "expires_at": time.Now().Add(time.Hour),
				"repositories": []github.Repository{{FullName: repository}},
				"permissions":  map[string]string{"contents": "read", "metadata": "read"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/installation/token":
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("cleanup must use the scoped credential")
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	t.Setenv("EVS_GITHUB_API_URL", server.URL)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	app, err := github.NewApp(1, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), "")
	if err != nil {
		t.Fatal(err)
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &SandboxManager{db: sqlx.NewDb(db, "sqlmock"), githubApp: app, privateRepoPolicy: testPrivateRepoPolicy}
	m.SetGitHubTenantKeyResolver(func(_ context.Context, id string) string {
		if id == "inst-a" {
			return "org-a"
		}
		return id
	})
	const query = "WHERE installation_id = $1 AND tenant_id = $2 AND status = 'active'"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), "inst-b").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if _, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-b", "basic"), "inst-b", repo, 42); !errors.Is(err, github.ErrRepositoryAccess) {
		t.Fatalf("cross-tenant installation: %v", err)
	}
	if mints.Load() != 0 {
		t.Fatal("foreign installation reached GitHub")
	}

	// A verified request's organization comes from authenticated context,
	// independent of the background mapping from the persisted instance.
	ctx := gitPlanContext(t.Context(), "inst-a", "basic")
	ctx = tenant.WithConfig(ctx, &tenant.Config{InstanceID: "inst-a", OrganizationID: "org-from-context", PlanTier: tenant.ConfigFromContext(ctx).PlanTier})
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithAPIKeyHash(contextkeys.WithTenantID(ctx, "inst-a"), "key"))
	expectOwner := func(org string) {
		mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), org).
			WillReturnRows(sqlmock.NewRows([]string{"account_login", "app_id"}).AddRow("acme", 1))
	}
	public.Store(true)
	for _, tier := range []string{"free", "unknown"} {
		expectOwner("org-a")
		access, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-a", tier), "inst-a", repo, 42)
		if err != nil || access != nil {
			t.Fatalf("public repository should clone anonymously on %s: %v", tier, err)
		}
	}
	public.Store(false)
	for _, tier := range []string{"free", "unknown"} {
		expectOwner("org-a")
		if access, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-a", tier), "inst-a", repo, 42); access != nil || !errors.Is(err, ErrPrivateRepoPlan) {
			t.Fatalf("private repository on %s: %v", tier, err)
		}
	}
	privateHidden.Store(true)
	expectOwner("org-a")
	if access, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-a", "free"), "inst-a", repo, 42); access != nil || !errors.Is(err, ErrPrivateRepoPlan) {
		t.Fatalf("repository hidden from anonymous requests: %v", err)
	}
	privateHidden.Store(false)
	missingVisibility.Store(true)
	expectOwner("org-a")
	if access, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-a", "free"), "inst-a", repo, 42); access != nil || !errors.Is(err, github.ErrRepositoryAccess) {
		t.Fatalf("unconfirmed visibility should fail closed: %v", err)
	}
	if mints.Load() != 0 {
		t.Fatal("ineligible checkout used installation credentials")
	}

	expectOwner("org-from-context")
	access, err := m.OpenGitHubRepository(ctx, "inst-a", repo, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer access.Close(ctx)
	url, err := GitHubCloneURL(repo)
	if err != nil {
		t.Fatal(err)
	}
	pub := guestGitCloneRequest(url, "", 500)
	if pub.Env != nil || !pub.SilentLog || !strings.Contains(strings.Join(pub.Command, " "), "/workspace/repo") ||
		pub.Command[len(pub.Command)-3] != url || pub.Command[len(pub.Command)-2] != "" {
		t.Fatalf("bad public Firecracker clone command: %q", pub.Command)
	}
	t.Run("gateway checkout transfers only the tree", func(t *testing.T) {
		assertHostGitTransfer(t, access, token)
	})

	t.Run("Firecracker preflight and cleanup", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("TMPDIR", dir)
		t.Setenv("EVS_SANDBOX_GIT_MAX_REPO_MB", "1")
		guest := &gitTreeGuest{t: t, token: token}
		runtime := &SandboxManager{backend: guest}
		sizeLookup.Store(true)
		defer sizeLookup.Store(false)
		var output []string
		record := func(line string) { output = append(output, line) }
		if _, err := runtime.CheckoutAuthenticatedGitHubRelease(t.Context(), "inst-a", "id", "/workspace/release", url, "main", access, record); !errors.Is(err, ErrGitImportFailed) {
			t.Fatalf("oversize preflight: %v", err)
		}
		if len(output) != 0 || len(guest.requests) != 0 {
			t.Fatal("oversize repository reached checkout or guest transfer")
		}

		// Permit the metadata lookup and force a fetch failure after git init.
		// Plain HTTP must be refused by Git before reaching the test server.
		t.Setenv("EVS_SANDBOX_GIT_MAX_REPO_MB", "3")
		if _, err := runtime.copyAuthenticatedCheckout(t.Context(), "inst-a", "id", "/workspace/release", server.URL+"/source.git", "main", access, true, record); !errors.Is(err, ErrGitImportFailed) {
			t.Fatalf("disallowed transport: %v", err)
		}
		if !strings.Contains(strings.Join(output, "\n"), "transport 'http' not allowed") {
			t.Fatalf("expected Git to forbid plain HTTP: %q", output)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("partial checkout survived the failure: %v %v", entries, err)
		}
		if len(guest.requests) != 0 {
			t.Fatal("failed checkout reached guest transfer")
		}
	})

	t.Run("Docker size preflight", func(t *testing.T) {
		t.Setenv("EVS_SANDBOX_GIT_MAX_REPO_MB", "1")
		m.backend = &gitImportGuardBackend{name: "docker"}
		m.globalConfig.DataDir = t.TempDir()
		cfg := SandboxConfig{GitRepoURL: repo, GitInstallationID: 42}
		sizeLookup.Store(true)
		expectOwner("org-a")
		_, _, _, err := m.cloneRepo(gitPlanContext(t.Context(), "inst-a", "basic"), "oversize-private", "inst-a", cfg)
		if err == nil || !strings.Contains(err.Error(), "repository size (2048 KB) exceeds limit (1024 KB)") {
			t.Fatalf("private clone did not enforce the size preflight: %v", err)
		}
		sizeLookup.Store(false)
		missingVisibility.Store(false)
		public.Store(true)
		expectOwner("org-a")
		_, _, _, err = m.cloneRepo(gitPlanContext(t.Context(), "inst-a", "free"), "oversize-public", "inst-a", cfg)
		if err == nil || !strings.Contains(err.Error(), "repository size (2048 KB) exceeds limit (1024 KB)") {
			t.Fatalf("public clone did not enforce the size preflight: %v", err)
		}
		for _, id := range []string{"oversize-private", "oversize-public"} {
			if _, err := os.Stat(filepath.Join(m.dataDir(), id)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("size preflight reached clone setup for %s: %v", id, err)
			}
		}
	})

	expectOwner("org-a")
	wrongRepo.Store(true)
	if _, err := m.OpenGitHubRepository(gitPlanContext(t.Context(), "inst-a", "pro"), "inst-a", "acme/source", 42); !errors.Is(err, github.ErrRepositoryAccess) {
		t.Fatalf("unexpected repository in returned token: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type gitImportGuardBackend struct {
	Backend
	name  string
	calls int
}

func (b *gitImportGuardBackend) Name() string { return b.name }

func (b *gitImportGuardBackend) RunnerCapabilities() RunnerCapabilities {
	return RunnerCapabilities{Features: RunnerFeatures{GitImport: true}}
}

func (b *gitImportGuardBackend) Exec(context.Context, string, ExecRequest) (*ExecResult, error) {
	b.calls++
	return &ExecResult{}, nil
}

func TestSandboxGitCredentialTransportAllowlist(t *testing.T) {
	for _, backend := range []string{"firecracker", "firecracker-agent", "docker", "kubernetes", "future-backend"} {
		t.Run(backend, func(t *testing.T) {
			b := &gitImportGuardBackend{name: backend}
			m := &SandboxManager{backend: b}
			wantGuest := backend == "firecracker" || backend == "firecracker-agent"
			_, err := m.execWithGitCredentialGuard(t.Context(), "sbx", ExecRequest{
				Env: map[string]string{"EVS_GIT_HTTP_HEADER": "test-credential"},
			})
			if wantGuest && (err != nil || b.calls != 1) {
				t.Fatalf("approved guest transport: %v, calls=%d", err, b.calls)
			}
			if !wantGuest && (!errors.Is(err, ErrUnsupportedBackend) || b.calls != 0) {
				t.Fatalf("unapproved guest transport: %v, calls=%d", err, b.calls)
			}
			if got := m.supportsGitImport(); got != (wantGuest || backend == "docker") {
				t.Fatalf("sandbox import availability for %q: %v", backend, got)
			}
		})
	}
}
