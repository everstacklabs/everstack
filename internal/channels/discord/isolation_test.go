package discord

import (
	"context"
	"testing"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
)

// One tenant repeatedly rejects a real Discord IDENTIFY handshake. Another
// tenant must be able to send throughout all manager reloads.
type reloadStore struct {
	ch.ChannelStore
	bad, good *ch.ChannelConfigRecord
}

func (s reloadStore) ListEnabledChannelConfigs(context.Context) ([]*ch.ChannelConfigRecord, error) {
	return []*ch.ChannelConfigRecord{s.good}, nil
}
func (s reloadStore) GetChannelConfig(context.Context, string, string) (*ch.ChannelConfigRecord, error) {
	return s.bad, nil
}

type healthy struct{ ch.Connector }

func (healthy) Start(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
func (healthy) Stop(context.Context) error      { return nil }
func (healthy) Status() ch.ConnectorStatus      { return ch.StatusConnected }
func (healthy) Send(context.Context, string, string, ch.OutboundMessage) (string, error) {
	return "ok", nil
}

func TestDiscordReloadIsolation(t *testing.T) {
	store := reloadStore{
		bad:  &ch.ChannelConfigRecord{ID: "bad", TenantID: "a", Platform: "discord", Enabled: true},
		good: &ch.ChannelConfigRecord{ID: "good", TenantID: "b", Platform: "slack", Enabled: true},
	}
	m := ch.NewChannelManager(store, nil, nil, "gateway", nil, nil, nil)
	m.RegisterFactory(ch.PlatformDiscord, func(ch.ConnectorConfig, ch.MessageHandler) (ch.Connector, error) {
		return localConnector(t, "", 4014), nil
	})
	m.RegisterFactory(ch.PlatformSlack, func(ch.ConnectorConfig, ch.MessageHandler) (ch.Connector, error) { return healthy{}, nil })
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	deadline := time.After(30 * time.Second)
	sends := 0
	for i := 0; i < 50; i++ {
		if err := m.ReloadConfig(t.Context(), "bad", "a"); err != nil {
			t.Fatal(err)
		}
		for {
			if err := m.SendCronNotificationForTenant(t.Context(), "b", "good", "room", "", "hello"); err != nil {
				t.Fatal(err)
			}
			sends++
			if m.GetStatus("bad") == ch.StatusError {
				break
			}
			select {
			case <-deadline:
				t.Fatal("rejection timed out")
			case <-time.After(time.Millisecond):
			}
		}
	}
	t.Logf("50 rejected handshakes, %d healthy sends", sends)
}
