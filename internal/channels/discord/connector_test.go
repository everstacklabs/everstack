package discord

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/everstacklabs/everstack/internal/channels"
	"github.com/gorilla/websocket"
)

type gatewayDiscovery string

func (g gatewayDiscovery) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(fmt.Sprintf(`{"url":%q}`, g))),
	}, nil
}

// Use the real discordgo handshake. Open can succeed with no user in State.
func localConnector(t *testing.T, packet string, closeCode int) *Connector {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(8 * time.Second))
		if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`)); err != nil {
			t.Error(err)
			return
		}
		var identify struct{ Op int }
		if err := ws.ReadJSON(&identify); err != nil || identify.Op != 2 {
			t.Errorf("expected IDENTIFY, got op %d, err %v", identify.Op, err)
			return
		}
		if closeCode != 0 {
			_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(closeCode, "rejected"))
			return
		}
		if err := ws.WriteMessage(websocket.TextMessage, []byte(packet)); err != nil {
			t.Error(err)
			return
		}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	c, err := NewConnector(channels.ConnectorConfig{Credentials: map[string]any{"bot_token": "local-test"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.session.Client.Transport = gatewayDiscovery("ws" + strings.TrimPrefix(server.URL, "http"))
	t.Cleanup(func() { _ = c.Stop(context.Background()) })
	return c
}

func TestDiscordMissingIdentity(t *testing.T) {
	c := localConnector(t, `{"op":0,"t":"READY","s":1,"d":{"session_id":"test"}}`, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := c.Start(ctx); err == nil || ctx.Err() != nil || c.Status() != channels.StatusError {
		t.Fatalf("expected an immediate connector error, got %v, status %s", err, c.Status())
	}
}

func TestDiscordDisallowedIntentsStopRetries(t *testing.T) {
	c := localConnector(t, "", 4014)
	var retries int
	rc := channels.NewReconnectingConnector(c, func() (channels.Connector, error) {
		retries++
		return c, nil
	}, channels.ReconnectConfig{InitialDelay: time.Millisecond, MaxRetries: 2})
	err := rc.Start(t.Context())
	if !errors.Is(err, channels.ErrConnectorConfig) || retries != 0 || rc.Status() != channels.StatusError {
		t.Fatalf("expected one terminal rejection, got %v, retries=%d, status=%s", err, retries, rc.Status())
	}
}

func TestDiscordTransientFailureReconnects(t *testing.T) {
	first := localConnector(t, "", 4000)
	next := localConnector(t, `{"op":0,"t":"READY","s":1,"d":{"session_id":"ok","user":{"id":"bot"}}}`, 0)
	rc := channels.NewReconnectingConnector(first, func() (channels.Connector, error) {
		return next, nil
	}, channels.ReconnectConfig{InitialDelay: time.Millisecond, MaxRetries: 2})
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- rc.Start(ctx) }()
	for next.Status() != channels.StatusConnected {
		select {
		case err := <-done:
			t.Fatalf("stopped before reconnecting: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if rc.Status() != channels.StatusConnected || next.botID() != "bot" {
		t.Fatalf("expected connected bot, got %s", rc.Status())
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v", err)
	}
}

func TestDiscordEventPanicDoesNotStopHandler(t *testing.T) {
	c, err := NewConnector(channels.ConnectorConfig{Credentials: map[string]any{"bot_token": "local-test"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.session.State.User = &discordgo.User{ID: "bot"}
	if err := c.session.State.ChannelAdd(&discordgo.Channel{ID: "dm", Type: discordgo.ChannelTypeDM}); err != nil {
		t.Fatal(err)
	}
	var calls int
	c.handler = func(context.Context, channels.InboundMessage) error {
		calls++
		if calls == 1 {
			panic("sensitive event")
		}
		return nil
	}
	c.onMessageCreate(c.session, &discordgo.MessageCreate{})
	c.onInteractionCreate(c.session, &discordgo.InteractionCreate{})
	event := &discordgo.MessageCreate{Message: &discordgo.Message{
		Author: &discordgo.User{ID: "user"}, Content: "hi", ChannelID: "dm",
	}}
	c.onMessageCreate(c.session, event)
	c.onMessageCreate(c.session, event)
	if calls != 2 {
		t.Fatalf("handler calls = %d, want 2", calls)
	}
}
