package sandbox

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/github"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

func gitPlanContext(ctx context.Context, id, tier string) context.Context {
	return tenant.WithConfig(ctx, &tenant.Config{InstanceID: id, PlanTier: &tier})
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
	var wrongRepo, public, missingVisibility, privateHidden atomic.Bool
	const repo = "acme/source"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/"+repo:
			if r.Header.Get("Authorization") != "" {
				t.Error("visibility lookup exposed credentials")
			}
			switch {
			case privateHidden.Load():
				w.WriteHeader(http.StatusNotFound)
			case missingVisibility.Load():
				_, _ = w.Write([]byte(`{"full_name":"acme/source"}`))
			case public.Load():
				_, _ = w.Write([]byte(`{"full_name":"acme/source","private":false}`))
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
	m := &SandboxManager{db: sqlx.NewDb(db, "sqlmock"), githubApp: app}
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
	pub := guestGitCloneRequest(nil, url, "", 500)
	priv := guestGitCloneRequest(access, url, "main", 500)
	if pub.Env != nil || !pub.SilentLog || !strings.Contains(strings.Join(pub.Command, " "), "/workspace/repo") ||
		pub.Command[len(pub.Command)-3] != url || pub.Command[len(pub.Command)-2] != "" {
		t.Fatalf("bad public Firecracker clone command: %q", pub.Command)
	}
	for _, req := range []ExecRequest{priv, GitHubReleaseCheckout(access, "/workspace/release", url, "main")} {
		args := strings.Join(req.Command, " ")
		header := req.Env["EVS_GIT_HTTP_HEADER"]
		if header == "" || strings.Contains(args, token) || strings.Contains(args, header) || !req.SilentLog {
			t.Fatal("credential appeared in recorded arguments or enabled output logging")
		}
		result, err := req.ScrubGitExec(&ExecResult{Stdout: token, Stderr: header}, nil)
		if err != nil || result.Stdout != "[REDACTED]" || result.Stderr != "[REDACTED]" {
			t.Fatal("credential remained in captured output")
		}
		if _, err = req.ScrubGitExec(nil, fmt.Errorf("exec echoed %s", token)); err == nil || strings.Contains(err.Error(), token) {
			t.Fatal("credential remained in recorded execution error")
		}
	}
	if want := "main"; priv.Command[len(priv.Command)-2] != want || priv.Command[len(priv.Command)-3] != url {
		t.Fatalf("bad private Firecracker repo or branch: %q", priv.Command)
	}
	t.Run("recorded exec events and history", func(t *testing.T) {
		assertGitExecLogs(t, GitHubReleaseCheckout(access, "/workspace/release", url, "main"), token)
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

type gitLoggingBackend struct {
	Backend
	fail bool
}

func (gitLoggingBackend) Name() string { return "firecracker" }

func (b gitLoggingBackend) Exec(_ context.Context, _ string, req ExecRequest) (*ExecResult, error) {
	header := req.Env["EVS_GIT_HTTP_HEADER"]
	if b.fail {
		return nil, fmt.Errorf("transport echoed credential %s", header)
	}
	return &ExecResult{ExitCode: 1, Stderr: "Git echoed credential " + header}, nil
}

func assertGitExecLogs(t *testing.T, req ExecRequest, token string) {
	t.Helper()
	inst := &Instance{ID: "sbx", Config: InstanceConfig{SessionID: "session", TenantID: "owner"}}
	store := &loghistory.MemStore{}
	recorder := loghistory.NewRecorder(store, loghistory.Options{})
	t.Cleanup(recorder.Close)
	m := &SandboxManager{
		instances:          map[string]*Instance{"session": inst},
		instancesBySandbox: map[string]*Instance{inst.ID: inst},
		eventCh:            make(chan eventEnvelope, 2),
	}
	m.SetLogHistoryRecorder(recorder)
	header := req.Env["EVS_GIT_HTTP_HEADER"]
	check := func(value string) {
		t.Helper()
		if strings.Contains(value, token) || strings.Contains(value, header) {
			t.Fatal("credential leaked into recorded history, metadata, or output")
		}
	}
	for _, fail := range []bool{false, true} {
		m.backend = gitLoggingBackend{fail: fail}
		result, err := m.ExecBySandboxID(t.Context(), inst.ID, req)
		if fail {
			if err == nil {
				t.Fatal("expected transport error")
			}
			check(err.Error())
		} else {
			if err != nil || result == nil || !strings.Contains(result.Stderr, "[REDACTED]") {
				t.Fatal("expected redacted guest output")
			}
			check(result.Stderr)
		}
		select {
		case event := <-m.eventCh:
			check(fmt.Sprint(event.metadata))
			check(event.errStr)
		default:
			t.Fatal("expected an execution event")
		}
	}
	recorder.Close()
	if rows := store.Rows(); len(rows) != 0 {
		t.Fatal("authenticated checkout must not write shell log history")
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
