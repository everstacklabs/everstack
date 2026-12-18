package channels

import (
	"context"
	"testing"
)

// recordingConnector counts sends; every other Connector method is a no-op.
type recordingConnector struct {
	blockingConnector
	sends int
}

func (c *recordingConnector) Send(context.Context, string, string, OutboundMessage) (string, error) {
	c.sends++
	return "", nil
}

const (
	ownerTenant = "6f1c2b8e-4d0a-4f6e-9a7b-1c2d3e4f5a6b"
	otherTenant = "0a9b8c7d-6e5f-4a3b-8c1d-2e3f4a5b6c7d"
)

func newTenantSendFixture() (*ChannelManager, *recordingConnector) {
	m := NewChannelManager(&pausedChannelStore{}, nil, nil, "node-1", nil, nil, nil)
	conn := &recordingConnector{}
	m.connectors["cfg-owner"] = &activeConnector{
		connector: NewReconnectingConnector(conn, nil, DefaultReconnectConfig()),
		config:    ConnectorConfig{ID: "cfg-owner", TenantID: ownerTenant},
	}
	return m, conn
}

// A channel config ID from stored data only sends through the bot of the
// tenant that owns it; another tenant, or no tenant, is refused before Send.
func TestTenantCheckedSendsRefuseOtherTenants(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		tenant string
		ok     bool
	}{
		{"owner", ownerTenant, true},
		{"owner uppercase", "6F1C2B8E-4D0A-4F6E-9A7B-1C2D3E4F5A6B", true},
		{"other tenant", otherTenant, false},
		{"empty tenant", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, conn := newTenantSendFixture()
			richErr := m.SendRichNotificationForTenant(ctx, tc.tenant, "cfg-owner", "room", OutboundMessage{Text: "hi"})
			cronErr := m.SendCronNotificationForTenant(ctx, tc.tenant, "cfg-owner", "room", "", "hi")
			if tc.ok {
				if richErr != nil || cronErr != nil || conn.sends != 2 {
					t.Fatalf("rich=%v cron=%v sends=%d, want two sends", richErr, cronErr, conn.sends)
				}
				return
			}
			if richErr == nil || cronErr == nil || conn.sends != 0 {
				t.Fatalf("rich=%v cron=%v sends=%d, want refusal before Send", richErr, cronErr, conn.sends)
			}
		})
	}
}

// Another tenant's config and a missing config give the same error, so the
// error cannot be used to discover which channel config IDs exist.
func TestTenantCheckedSendErrorDoesNotLeakOwnership(t *testing.T) {
	m, _ := newTenantSendFixture()
	ctx := context.Background()
	foreign := m.SendRichNotificationForTenant(ctx, otherTenant, "cfg-owner", "room", OutboundMessage{})
	m.connectors = map[string]*activeConnector{}
	missing := m.SendRichNotificationForTenant(ctx, otherTenant, "cfg-owner", "room", OutboundMessage{})
	if foreign == nil || missing == nil || foreign.Error() != missing.Error() {
		t.Fatalf("foreign=%v missing=%v, want the same error", foreign, missing)
	}
}

func TestSameTenant(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{ownerTenant, ownerTenant, true},
		{ownerTenant, "6F1C2B8E-4D0A-4F6E-9A7B-1C2D3E4F5A6B", true},
		{ownerTenant, otherTenant, false},
		{"default", "default", true},
		{"default", "other", false},
		{"", "", false},
		{ownerTenant, "", false},
	} {
		if got := SameTenant(tc.a, tc.b); got != tc.want {
			t.Fatalf("SameTenant(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// A delete or update naming another tenant's channel config touches no rows,
// and the reload after it must not stop the owner's running connector.
func TestReloadConfigLeavesOtherTenantsConnector(t *testing.T) {
	m, _ := newTenantSendFixture()
	if err := m.ReloadConfig(context.Background(), "cfg-owner", otherTenant); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := m.connectors["cfg-owner"]; !ok {
		t.Fatal("another tenant's reload stopped the owner's connector")
	}
}
