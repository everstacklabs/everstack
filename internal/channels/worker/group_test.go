package worker

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
	"github.com/redis/go-redis/v9"
)

func TestSharedWorker(t *testing.T) {
	addr := os.Getenv("EVS_WORKER_TEST_REDIS")
	if addr == "" {
		t.Skip("set EVS_WORKER_TEST_REDIS to a disposable Redis")
	}
	r := redis.NewClient(&redis.Options{Addr: addr})
	defer r.Close()
	s := Supervisor{Redis: r, Group: fmt.Sprintf("drill-%d", time.Now().UnixNano())}
	cfg := ch.ConnectorConfig{ID: "shared", Name: "callback", TenantID: "tenant-a", AgentID: "trusted", Platform: ch.PlatformSlack}
	var events atomic.Int32
	handles := func(ctx context.Context, m ch.InboundMessage) error {
		if m.TenantID != "tenant-a" || m.AgentID != "trusted" || m.ChannelConfigID != "shared" {
			t.Errorf("untrusted identity %+v", m)
		}
		events.Add(1)
		return nil
	}
	launch := func() (ch.Connector, func()) {
		c, err := s.Factory(cfg, handles)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); _ = c.Start(ctx) }()
		stop := func() {
			cancel()
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Fatal("stop timed out")
			}
		}
		t.Cleanup(stop)
		waitConnected(t, c)
		return c, stop
	}
	send := func(c ch.Connector) string {
		t.Helper()
		ref, err := c.Send(t.Context(), "room", "thread", ch.OutboundMessage{Text: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	a, stop := launch()
	b, stopSecond := launch()
	first := send(a)
	if send(b) != first {
		t.Fatal("two provider sessions for one config")
	}
	stop()
	deadline := time.Now().Add(9 * time.Second)
	for {
		time.Sleep(100 * time.Millisecond)
		ref, err := b.Send(t.Context(), "room", "thread", ch.OutboundMessage{Text: "test"})
		if err == nil && ref != first {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("standby did not take ownership")
		}
	}
	stopSecond()
	if n := events.Load(); n != 1 {
		t.Fatalf("handled %d duplicate events", n)
	}
}

func TestQuarantineSurvivesGatewayRestartUntilConfigChanges(t *testing.T) {
	addr := os.Getenv("EVS_WORKER_TEST_REDIS")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	r := redis.NewClient(&redis.Options{Addr: addr})
	defer r.Close()
	group := fmt.Sprintf("quarantine-%d", time.Now().UnixNano())
	cfg := ch.ConnectorConfig{ID: "flaky", Name: "crash", Revision: 1, Platform: ch.PlatformDiscord}
	for i := 0; i < 6; i++ {
		s := Supervisor{Redis: r, Group: group}
		c, _ := s.Factory(cfg, nil)
		ctx, done := context.WithTimeout(t.Context(), 5*time.Second)
		err := c.Start(ctx)
		done()
		if i == 5 && err != ch.ErrConnectorConfig {
			t.Fatalf("bad revision not quarantined: %v", err)
		}
	}
	cfg.Name = "corrected"
	cfg.Revision++
	s := Supervisor{Redis: r, Group: group}
	c, _ := s.Factory(cfg, nil)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); _ = c.Start(ctx) }()
	defer func() { stop(); <-ended }()
	waitConnected(t, c)
}
