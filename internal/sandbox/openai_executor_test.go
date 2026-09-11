package sandbox

import (
	"context"
	"io"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

type openAIDestroyBackend struct{ destroys int }

func (*openAIDestroyBackend) Name() string { return "test" }
func (*openAIDestroyBackend) Create(context.Context, string, InstanceConfig) (*Instance, error) {
	return nil, nil
}
func (*openAIDestroyBackend) Exec(context.Context, string, ExecRequest) (*ExecResult, error) {
	return nil, nil
}
func (*openAIDestroyBackend) WriteFile(context.Context, string, string, []byte) error { return nil }
func (*openAIDestroyBackend) ReadFile(context.Context, string, string) ([]byte, error) {
	return nil, nil
}
func (*openAIDestroyBackend) ListFiles(context.Context, string, string) ([]FileInfo, error) {
	return nil, nil
}
func (b *openAIDestroyBackend) Destroy(context.Context, string) error { b.destroys++; return nil }
func (*openAIDestroyBackend) Status(context.Context, string) (*Instance, error) {
	return nil, ErrSandboxNotRunning
}
func (*openAIDestroyBackend) DescribePending(context.Context, string) string { return "" }
func (*openAIDestroyBackend) Healthy(context.Context) error                  { return nil }
func (*openAIDestroyBackend) Logs(context.Context, string, LogsOptions) (io.ReadCloser, error) {
	return nil, nil
}
func (*openAIDestroyBackend) Stats(context.Context, string) (*ContainerStats, error) { return nil, nil }
func (*openAIDestroyBackend) Shell(context.Context, string, []string) (*ShellSession, error) {
	return nil, nil
}
func (*openAIDestroyBackend) List(context.Context) ([]*Instance, error) { return nil, nil }

func TestBindOpenAIExecutorOwnershipRejectsForeignInstance(t *testing.T) {
	inst := &Instance{ID: "sbx_openai_a", InstanceID: "instance-a", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "openai_a"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"openai_a": inst},
		instancesBySandbox: map[string]*Instance{"sbx_openai_a": inst},
	}
	if _, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-b"); err == nil {
		t.Fatal("foreign instance rebound sandbox")
	}
	if _, err := m.LookupOpenAIExecutorSandbox(context.Background(), inst.ID, "tenant-a", "instance-b"); err == nil {
		t.Fatal("foreign instance looked up sandbox")
	}
}

func TestLookupOpenAIExecutorSandboxRehydratesOwnedSessionMapping(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db := sqlx.NewDb(raw, "sqlmock")
	m := &SandboxManager{db: db, instances: map[string]*Instance{}, instancesBySandbox: map[string]*Instance{}}
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT config, image FROM sandbox_instances WHERE id = $1`)).WithArgs("sbx_openai_a").WillReturnRows(sqlmock.NewRows([]string{"config", "image"}).AddRow([]byte(`{"session_id":"openai_a","tenant_id":"tenant-a"}`), "executor"))
	inst, err := m.LookupOpenAIExecutorSandbox(context.Background(), "sbx_openai_a", "tenant-a", "instance-a")
	if err != nil {
		t.Fatal(err)
	}
	if inst.InstanceID != "instance-a" {
		t.Fatalf("instance ID=%q", inst.InstanceID)
	}
	if m.instances["openai_a"] != inst || m.instancesBySandbox[inst.ID] != inst {
		t.Fatal("durable fallback was not registered for session-keyed cleanup")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	backend := &openAIDestroyBackend{}
	m.backend = backend
	m.db = nil
	if err = m.DestroyWithReason(context.Background(), "openai_a", "test"); err != nil {
		t.Fatal(err)
	}
	if backend.destroys != 1 {
		t.Fatalf("backend destroys=%d, want 1", backend.destroys)
	}
}

func TestBindOpenAIExecutorOwnershipBindsUnscopedSandbox(t *testing.T) {
	inst := &Instance{ID: "sbx_openai_a", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "openai_a"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"openai_a": inst},
		instancesBySandbox: map[string]*Instance{"sbx_openai_a": inst},
	}
	got, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-a")
	if err != nil {
		t.Fatal(err)
	}
	if got.InstanceID != "instance-a" || inst.InstanceID != "instance-a" {
		t.Fatalf("instance binding = %q", got.InstanceID)
	}
}

func TestBindOpenAIExecutorOwnershipRejectsArbitrarySandbox(t *testing.T) {
	inst := &Instance{ID: "sbx_regular", Config: InstanceConfig{TenantID: "tenant-a", SessionID: "regular"}}
	m := &SandboxManager{
		instances:          map[string]*Instance{"regular": inst},
		instancesBySandbox: map[string]*Instance{"sbx_regular": inst},
	}
	if _, err := m.BindOpenAIExecutorOwnership(context.Background(), inst.ID, "tenant-a", "instance-a"); err == nil {
		t.Fatal("arbitrary tenant sandbox was reassociated as an OpenAI executor")
	}
}
