package executors

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type recordingNotifier struct {
	tenantID string
	configID string
	ref      string
	text     string
}

func (n *recordingNotifier) Notify(_ context.Context, tenantID, configID, ref, text string) error {
	n.tenantID, n.configID, n.ref, n.text = tenantID, configID, ref, text
	return nil
}

func TestNotifyExecutorChannelInterpolatesAndPassesTenant(t *testing.T) {
	notifier := &recordingNotifier{}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	ec.SetVariable("subject", "Everstack")
	result := (&NotifyExecutor{Notifier: notifier}).Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{
		"target": "channel", "channelConfigId": "cfg-1", "channelRef": "C123", "message": "{{subject}} changed",
	}}, ec)
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	if notifier.tenantID != "tenant-a" || notifier.configID != "cfg-1" || notifier.ref != "C123" || notifier.text != "Everstack changed" {
		t.Fatalf("notification = %+v", notifier)
	}
}

func TestNotifyExecutorChannelRequiresNotifier(t *testing.T) {
	ec := engine.NewExecutionContext()
	result := (&NotifyExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{
		"target": "channel", "channelConfigId": "cfg", "channelRef": "ref", "message": "hello",
	}}, ec)
	if result.Error == nil {
		t.Fatal("expected notifier configuration error")
	}
}
