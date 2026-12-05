package channels

import (
	"context"
	"strings"
	"testing"
)

type workflowNotifierStore struct {
	ChannelStore
	tenantID string
}

func (s *workflowNotifierStore) GetChannelConfig(_ context.Context, _, tenantID string) (*ChannelConfigRecord, error) {
	s.tenantID = tenantID
	if tenantID != "tenant-a" {
		return nil, nil
	}
	return &ChannelConfigRecord{ID: "cfg-1", TenantID: tenantID}, nil
}

func TestWorkflowNotifierChecksTenantBeforeConnectorLookup(t *testing.T) {
	store := &workflowNotifierStore{}
	notifier := NewWorkflowNotifier(store, &ChannelManager{})
	err := notifier.Notify(context.Background(), "tenant-b", "cfg-1", "channel", "hello")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %v", err)
	}
	if store.tenantID != "tenant-b" {
		t.Fatalf("ownership lookup tenant = %q", store.tenantID)
	}
}
