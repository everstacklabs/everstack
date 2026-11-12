package playground

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	channelsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
	"github.com/spf13/cobra"
)

type messageHandler struct {
	channelsconnect.UnimplementedChannelsServiceHandler
	tested  string
	success bool
}

func (h *messageHandler) GetChannel(context.Context, *connect.Request[channelsv1.GetChannelRequest]) (*connect.Response[channelsv1.GetChannelResponse], error) {
	return connect.NewResponse(&channelsv1.GetChannelResponse{Channel: &channelsv1.ChannelConfig{Id: "channel-1", Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK}}), nil
}

func (h *messageHandler) ListChannels(context.Context, *connect.Request[channelsv1.ListChannelsRequest]) (*connect.Response[channelsv1.ListChannelsResponse], error) {
	return connect.NewResponse(&channelsv1.ListChannelsResponse{Channels: []*channelsv1.ChannelConfig{{Id: "channel-1", Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK}}}), nil
}

func (h *messageHandler) TestChannel(_ context.Context, req *connect.Request[channelsv1.TestChannelRequest]) (*connect.Response[channelsv1.TestChannelResponse], error) {
	h.tested = req.Msg.GetId()
	return connect.NewResponse(&channelsv1.TestChannelResponse{Success: h.success, Message: "connected"}), nil
}

func TestMessageParsesTextAndRunsConnectivityTest(t *testing.T) {
	handler := &messageHandler{success: true}
	mux := http.NewServeMux()
	path, connectHandler := channelsconnect.NewChannelsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs([]string{"--api-url", server.URL, "--api-key", "test", "--tenant-id", "tenant-1", "playground", "message", "support", "hello"})
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if handler.tested != "channel-1" || !strings.Contains(stdout.String(), "Message text was not sent") {
		t.Fatalf("tested=%q output=%q", handler.tested, stdout.String())
	}
}

func TestMessageReturnsErrorWhenConnectivityTestFails(t *testing.T) {
	handler := &messageHandler{success: false}
	mux := http.NewServeMux()
	path, connectHandler := channelsconnect.NewChannelsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs([]string{"--api-url", server.URL, "--api-key", "test", "--tenant-id", "tenant-1", "playground", "message", "support", "hello"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "connectivity test failed") {
		t.Fatalf("err=%v", err)
	}
}
