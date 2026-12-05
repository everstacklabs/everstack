package alerts

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/channels"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

const (
	ownTenant     = "6f1c2b8e-4d0a-4f6e-9a7b-1c2d3e4f5a6b"
	foreignTenant = "0a9b8c7d-6e5f-4a3b-8c1d-2e3f4a5b6c7d"
	ownConfig     = "11111111-1111-4111-8111-111111111111"
	foreignConfig = "22222222-2222-4222-8222-222222222222"
)

// channelConfigs serves channel configs scoped by tenant, like
// channels.PostgresStore.GetChannelConfig.
type channelConfigs map[string]string // config id -> owning tenant

func (c channelConfigs) GetChannelConfig(_ context.Context, id, tenantID string) (*channels.ChannelConfigRecord, error) {
	if owner, ok := c[id]; ok && owner == tenantID {
		return &channels.ChannelConfigRecord{ID: id, TenantID: owner}, nil
	}
	return nil, nil
}

// countingTargetStore counts writes so refused updates can be shown to stop
// before the store.
type countingTargetStore struct {
	*targetStore
	updates int
}

func (s *countingTargetStore) UpdateNotificationTarget(ctx context.Context, t *alerts.NotificationTargetRecord) error {
	s.updates++
	return s.targetStore.UpdateNotificationTarget(ctx, t)
}

func newChannelTargetServer() (*Server, *countingTargetStore) {
	store := &countingTargetStore{targetStore: &targetStore{targets: map[string]*alerts.NotificationTargetRecord{}}}
	s := CreateServer(context.Background(), store, nil)
	s.SetChannelConfigs(channelConfigs{ownConfig: ownTenant, foreignConfig: foreignTenant})
	return s, store
}

func ownTenantCtx() context.Context {
	return contextkeys.WithTenantID(context.Background(), ownTenant)
}

func channelTargetType() alertspb.NotificationTargetType {
	return alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_CHANNEL
}

func createChannelTarget(s *Server, configID string) (*connect.Response[alertspb.CreateNotificationTargetResponse], error) {
	return s.CreateNotificationTarget(ownTenantCtx(), connect.NewRequest(&alertspb.CreateNotificationTargetRequest{
		Name:               "ops",
		TargetType:         channelTargetType(),
		ChannelConfigId:    strPtr(configID),
		PlatformChannelRef: strPtr("room"),
		Enabled:            true,
	}))
}

func wantChannelNotFound(t *testing.T, err error) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeNotFound || !errors.Is(err, errChannelConfigNotFound) {
		t.Fatalf("err = %v, want the uniform channel integration not found error", err)
	}
}

func TestCreateChannelTargetRequiresOwnChannelConfig(t *testing.T) {
	s, store := newChannelTargetServer()

	resp, err := createChannelTarget(s, ownConfig)
	if err != nil {
		t.Fatalf("own config: %v", err)
	}
	if got := resp.Msg.Target.GetChannelConfigId(); got != ownConfig {
		t.Fatalf("channel config = %q, want %q", got, ownConfig)
	}

	// Another tenant's config, a config that does not exist and a non-UUID
	// all give the same answer and store nothing.
	for _, id := range []string{foreignConfig, "33333333-3333-4333-8333-333333333333", "not-a-uuid"} {
		_, err := createChannelTarget(s, id)
		wantChannelNotFound(t, err)
	}
	if len(store.targets) != 1 {
		t.Fatalf("stored %d targets, want only the own-config one", len(store.targets))
	}
}

func TestCreateChannelTargetRefusedWithoutLookup(t *testing.T) {
	s, store := newTestServer()
	if _, err := createChannelTarget(s, ownConfig); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if len(store.targets) != 0 {
		t.Fatal("target stored without an ownership check")
	}
}

func TestUpdateChannelTargetRequiresOwnChannelConfig(t *testing.T) {
	s, store := newChannelTargetServer()
	resp, err := createChannelTarget(s, ownConfig)
	if err != nil {
		t.Fatal(err)
	}
	id := resp.Msg.Target.Id

	_, err = s.UpdateNotificationTarget(ownTenantCtx(), connect.NewRequest(&alertspb.UpdateNotificationTargetRequest{
		Id:              id,
		ChannelConfigId: strPtr(foreignConfig),
	}))
	wantChannelNotFound(t, err)
	if store.updates != 0 {
		t.Fatalf("refused update reached the store (%d writes)", store.updates)
	}

	// The handler edits the in-memory record before refusing; re-seed it.
	store.targets[id].ChannelConfigID.String = ownConfig
	if _, err := s.UpdateNotificationTarget(ownTenantCtx(), connect.NewRequest(&alertspb.UpdateNotificationTargetRequest{
		Id:   id,
		Name: strPtr("renamed"),
	})); err != nil {
		t.Fatalf("update with own config: %v", err)
	}
	if store.updates != 1 {
		t.Fatalf("allowed update wrote %d times, want 1", store.updates)
	}
}

// A non-channel target carrying a foreign config ID (for example from before
// this check) cannot be switched to channel by changing only its type.
func TestUpdateFlipToChannelChecksStoredConfig(t *testing.T) {
	s, store := newChannelTargetServer()
	store.targets["legacy"] = &alerts.NotificationTargetRecord{
		ID:         "legacy",
		TenantID:   ownTenant,
		TargetType: "webhook",
	}
	store.targets["legacy"].ChannelConfigID.String = foreignConfig
	store.targets["legacy"].ChannelConfigID.Valid = true

	ct := channelTargetType()
	_, err := s.UpdateNotificationTarget(ownTenantCtx(), connect.NewRequest(&alertspb.UpdateNotificationTargetRequest{
		Id:         "legacy",
		TargetType: &ct,
	}))
	wantChannelNotFound(t, err)
	if store.updates != 0 {
		t.Fatalf("refused update reached the store (%d writes)", store.updates)
	}
}

// A webhook target cannot carry another tenant's channel config either: the
// column's foreign key is not tenant-scoped, so without this check the write
// would succeed for a foreign ID and fail for a missing one.
func TestCreateNonChannelTargetChecksChannelConfig(t *testing.T) {
	s, store := newChannelTargetServer()
	for _, id := range []string{foreignConfig, "33333333-3333-4333-8333-333333333333"} {
		_, err := s.CreateNotificationTarget(ownTenantCtx(), connect.NewRequest(&alertspb.CreateNotificationTargetRequest{
			Name:            "hook",
			TargetType:      alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK,
			WebhookUrl:      strPtr("https://example.com/hook"),
			ChannelConfigId: strPtr(id),
			Enabled:         true,
		}))
		wantChannelNotFound(t, err)
	}
	if len(store.targets) != 0 {
		t.Fatalf("stored %d targets, want none", len(store.targets))
	}
}

// Only the canonical UUID spelling is looked up; URN and brace forms parse in
// Go but PostgreSQL rejects them, which used to surface as Internal.
func TestChannelConfigIDMustBeCanonical(t *testing.T) {
	s, _ := newChannelTargetServer()
	for _, id := range []string{"urn:uuid:" + ownConfig, "{" + ownConfig + "}"} {
		_, err := createChannelTarget(s, id)
		wantChannelNotFound(t, err)
	}
}
