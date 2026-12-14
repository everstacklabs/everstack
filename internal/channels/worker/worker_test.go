package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
)

// Launch the real worker protocol in a separate process. Only the provider
// is replaced. A goroutine panic here would exit an in-process gateway.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == childArg {
		runChild(os.Stdin, os.Stdout, func(cfg ch.ConnectorConfig, h ch.MessageHandler) (ch.Connector, error) {
			if os.Getenv("TEST_GATEWAY_SECRET") != "" {
				os.Exit(91)
			}
			switch cfg.Name {
			case "hang":
				select {}
			case "rejected":
				return nil, ch.ErrConnectorConfig
			}
			return &provider{cfg: cfg, handle: h}, nil
		})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type provider struct {
	ch.Connector
	cfg    ch.ConnectorConfig
	handle ch.MessageHandler
}

func (p *provider) Start(ctx context.Context) error {
	switch p.cfg.Name {
	case "crash":
		go func() { panic("bot_token") }()
	case "callback":
		for range 2 {
			_ = p.handle(ctx, ch.InboundMessage{TenantID: "wrong", AgentID: "wrong", ChannelConfigID: "wrong", PlatformChannelRef: "room", EventID: "42"})
		}
	case "memory":
		exhaustWorker()
	}
	<-ctx.Done()
	return ctx.Err()
}
func (p *provider) Status() ch.ConnectorStatus { return ch.StatusConnected }
func (p *provider) Send(ctx context.Context, room, thread string, m ch.OutboundMessage) (string, error) {
	return fmt.Sprintf("%s/%s/%s/%s/%d", p.cfg.TenantID, room, thread, m.Text, os.Getpid()), nil
}
func (p *provider) ListPlatformChannels(context.Context) ([]ch.PlatformChannel, error) {
	return []ch.PlatformChannel{{ID: "room"}}, nil
}

func waitConnected(t *testing.T, c ch.Connector) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for c.Status() != ch.StatusConnected {
		if time.Now().After(deadline) {
			t.Fatalf("no ready worker: %v", c.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func TestWorkerFailureContainment(t *testing.T) {
	t.Setenv("TEST_GATEWAY_SECRET", "private")
	s := Supervisor{StartupTimeout: 2 * time.Second}
	good, err := s.Factory(ch.ConnectorConfig{ID: "a", TenantID: "good", Platform: ch.PlatformSlack}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- good.Start(ctx) }()
	waitConnected(t, good)
	var pid int
	send := func() {
		t.Helper()
		ref, err := good.Send(ctx, "room", "thread", ch.OutboundMessage{Text: "ping"})
		var next int
		if _, e := fmt.Sscanf(ref, "good/room/thread/ping/%d", &next); e != nil || err != nil || next == os.Getpid() || (pid != 0 && pid != next) {
			t.Fatalf("healthy worker disrupted: %s %v", ref, err)
		}
		pid = next
	}
	send()
	rooms, err := good.(ch.ChannelLister).ListPlatformChannels(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].ID != "room" {
		t.Fatalf("list: %v %v", rooms, err)
	}
	for _, mode := range []string{"crash", "hang", "rejected", "memory"} {
		if mode == "memory" && !canExhaust {
			continue
		}
		bad, err := s.Factory(ch.ConnectorConfig{ID: "b", TenantID: "bad", Name: mode, Platform: ch.PlatformDiscord}, nil)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- bad.Start(ctx) }()
		timeout := time.After(6 * time.Second)
		for finished := false; !finished; {
			send()
			select {
			case err := <-result:
				if err == nil || errors.Is(err, ch.ErrConnectorConfig) != (mode == "rejected") {
					t.Fatalf("%s: %v", mode, err)
				}
				finished = true
			case <-time.After(10 * time.Millisecond):
			case <-timeout:
				t.Fatalf("failed to reap %s", mode)
			}
		}
	}
	send()
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown timed out")
	}
}
