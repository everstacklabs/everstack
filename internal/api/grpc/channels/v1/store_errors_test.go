package channels

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	channelstore "github.com/everstacklabs/everstack/internal/channels"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	channelspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
)

// failingStore answers every lookup with the kind of error Postgres returns,
// SQL text included. Methods it does not override panic (nil embed), which
// proves a request never reached the store.
type failingStore struct {
	channelstore.ChannelStore
	calls int
}

var errSQL = errors.New(`ERROR: relation "channel_configs" does not exist (SQLSTATE 42P01)`)

func (s *failingStore) GetChannelConfig(context.Context, string, string) (*channelstore.ChannelConfigRecord, error) {
	s.calls++
	return nil, errSQL
}

func (s *failingStore) ListChannelConfigs(context.Context, string, *string, *string, *bool, int32, int32) ([]*channelstore.ChannelConfigRecord, int32, error) {
	s.calls++
	return nil, 0, errSQL
}

func (s *failingStore) DeleteChannelConfig(context.Context, string, string) error {
	s.calls++
	return errSQL
}

func tenantCtx() context.Context {
	return contextkeys.WithAuthenticatedAPIKey(context.Background(), "tenant-a", "hash-a")
}

// An id that is not a UUID used to reach Postgres and come back as a 500
// carrying "invalid input syntax for type uuid". It must now be a plain
// not-found, identical to an unknown id, without touching the store.
func TestNonUUIDChannelIDIsNotFoundWithoutAStoreCall(t *testing.T) {
	store := &failingStore{}
	srv := CreateServer(context.Background(), store, nil, nil)
	ctx := tenantCtx()

	checks := map[string]func() error{
		"get": func() error {
			_, err := srv.GetChannel(ctx, connect.NewRequest(&channelspb.GetChannelRequest{Id: "ch_does_not_exist"}))
			return err
		},
		"update": func() error {
			_, err := srv.UpdateChannel(ctx, connect.NewRequest(&channelspb.UpdateChannelRequest{Id: "ch_does_not_exist"}))
			return err
		},
		"delete": func() error {
			_, err := srv.DeleteChannel(ctx, connect.NewRequest(&channelspb.DeleteChannelRequest{Id: "ch_does_not_exist"}))
			return err
		},
	}
	for name, call := range checks {
		err := call()
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("%s: want NotFound, got %v", name, err)
		}
		if !strings.Contains(err.Error(), "channel not found") {
			t.Fatalf("%s: message = %q", name, err.Error())
		}
	}
	if store.calls != 0 {
		t.Fatalf("store called %d times for non-UUID ids", store.calls)
	}
}

// Store failures are logged, not returned: the caller sees a generic
// internal error with no SQL text.
func TestStoreErrorsDoNotLeakSQL(t *testing.T) {
	store := &failingStore{}
	srv := CreateServer(context.Background(), store, nil, nil)
	ctx := tenantCtx()
	id := "0b9d6a52-1c2e-4f7a-9a51-3d2f5e8c7b10"

	errs := map[string]error{}
	_, errs["get"] = srv.GetChannel(ctx, connect.NewRequest(&channelspb.GetChannelRequest{Id: id}))
	_, errs["delete"] = srv.DeleteChannel(ctx, connect.NewRequest(&channelspb.DeleteChannelRequest{Id: id}))
	_, errs["list"] = srv.ListChannels(ctx, connect.NewRequest(&channelspb.ListChannelsRequest{}))
	for name, err := range errs {
		if connect.CodeOf(err) != connect.CodeInternal {
			t.Fatalf("%s: want Internal, got %v", name, err)
		}
		if strings.Contains(err.Error(), "SQLSTATE") || strings.Contains(err.Error(), "channel_configs") {
			t.Fatalf("%s leaked the store error: %q", name, err.Error())
		}
	}
}
