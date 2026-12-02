package v1

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/commands"
	api_keycmd "github.com/everstacklabs/everstack/internal/commands/handlers/api_key"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	api_keypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type capturingBus struct{ cmds []commands.Command }

func (b *capturingBus) Dispatch(_ context.Context, c commands.Command) error {
	b.cmds = append(b.cmds, c)
	return nil
}
func (b *capturingBus) RegisterHandler(commands.CommandHandler) {}

func createWithExpiry(t *testing.T, at *timestamppb.Timestamp) (*capturingBus, *api_keypb.CreateApiKeyResponse, error) {
	t.Helper()
	t.Setenv("EVS_ORG_ID", "")
	bus := &capturingBus{}
	ctx := contextkeys.WithTenantID(cqrs.WithSystem(context.Background(), &cqrs.System{CommandBus: bus}), "org-a")
	resp, err := (&Server{}).CreateApiKey(ctx, connect.NewRequest(&api_keypb.CreateApiKeyRequest{Name: "ci", ExpiresAt: at}))
	if err != nil {
		return bus, nil, err
	}
	return bus, resp.Msg, nil
}

func TestCreateApiKeyStoresExpiry(t *testing.T) {
	at := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	bus, resp, err := createWithExpiry(t, timestamppb.New(at))
	if err != nil {
		t.Fatal(err)
	}
	cmd := bus.cmds[0].(*api_keycmd.CreateApiKeyCommand)
	if cmd.ExpiresAt == nil || !cmd.ExpiresAt.Equal(at) {
		t.Fatalf("command expiry = %v, want %v", cmd.ExpiresAt, at)
	}
	if resp.ApiKey.ExpiresAt == nil || !resp.ApiKey.ExpiresAt.AsTime().Equal(at) {
		t.Fatalf("response expiry = %v, want %v", resp.ApiKey.ExpiresAt, at)
	}
}

func TestCreateApiKeyWithoutExpiryNeverExpires(t *testing.T) {
	bus, resp, err := createWithExpiry(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bus.cmds[0].(*api_keycmd.CreateApiKeyCommand).ExpiresAt != nil || resp.ApiKey.ExpiresAt != nil {
		t.Fatal("key without expiry was given one")
	}
}

func TestCreateApiKeyRefusesPastExpiry(t *testing.T) {
	for name, at := range map[string]*timestamppb.Timestamp{
		"past":    timestamppb.New(time.Now().Add(-time.Hour)),
		"invalid": {Seconds: 1, Nanos: -1},
	} {
		bus, _, err := createWithExpiry(t, at)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
		if len(bus.cmds) != 0 {
			t.Errorf("%s: a key was created", name)
		}
	}
}
