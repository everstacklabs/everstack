package executors

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type notifyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f notifyRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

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

func TestNotifyExecutorRedactsWebhookPathAndQueryFromTransportErrors(t *testing.T) {
	previousClient := httpNodeClient
	httpNodeClient = &http.Client{Transport: notifyRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial failed for %s", req.URL.String())
	})}
	t.Cleanup(func() { httpNodeClient = previousClient })

	secretURL := "https://hooks.example.com/services/private/path?token=super-secret"
	result := (&NotifyExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{
		"target": "webhook", "webhookUrl": secretURL, "message": "hello",
	}}, engine.NewExecutionContext())
	if result.Error == nil {
		t.Fatal("expected transport error")
	}
	message := result.Error.Error()
	if !strings.Contains(message, "hooks.example.com") {
		t.Fatalf("host missing from error: %s", message)
	}
	for _, secret := range []string{"/services/private/path", "token=", "super-secret", secretURL} {
		if strings.Contains(message, secret) {
			t.Fatalf("webhook secret %q leaked in error: %s", secret, message)
		}
	}
}

func TestNotifyExecutorStatusErrorNamesOnlyWebhookHost(t *testing.T) {
	previousClient := httpNodeClient
	httpNodeClient = &http.Client{Transport: notifyRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
	})}
	t.Cleanup(func() { httpNodeClient = previousClient })

	result := (&NotifyExecutor{}).Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{
		"target": "webhook", "webhookUrl": "https://hooks.example.com/private?key=secret", "message": "hello",
	}}, engine.NewExecutionContext())
	if result.Error == nil || result.Error.Error() != "webhook notification to hooks.example.com returned status 502" {
		t.Fatalf("error = %v", result.Error)
	}
}
