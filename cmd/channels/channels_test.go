package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	channelsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/channels/v1/channelsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type channelsHandler struct {
	channelsconnect.UnimplementedChannelsServiceHandler
	empty    bool
	created  *channelsv1.CreateChannelRequest
	deleted  string
	tested   string
	channels []*channelsv1.ChannelConfig
	updated  *channelsv1.UpdateChannelRequest
	statuses *channelsv1.ListChannelStatusesRequest
	sessions *channelsv1.ListChannelSessionsRequest
}

func (h *channelsHandler) UpdateChannel(_ context.Context, req *connect.Request[channelsv1.UpdateChannelRequest]) (*connect.Response[channelsv1.UpdateChannelResponse], error) {
	h.updated = req.Msg
	channel := &channelsv1.ChannelConfig{Id: req.Msg.GetId(), Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK, Enabled: true, SessionMode: channelsv1.SessionMode_SESSION_MODE_THREAD}
	if req.Msg.Name != nil {
		channel.Name = req.Msg.GetName()
	}
	if req.Msg.Enabled != nil {
		channel.Enabled = req.Msg.GetEnabled()
	}
	return connect.NewResponse(&channelsv1.UpdateChannelResponse{Channel: channel}), nil
}

func (h *channelsHandler) ListChannelStatuses(_ context.Context, req *connect.Request[channelsv1.ListChannelStatusesRequest]) (*connect.Response[channelsv1.ListChannelStatusesResponse], error) {
	h.statuses = req.Msg
	return connect.NewResponse(&channelsv1.ListChannelStatusesResponse{Statuses: []*channelsv1.ChannelStatusInfo{{ChannelId: "channel-1", Status: channelsv1.ChannelStatus_CHANNEL_STATUS_CONNECTED, MessagesReceived: 5, MessagesSent: 4, ActiveSessions: 2}}}), nil
}

func (h *channelsHandler) ListChannelSessions(_ context.Context, req *connect.Request[channelsv1.ListChannelSessionsRequest]) (*connect.Response[channelsv1.ListChannelSessionsResponse], error) {
	h.sessions = req.Msg
	return connect.NewResponse(&channelsv1.ListChannelSessionsResponse{Sessions: []*channelsv1.ChannelSessionMapping{{Id: "mapping-1", ChannelConfigId: req.Msg.GetChannelId(), PlatformChannelRef: "C123", PlatformUserId: "U123", PlatformUserName: "Ada", AgentSessionId: "session-1", LastMessageAt: timestamppb.New(time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC))}}}), nil
}

