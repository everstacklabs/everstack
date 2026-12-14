package worker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	api "github.com/everstacklabs/everstack/internal/api/grpc/channels/v1"
	ch "github.com/everstacklabs/everstack/internal/channels"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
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
	if Dispatch(os.Args[1:]) {
		return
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
	if url, ok := p.cfg.PlatformConfig["receiver"].(string); ok {
		response, err := http.Post(url, "text/plain", strings.NewReader(m.Text))
		if err != nil {
			return "", err
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return "", errors.New("delivery failed")
		}
	}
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

type servingStore struct {
	ch.ChannelStore
	record *ch.ChannelConfigRecord
}

func (s servingStore) ListEnabledChannelConfigs(context.Context) ([]*ch.ChannelConfigRecord, error) {
	return []*ch.ChannelConfigRecord{s.record}, nil
}
func (s servingStore) GetChannelConfig(_ context.Context, id, tenant string) (*ch.ChannelConfigRecord, error) {
	if id == s.record.ID && tenant == s.record.TenantID {
		return s.record, nil
	}
	return nil, nil
}

func TestWorkerFailureContainment(t *testing.T) {
	t.Setenv("TEST_GATEWAY_SECRET", "private")
	s := Supervisor{StartupTimeout: 2 * time.Second, Socket: os.Getenv("EVS_WORKER_TEST_SOCKET")}
	var mu sync.Mutex
	delivered := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id string
		if _, err := fmt.Fscan(r.Body, &id); err != nil {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		delivered[id]++
		mu.Unlock()
	}))
	defer receiver.Close()
	const config = "1e1ea56d-55c7-4831-90e7-0a185f7c8056"
	store := servingStore{record: &ch.ChannelConfigRecord{ID: config, TenantID: "good", Enabled: true, Platform: "slack", PlatformConfig: []byte(fmt.Sprintf(`{"receiver":%q}`, receiver.URL))}}
	manager := ch.NewChannelManager(store, nil, nil, "first", nil, nil, nil)
	manager.RegisterFactory(ch.PlatformSlack, s.Factory)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	good := manager.GetConnector(config)
	waitConnected(t, good)
	_, handler := api.CreateServer(ctx, store, manager, nil).RegisterConnectServer()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(contextkeys.WithTenantID(r.Context(), "good")))
	}))
	defer gateway.Close()
	client := channelsconnect.NewChannelsServiceClient(gateway.Client(), gateway.URL)
	var pid, sends int
	send := func() {
		t.Helper()
		check, done := context.WithTimeout(ctx, 2*time.Second)
		defer done()
		rooms, err := client.ListPlatformChannels(check, connect.NewRequest(&pb.ListPlatformChannelsRequest{ChannelConfigId: config}))
		if err != nil || len(rooms.Msg.Channels) != 1 || rooms.Msg.Channels[0].Id != "room" {
			t.Fatalf("gateway list: %v %v", rooms, err)
		}
		sends++
		msg := fmt.Sprintf("ping-%d", sends)
		ref, err := good.Send(check, "room", "thread", ch.OutboundMessage{Text: msg})
		var next int
		if _, e := fmt.Sscanf(ref, "good/room/thread/"+msg+"/%d", &next); e != nil || err != nil || (s.Socket == "" && next == os.Getpid()) || (pid != 0 && pid != next) {
			t.Fatalf("healthy worker disrupted: %s %v", ref, err)
		}
		pid = next
	}
	send()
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
	mu.Lock()
	defer mu.Unlock()
	if len(delivered) != sends {
		t.Fatalf("unique receipts=%d expected=%d", len(delivered), sends)
	}
	for id, n := range delivered {
		if n != 1 {
			t.Fatalf("%s delivered %d times", id, n)
		}
	}
	t.Logf("healthy gateway requests=%d unique deliveries=%d", sends, len(delivered))
}
