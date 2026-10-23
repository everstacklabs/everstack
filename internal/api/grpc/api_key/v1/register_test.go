package v1

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	api_keypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
)

type fakeCommandBus struct {
	err error
}

func (b *fakeCommandBus) Dispatch(context.Context, commands.Command) error { return b.err }
func (b *fakeCommandBus) RegisterHandler(commands.CommandHandler)          {}

type fakeRegistrar struct {
	calls []string // tenant|key
	err   error
	ctxOK bool
}

func (r *fakeRegistrar) RegisterAPIKey(ctx context.Context, tenantID, apiKeyID string) error {
	_, r.ctxOK = ctx.Deadline()
	r.calls = append(r.calls, tenantID+"|"+apiKeyID)
	return r.err
}

func createKey(t *testing.T, s *Server, bus *fakeCommandBus, tenant string) (*api_keypb.CreateApiKeyResponse, error) {
	t.Helper()
	t.Setenv("EVS_ORG_ID", "")
	ctx := cqrs.WithSystem(context.Background(), &cqrs.System{CommandBus: bus})
	if tenant != "" {
		ctx = contextkeys.WithTenantID(ctx, tenant)
	}
	resp, err := s.CreateApiKey(ctx, connect.NewRequest(&api_keypb.CreateApiKeyRequest{Name: "backend"}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// A created key is registered with billing under the tenant from the
// authenticated context and the id the key was stored with, before the
// response returns, so a spend limit set right after creation finds it.
func TestCreateApiKeyRegistersWithBilling(t *testing.T) {
	reg := &fakeRegistrar{}
	s := &Server{}
	s.SetKeyRegistrar(reg)
	resp, err := createKey(t, s, &fakeCommandBus{}, "org-a")
	if err != nil {
		t.Fatal(err)
	}
	want := "org-a|" + resp.GetApiKey().GetId()
	if len(reg.calls) != 1 || reg.calls[0] != want {
		t.Fatalf("registrar calls = %v, want [%s]", reg.calls, want)
	}
	if !reg.ctxOK {
		t.Fatal("registration ran without a deadline")
	}
}

// A failed registration does not fail key creation (billing then refuses a
// limit on the key until it has traffic); a failed key write registers
// nothing; a server with no registrar (self-hosted) registers nothing.
func TestCreateApiKeyRegistrationFailureModes(t *testing.T) {
	s := &Server{}
	s.SetKeyRegistrar(reg)
	resp, err := createKey(t, s, &fakeCommandBus{}, "org-a")
	if err != nil || resp.GetApiKey().GetId() == "" {
		t.Fatalf("create with billing down: resp %v err %v", resp, err)
	}
	if len(reg.calls) != 1 {
		t.Fatalf("registrar calls = %d, want 1", len(reg.calls))
	}

	reg = &fakeRegistrar{}
	s.SetKeyRegistrar(reg)
	if _, err := createKey(t, s, &fakeCommandBus{err: errors.New("db down")}, "org-a"); err == nil {
		t.Fatal("create with a failed key write: want error")
	}
	if len(reg.calls) != 0 {
		t.Fatalf("a key that was not stored was registered: %v", reg.calls)
	}

	if _, err := createKey(t, &Server{}, &fakeCommandBus{}, "org-a"); err != nil {
		t.Fatalf("no registrar: %v", err)
	}
}