func (h *channelsHandler) ListChannels(context.Context, *connect.Request[channelsv1.ListChannelsRequest]) (*connect.Response[channelsv1.ListChannelsResponse], error) {
	if h.empty {
		return connect.NewResponse(&channelsv1.ListChannelsResponse{}), nil
	}
	if h.channels != nil {
		return connect.NewResponse(&channelsv1.ListChannelsResponse{Channels: h.channels}), nil
	}
	credentials, _ := structpb.NewStruct(map[string]any{"bot_token": "must-not-render"})
	platformConfig, _ := structpb.NewStruct(map[string]any{"prefix": "!", "workspace": "acme"})
	return connect.NewResponse(&channelsv1.ListChannelsResponse{Channels: []*channelsv1.ChannelConfig{{Id: "channel-1", Name: "support", Platform: channelsv1.Platform_PLATFORM_SLACK, Enabled: true, Credentials: credentials, PlatformConfig: platformConfig, SessionMode: channelsv1.SessionMode_SESSION_MODE_THREAD}}}), nil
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

func TestCreateParsesTypedSettings(t *testing.T) {
	handler := &channelsHandler{}
	_, _, err := executeChannels(t, newChannelsServer(t, handler).URL, strings.NewReader("{}"), "create", "slack", "--name", "support", "--setting", "allowed_channels=[C1, C2]", "--setting", "notify=false", "--setting", "retries=3")
	if err != nil {
		t.Fatal(err)
	}
	settings := handler.created.GetPlatformConfig().AsMap()
	channels, ok := settings["allowed_channels"].([]any)
	if !ok || len(channels) != 2 || channels[0] != "C1" || channels[1] != "C2" {
		t.Fatalf("allowed_channels=%#v", settings["allowed_channels"])
	}
	if settings["notify"] != false || settings["retries"] != float64(3) {
		t.Fatalf("settings=%#v", settings)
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

func TestUpdateSendsOnlyChangedFieldsAndNeverPrintsCredentials(t *testing.T) {
	handler := &channelsHandler{}
	server := newChannelsServer(t, handler)
	credentials := t.TempDir() + "/credentials.json"
	if err := os.WriteFile(credentials, []byte(`{"bot_token":"secret-value"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"update", "support", "--name", "production", "--enabled=false", "--credentials-file", credentials, "--setting", "prefix=?"}
	out, stderr, err := executeChannels(t, server.URL, nil, args...)
	if err != nil || !strings.Contains(out, "production") {
		t.Fatalf("table output=%q stderr=%q err=%v", out, stderr, err)
	}
	jsonArgs := append([]string{"-o", "json"}, args...)
	jsonOut, jsonErr, err := executeChannels(t, server.URL, nil, jsonArgs...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+stderr+jsonOut+jsonErr, "secret-value") || strings.Contains(jsonOut, "credentials") {
		t.Fatalf("credentials leaked: table=%q JSON=%q stderr=%q", out, jsonOut, stderr+jsonErr)
	}
	var decoded channelView
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || decoded.Name != "production" || decoded.Enabled {
		t.Fatalf("JSON output=%s err=%v", jsonOut, err)
	}
	req := handler.updated
	if req.GetId() != "channel-1" || req.GetTenantId() != "tenant-1" || req.Name == nil || req.GetName() != "production" || req.Enabled == nil || req.GetEnabled() || req.GetCredentials().AsMap()["bot_token"] != "secret-value" || req.GetPlatformConfig().AsMap()["prefix"] != "?" || req.GetPlatformConfig().AsMap()["workspace"] != "acme" || req.AgentId != nil || req.SessionMode != nil || req.MaxMessagesPerMinute != nil || req.MaxSessionsPerUser != nil || req.ResponseFormat != nil || req.MaxResponseLength != nil || req.MaxTokensPerDay != nil || req.IdleSessionTtlSeconds != nil || req.CoalesceWindowMs != nil || req.InstanceAffinity != nil {
		t.Fatalf("update request=%+v", req)
	}
}

func TestUpdateParsesTypedSettingsAndRejectsTypeChanges(t *testing.T) {
	current, err := structpb.NewStruct(map[string]any{"allowed_channels": []any{"C0"}, "notify": true})
	if err != nil {
		t.Fatal(err)
	}
	handler := &channelsHandler{channels: []*channelsv1.ChannelConfig{{Id: "channel-1", Name: "support", PlatformConfig: current}}}
	server := newChannelsServer(t, handler)
	_, _, err = executeChannels(t, server.URL, nil, "update", "support", "--setting", "allowed_channels=[C1, C2]", "--setting", "notify=false")
	if err != nil {
		t.Fatal(err)
	}
	settings := handler.updated.GetPlatformConfig().AsMap()
	channels, ok := settings["allowed_channels"].([]any)
	if !ok || len(channels) != 2 || channels[0] != "C1" || channels[1] != "C2" || settings["notify"] != false {
		t.Fatalf("settings=%#v", settings)
	}

	handler.updated = nil
	_, _, err = executeChannels(t, server.URL, nil, "update", "support", "--setting", "allowed_channels=C1")
	if err == nil || !strings.Contains(err.Error(), "allowed_channels") || !strings.Contains(err.Error(), "list") {
		t.Fatalf("err=%v", err)
	}
	if handler.updated != nil {
		t.Fatalf("update sent after type mismatch: %+v", handler.updated)
	}
}

func TestUpdateRefusesEmptyOrNullCredentials(t *testing.T) {
	for _, content := range []string{"", " \n", "null\n", "{}\n"} {
		t.Run(strings.TrimSpace(content), func(t *testing.T) {
			handler := &channelsHandler{}
			path := filepath.Join(t.TempDir(), "credentials.yaml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, err := executeChannels(t, newChannelsServer(t, handler).URL, nil, "update", "support", "--credentials-file", path)
			if err == nil || !strings.Contains(err.Error(), "non-empty") {
				t.Fatalf("content=%q err=%v", content, err)
			}
			if handler.updated != nil {
				t.Fatalf("update sent with content %q", content)
			}
		})
	}
}

func TestStatusSendsTenantAndPrintsTableAndJSON(t *testing.T) {
	handler := &channelsHandler{}
	server := newChannelsServer(t, handler)
	out, _, err := executeChannels(t, server.URL, nil, "status")
	if err != nil || !strings.Contains(out, "CHANNEL ID") || !strings.Contains(out, "connected") {
		t.Fatalf("table output=%q err=%v", out, err)
	}
	jsonOut, _, err := executeChannels(t, server.URL, nil, "-o", "json", "status")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || len(decoded["statuses"].([]any)) != 1 {
		t.Fatalf("JSON output=%s err=%v", jsonOut, err)
	}
	if handler.statuses.GetTenantId() != "tenant-1" {
		t.Fatalf("status request=%+v", handler.statuses)
	}
}

func TestSessionsResolvesChannelAndPrintsTableAndJSON(t *testing.T) {
	handler := &channelsHandler{}
	server := newChannelsServer(t, handler)
	args := []string{"sessions", "support", "--limit", "25"}
	out, _, err := executeChannels(t, server.URL, nil, args...)
	if err != nil || !strings.Contains(out, "AGENT SESSION") || !strings.Contains(out, "session-1") {
		t.Fatalf("table output=%q err=%v", out, err)
	}
	jsonArgs := append([]string{"-o", "json"}, args...)
	jsonOut, _, err := executeChannels(t, server.URL, nil, jsonArgs...)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || len(decoded["sessions"].([]any)) != 1 {
		t.Fatalf("JSON output=%s err=%v", jsonOut, err)
	}
	if handler.sessions.GetChannelId() != "channel-1" || handler.sessions.GetTenantId() != "tenant-1" || handler.sessions.GetLimit() != 25 {
		t.Fatalf("sessions request=%+v", handler.sessions)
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
