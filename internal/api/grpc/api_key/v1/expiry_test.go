package v1

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/commands"
	api_keycmd "github.com/everstacklabs/everstack/internal/commands/handlers/api_key"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	apikey "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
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

type fakeQueryBus struct {
	key *apikey.APIKeyReadModel
	err error
}

func (b *fakeQueryBus) Execute(context.Context, query.Query) (interface{}, error) {
	if b.err != nil {
		return nil, b.err
	}
	if b.key == nil {
		return &query.Response{}, nil
	}
	return &query.Response{Data: *b.key}, nil
}
func (b *fakeQueryBus) RegisterHandler(query.QueryHandler) {}

// createAsKey creates a key from a request authenticated by an API key.
func createAsKey(t *testing.T, caller *fakeQueryBus, at *timestamppb.Timestamp) (*capturingBus, *api_keypb.CreateApiKeyResponse, error) {
	t.Helper()
	t.Setenv("EVS_ORG_ID", "")
	bus := &capturingBus{}
	ctx := cqrs.WithSystem(context.Background(), &cqrs.System{CommandBus: bus, QueryBus: caller})
	ctx = contextkeys.WithAuthenticatedAPIKeyID(ctx, "org-a", "hash", "parent-key")
	resp, err := (&Server{}).CreateApiKey(ctx, connect.NewRequest(&api_keypb.CreateApiKeyRequest{Name: "child", ExpiresAt: at}))
	if err != nil {
		return bus, nil, err
	}
	return bus, resp.Msg, nil
}

func TestKeyCreatedByAnExpiringKeyNeverOutlivesIt(t *testing.T) {
	parent := time.Now().Add(6 * 24 * time.Hour).UTC().Truncate(time.Second)
	caller := &fakeQueryBus{key: &apikey.APIKeyReadModel{ID: "parent-key", ExpiresAt: &parent}}
	for name, at := range map[string]*timestamppb.Timestamp{
		"no expiry requested": nil,
		"later expiry":        timestamppb.New(parent.Add(30 * 24 * time.Hour)),
	} {
		bus, resp, err := createAsKey(t, caller, at)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := bus.cmds[0].(*api_keycmd.CreateApiKeyCommand).ExpiresAt
		if got == nil || !got.Equal(parent) || !resp.ApiKey.ExpiresAt.AsTime().Equal(parent) {
			t.Fatalf("%s: child expiry = %v, want the parent's %v", name, got, parent)
		}
	}
	sooner := parent.Add(-24 * time.Hour)
	bus, _, err := createAsKey(t, caller, timestamppb.New(sooner))
	if err != nil {
		t.Fatal(err)
	}
	if got := bus.cmds[0].(*api_keycmd.CreateApiKeyCommand).ExpiresAt; got == nil || !got.Equal(sooner) {
		t.Fatalf("an earlier requested expiry was not kept: %v", got)
	}
}

func TestKeyCreationFailsClosedWhenTheCallingKeyCannotBeChecked(t *testing.T) {
	almost := time.Now().Add(20 * time.Second)
	for name, caller := range map[string]*fakeQueryBus{
		"lookup error":       {err: errors.New("db down")},
		"caller not found":   {},
		"caller expires now": {key: &apikey.APIKeyReadModel{ID: "parent-key", ExpiresAt: &almost}},
	} {
		bus, _, err := createAsKey(t, caller, nil)
		if err == nil || len(bus.cmds) != 0 {
			t.Errorf("%s: key created (err=%v)", name, err)
		}
	}
}

func TestKeyCreatedByANonExpiringKeyKeepsItsRequest(t *testing.T) {
	_, resp, err := createAsKey(t, &fakeQueryBus{key: &apikey.APIKeyReadModel{ID: "parent-key"}}, nil)
	if err != nil || resp.ApiKey.ExpiresAt != nil {
		t.Fatalf("err=%v expiry=%v", err, resp.ApiKey.GetExpiresAt())
	}
}
