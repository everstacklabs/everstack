package channels

import (
	"context"
	"fmt"
)

// WorkflowNotifier adapts the channel manager for workflow notify nodes while
// enforcing tenant ownership before looking up an active connector.
type WorkflowNotifier struct {
	store   ChannelStore
	manager *ChannelManager
}

func NewWorkflowNotifier(store ChannelStore, manager *ChannelManager) *WorkflowNotifier {
	return &WorkflowNotifier{store: store, manager: manager}
}

func (n *WorkflowNotifier) Notify(ctx context.Context, tenantID, channelConfigID, channelRef, text string) error {
	if n == nil || n.store == nil || n.manager == nil {
		return fmt.Errorf("channel notification service is not configured")
	}
	config, err := n.store.GetChannelConfig(ctx, channelConfigID, tenantID)
	if err != nil {
		return fmt.Errorf("verify channel config ownership: %w", err)
	}
	if config == nil {
		return fmt.Errorf("channel config not found")
	}
	return n.manager.SendRichNotificationForTenant(ctx, tenantID, channelConfigID, channelRef, OutboundMessage{Text: text})
}
