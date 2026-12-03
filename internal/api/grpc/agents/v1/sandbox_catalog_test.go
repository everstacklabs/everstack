package v1

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	lifecycle "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/proto"
)

type namedCatalogBackend struct {
	sandbox.Backend
	name string
}

func (namedCatalogBackend) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }

func (namedCatalogBackend) Healthy(context.Context) error { return nil }

func (b namedCatalogBackend) Name() string { return b.name }

func TestCatalogAndUnsupportedClass(t *testing.T) {
	for _, name := range []string{"firecracker", "docker"} {
		b := namedCatalogBackend{name: name}
		s := &Server{sandboxMgr: sandbox.NewManager(b, sandbox.GlobalSandboxConfig{})}
		t.Cleanup(func() { _ = s.sandboxMgr.DestroyAll(context.Background()) })
		s.sandboxMgr.SetManagedMachineProfilesRequired(true)
		out, err := s.ListSandboxMachines(verifiedTenantCtx("tenant"), connect.NewRequest(&agentspb.ListSandboxMachinesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if name == "firecracker" {
			if len(out.Msg.Machines) != 1 || out.Msg.Machines[0].Id != "linux-cpu" || len(out.Msg.Machines[0].Sizes) != 1 || out.Msg.Machines[0].Sizes[0].Id != "nano" {
				t.Fatal(out.Msg)
			}
		} else if len(out.Msg.Machines) != 0 {
			t.Fatal(out.Msg)
		}
		mux := runtime.NewServeMux()
		if err := s.RegisterGateway(context.Background(), mux, "", nil); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/v1/sandbox/catalog/machines", nil).WithContext(verifiedTenantCtx("tenant"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "linux-cpu") != (name == "firecracker") {
			t.Fatalf("registered machine catalog: %d %s", rec.Code, rec.Body.String())
		}
		_, err = s.CreateSandbox(verifiedTenantCtx("tenant"), connect.NewRequest(&agentspb.CreateSandboxRequest{MachineClass: "linux-gpu"}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("unavailable machine accepted: %v", err)
		}
	}
}

func TestKeyedCreateReplaysBeforeAdmission(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{sandboxMgr: sandboxManagerAtLimit("tenant-a"), lifecycleRepo: lifecycle.NewRepository(sqlx.NewDb(db, "postgres"))}
	ctx := verifiedTenantCtx("tenant-a")
	msg := &agentspb.CreateSandboxRequest{RequestId: "54f5aa4b-71d6-4dbe-8e0c-10b26d09b7bc", MachineClass: "linux-cpu"}
	wire, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(wire))
	for _, state := range []string{"running", "terminated"} {
		mock.ExpectQuery("SELECT").WithArgs(sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"id", "session_id", "tenant_id", "status", "create_fingerprint"}).AddRow("sbx-id", "session", "tenant-a", state, fingerprint))
		out, err := s.CreateSandbox(ctx, connect.NewRequest(msg))
		if err != nil || out.Msg.Id != "sbx-id" || out.Msg.Status != state {
			t.Fatalf("replay at quota: %v %v", out, err)
		}
	}
	msg.Image = "changed"
	mock.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "create_fingerprint"}).AddRow("tenant-a", fingerprint))
	if _, err := s.CreateSandbox(ctx, connect.NewRequest(msg)); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("changed request: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSandbox(context.Background(), connect.NewRequest(msg)); err == nil {
		t.Fatal("unscoped create replay")
	}
}

func TestPGCreateRequestIDIsScopedAndRetryable(t *testing.T) {
	db := pgscratch.New(t, "fleet_public_create")
	schema, err := os.ReadFile("../../../../orchestrator/sandbox/testdata/sandbox_instances.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(schema))
	m := sandbox.NewManager(namedCatalogBackend{name: "firecracker-agent"}, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { _ = m.DestroyAll(context.Background()) })
	s := &Server{sandboxMgr: m, lifecycleRepo: lifecycle.NewRepository(db)}
	msg := &agentspb.CreateSandboxRequest{MachineClass: "linux-cpu", RequestId: "a5bc0906-36ba-483f-89c3-f1f504abab7f"}
	create := func(tenant string) string {
		t.Helper()
		out, err := s.CreateSandbox(verifiedTenantCtx(tenant), connect.NewRequest(msg))
		if err != nil {
			t.Fatal(err)
		}
		return out.Msg.Id
	}
	first := create("tenant-a")
	if got := create("tenant-a"); first != got {
		t.Fatalf("retry allocated %s after %s", got, first)
	}
	if other := create("tenant-b"); other == first {
		t.Fatal("request ID crossed tenants")
	}
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM sandbox_instances WHERE config->>'machine_class'='linux-cpu' AND create_fingerprint<>''"); err != nil || count != 2 {
		t.Fatalf("row count %d: %v", count, err)
	}
}
