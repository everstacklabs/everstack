package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	channelsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

type channelsHandler struct {
	channelsconnect.UnimplementedChannelsServiceHandler
	empty    bool
	created  *channelsv1.CreateChannelRequest
	deleted  string
	tested   string
	channels []*channelsv1.ChannelConfig
}

func (h *channelsHandler) ListChannels(context.Context, *connect.Request[channelsv1.ListChannelsRequest]) (*connect.Response[channelsv1.ListChannelsResponse], error) {
	if h.empty {
		return connect.NewResponse(&channelsv1.ListChannelsResponse{}), nil
	}
	if h.channels != nil {
		return connect.NewResponse(&channelsv1.ListChannelsResponse{Channels: h.channels}), nil
	}
	credentials, _ := structpb.NewStruct(map[string]any{"bot_token": "must-not-render"})
	return connect.NewResponse(&channelsv1.ListChannelsResponse{Channels: []*channelsv1.ChannelConfig{{Id: "channel-1", Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK, Enabled: true, Credentials: credentials, SessionMode: channelsv1.SessionMode_SESSION_MODE_THREAD}}}), nil
}

func (h *channelsHandler) GetChannel(_ context.Context, req *connect.Request[channelsv1.GetChannelRequest]) (*connect.Response[channelsv1.GetChannelResponse], error) {
	if req.Msg.GetId() != "channel-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	credentials, _ := structpb.NewStruct(map[string]any{"signing_secret": "must-not-render"})
	return connect.NewResponse(&channelsv1.GetChannelResponse{Channel: &channelsv1.ChannelConfig{Id: "channel-1", Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK, Enabled: true, Credentials: credentials}}), nil
}

func (h *channelsHandler) CreateChannel(_ context.Context, req *connect.Request[channelsv1.CreateChannelRequest]) (*connect.Response[channelsv1.CreateChannelResponse], error) {
	h.created = req.Msg
	return connect.NewResponse(&channelsv1.CreateChannelResponse{Channel: &channelsv1.ChannelConfig{Id: "channel-new", Name: req.Msg.GetName(), Platform: req.Msg.GetPlatform(), Credentials: req.Msg.GetCredentials()}}), nil
}

func (h *channelsHandler) DeleteChannel(_ context.Context, req *connect.Request[channelsv1.DeleteChannelRequest]) (*connect.Response[channelsv1.DeleteChannelResponse], error) {
	h.deleted = req.Msg.GetId()
	return connect.NewResponse(&channelsv1.DeleteChannelResponse{}), nil
}

func (h *channelsHandler) TestChannel(_ context.Context, req *connect.Request[channelsv1.TestChannelRequest]) (*connect.Response[channelsv1.TestChannelResponse], error) {
	h.tested = req.Msg.GetId()
	return connect.NewResponse(&channelsv1.TestChannelResponse{Success: true, Message: "connected"}), nil
}

func TestListGetAndJSONMaskCredentials(t *testing.T) {
	server := newChannelsServer(t, &channelsHandler{})
	output, _, err := executeChannels(t, server.URL, nil, "list")
	if err != nil || !strings.Contains(output, "support") {
		t.Fatalf("list output=%q err=%v", output, err)
	}
	jsonOutput, _, err := executeChannels(t, server.URL, nil, "-o", "json", "get", "channel-1")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOutput, "must-not-render") || strings.Contains(jsonOutput, "credentials") {
		t.Fatalf("secret leaked: %s", jsonOutput)
	}
}

func TestListEmptyExplainsCreate(t *testing.T) {
	output, _, err := executeChannels(t, newChannelsServer(t, &channelsHandler{empty: true}).URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "evs channels create") {
		t.Fatalf("empty output=%q", output)
	}
}

func TestCreateReadsCredentialsFromStdin(t *testing.T) {
	handler := &channelsHandler{}
	output, stderr, err := executeChannels(t, newChannelsServer(t, handler).URL, strings.NewReader("{\"bot_token\":\"secret-value\"}\n"), "-o", "json", "create", "slack", "--name", "support", "--agent-id", "agent-1", "--setting", "prefix=!")
	if err != nil {
		t.Fatal(err)
	}
	if handler.created.GetCredentials().AsMap()["bot_token"] != "secret-value" || handler.created.GetPlatformConfig().AsMap()["prefix"] != "!" {
		t.Fatalf("request=%v", handler.created)
	}
	if strings.Contains(output+stderr, "secret-value") {
		t.Fatalf("secret leaked: %q %q", output, stderr)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &channelsHandler{}
	server := newChannelsServer(t, handler)
	original := os.Stdin
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("n\n"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	os.Stdin = reader
	_, _, err = executeChannels(t, server.URL, nil, "delete", "channel-1")
	os.Stdin = original
	reader.Close()
	if err == nil || handler.deleted != "" {
		t.Fatalf("delete without confirmation err=%v deleted=%q", err, handler.deleted)
	}
	if _, _, err := executeChannels(t, server.URL, nil, "--yes", "delete", "channel-1"); err != nil {
		t.Fatal(err)
	}
	if handler.deleted != "channel-1" {
		t.Fatalf("deleted=%q", handler.deleted)
	}
}

func TestChannelConnectivityRoundTrip(t *testing.T) {
	handler := &channelsHandler{}
	output, _, err := executeChannels(t, newChannelsServer(t, handler).URL, nil, "test", "channel-1")
	if err != nil {
		t.Fatal(err)
	}
	if handler.tested != "channel-1" || !strings.Contains(output, "connected") {
		t.Fatalf("tested=%q output=%q", handler.tested, output)
	}
}

func TestResolveChannelPrefersIDAndRejectsAmbiguousNames(t *testing.T) {
	handler := &channelsHandler{channels: []*channelsv1.ChannelConfig{
		{Id: "channel-id", Name: "shared"},
		{Id: "other", Name: "channel-id"},
		{Id: "second", Name: "shared"},
	}}
	server := newChannelsServer(t, handler)
	output, _, err := executeChannels(t, server.URL, nil, "get", "channel-id")
	if err != nil || !strings.Contains(output, "channel-id") {
		t.Fatalf("output=%q err=%v", output, err)
	}
	_, _, err = executeChannels(t, server.URL, nil, "get", "shared")
	if err == nil || !strings.Contains(err.Error(), "channel-id") || !strings.Contains(err.Error(), "second") {
		t.Fatalf("err=%v", err)
	}
}

func newChannelsServer(t *testing.T, handler channelsconnect.ChannelsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := channelsconnect.NewChannelsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeChannels(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test", "--tenant-id", "tenant-1", "channels"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}
