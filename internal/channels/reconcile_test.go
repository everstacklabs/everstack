package channels

import (
	"context"
	"sync"
	"testing"
	"time"
)

type editableStore struct {
	ChannelStore
	sync.Mutex
	configs []*ChannelConfigRecord
}

func (s *editableStore) ListEnabledChannelConfigs(ctx context.Context) ([]*ChannelConfigRecord, error) {
	s.Lock()
	defer s.Unlock()
	return s.configs, nil
}
func (s *editableStore) set(rows ...*ChannelConfigRecord) {
	s.Lock()
	defer s.Unlock()
	s.configs = rows
}

func TestReplicaReconcilesRemoteConfigAndDisable(t *testing.T) {
	s := &editableStore{}
	m := NewChannelManager(s, nil, nil, "replica-b", nil, nil, nil)
	seen := make(chan string, 4)
	m.RegisterFactory(PlatformSlack, func(cfg ConnectorConfig, h MessageHandler) (Connector, error) {
		seen <- cfg.Name
		return newBlockingConnector(), nil
	})
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	go m.ReconcileConfigs(10 * time.Millisecond)
	for i, name := range []string{"original", "changed"} {
		s.set(&ChannelConfigRecord{ID: "config", Name: name, TenantID: "t", Platform: "slack", Enabled: true, UpdatedAt: time.Unix(int64(i), 0)})
		select {
		case got := <-seen:
			if got != name {
				t.Fatalf("started %s instead of %s", got, name)
			}
		case <-time.After(time.Second):
			t.Fatal("remote change not applied")
		}
	}
	s.set()
	deadline := time.Now().Add(time.Second)
	for m.GetStatus("config") != StatusDisconnected {
		if time.Now().After(deadline) {
			t.Fatal("deleted configuration still connected")
		}
		time.Sleep(time.Millisecond)
	}
}
