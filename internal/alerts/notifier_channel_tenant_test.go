package alerts

import (
	"context"
	"database/sql"
	"testing"

	"github.com/everstacklabs/everstack/internal/channels"
)

// tenantRecordingChannel records the tenant each send is checked against.
type tenantRecordingChannel struct{ tenants []string }

func (c *tenantRecordingChannel) SendRichNotificationForTenant(_ context.Context, tenantID, _, _ string, _ channels.OutboundMessage) error {
	c.tenants = append(c.tenants, tenantID)
	return nil
}

// Channel delivery hands the target's own tenant to the channel manager, which
// refuses a channel config owned by any other tenant.
func TestChannelDeliveryIsCheckedAgainstTargetTenant(t *testing.T) {
	managedAlerts(t, false)
	target := &NotificationTargetRecord{
		ID:                 "target",
		TenantID:           "tenant-a",
		TargetType:         "channel",
		ChannelConfigID:    sql.NullString{String: "config", Valid: true},
		PlatformChannelRef: sql.NullString{String: "room", Valid: true},
		MinSeverity:        "info",
	}
	channel := &tenantRecordingChannel{}
	router := NewNotificationRouter(&policyStore{}, channel, "")
	if err := router.SendTestNotification(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if len(channel.tenants) != 1 || channel.tenants[0] != "tenant-a" {
		t.Fatalf("tenants = %v, want [tenant-a]", channel.tenants)
	}
}
