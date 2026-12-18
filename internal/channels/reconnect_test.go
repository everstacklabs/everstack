package channels

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type faultyConnector struct {
	*blockingConnector
	start func(context.Context) error
}

func (c *faultyConnector) Start(ctx context.Context) error { return c.start(ctx) }

func TestConnectorStartupPanicIsolated(t *testing.T) {
	store := &pausedChannelStore{configs: []*ChannelConfigRecord{
		{ID: "bad", TenantID: "a", Platform: "discord", Enabled: true},
		{ID: "good", TenantID: "b", Platform: "slack", Enabled: true},
	}}
	m := NewChannelManager(store, nil, nil, "node-1", nil, nil, nil)
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	badCtx := make(chan context.Context, 1)
	m.RegisterFactory(PlatformDiscord, func(ConnectorConfig, MessageHandler) (Connector, error) {
		return &faultyConnector{newBlockingConnector(), func(ctx context.Context) error {
			badCtx <- ctx
			panic("sensitive panic payload")
		}}, nil
	})
	healthy := &recordingConnector{blockingConnector: *newBlockingConnector()}
	m.RegisterFactory(PlatformSlack, func(ConnectorConfig, MessageHandler) (Connector, error) {
		return healthy, nil
	})
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(3 * time.Second)
	select {
	case ctx := <-badCtx:
		select {
		case <-ctx.Done():
		case <-timeout:
			t.Fatal("failed connector was not cancelled")
		}
	case <-timeout:
		t.Fatal("connector did not start")
	}
	if m.GetStatus("bad") != StatusError || m.GetAllStatuses()["bad"] != StatusError {
		t.Fatalf("bad status = %v", m.GetAllStatuses())
	}
	err := m.SendCronNotificationForTenant(t.Context(), "b", "good", "room", "", "ping")
	if err != nil || healthy.sends != 1 || m.GetStatus("good") != StatusConnected {
		t.Fatalf("healthy tenant disrupted: sends=%d, err=%v", healthy.sends, err)
	}
}

func TestReconnectFactoryPanicIsolated(t *testing.T) {
	first := &faultyConnector{newBlockingConnector(), func(context.Context) error {
		return errors.New("transient")
	}}
	rc := NewReconnectingConnector(first, func() (Connector, error) {
		panic("sensitive panic payload")
	}, ReconnectConfig{InitialDelay: time.Millisecond, MaxRetries: 2})
	err := rc.Start(t.Context())
	if err == nil || strings.Contains(err.Error(), "sensitive") || rc.Status() != StatusError {
		t.Fatalf("expected sanitized error and failed status, got %v, %s", err, rc.Status())
	}
}

func TestInitialFactoryPanicDoesNotSkipNextTenant(t *testing.T) {
	store := &pausedChannelStore{configs: []*ChannelConfigRecord{
		{ID: "bad", TenantID: "a", Platform: "discord", Enabled: true},
		{ID: "good", TenantID: "b", Platform: "slack", Enabled: true},
	}}
	m := NewChannelManager(store, nil, nil, "node-1", nil, nil, nil)
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	m.RegisterFactory(PlatformDiscord, func(ConnectorConfig, MessageHandler) (Connector, error) {
		panic("sensitive panic payload")
	})
	m.RegisterFactory(PlatformSlack, func(ConnectorConfig, MessageHandler) (Connector, error) {
		return newBlockingConnector(), nil
	})
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.GetConnector("bad") != nil || m.GetStatus("good") != StatusConnected {
		t.Fatalf("unexpected statuses: %v", m.GetAllStatuses())
	}
}
