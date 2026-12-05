package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/spf13/cobra"
)

type fakeGateway struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
	mu      sync.Mutex
	request *gatewayv1.ChatCompletionRequest
	header  http.Header
	models  []*gatewayv1.ProviderModels
}

func (f *fakeGateway) ListModels(context.Context, *connect.Request[gatewayv1.ListModelsRequest]) (*connect.Response[gatewayv1.ListModelsResponse], error) {
	return connect.NewResponse(&gatewayv1.ListModelsResponse{Providers: f.models}), nil
}

func (f *fakeGateway) ChatCompletion(_ context.Context, req *connect.Request[gatewayv1.ChatCompletionRequest], stream *connect.ServerStream[gatewayv1.ChatCompletionResponse]) error {
	f.mu.Lock()
	f.request = req.Msg
	f.header = req.Header().Clone()
	f.mu.Unlock()
	if err := stream.Send(&gatewayv1.ChatCompletionResponse{
		Id:      "chat_test",
		Model:   req.Msg.GetModel(),
		Choices: []*gatewayv1.Choice{{Message: protoMessage(gatewayv1.Role_ROLE_ASSISTANT, "hel")}},
	}); err != nil {
		return err
	}
	return stream.Send(&gatewayv1.ChatCompletionResponse{
		Id:      "chat_test",
		Model:   req.Msg.GetModel(),
		Choices: []*gatewayv1.Choice{{Message: protoMessage(gatewayv1.Role_ROLE_ASSISTANT, "lo"), FinishReason: "stop"}},
		Usage:   &gatewayv1.Usage{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6},
	})
}

func newFakeServer(t *testing.T, handler gatewayconnect.GatewayServiceHandler) *httptest.Server {
	t.Helper()
	path, connectHandler := gatewayconnect.NewGatewayServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestChatCommandParsesFlagsAndStreams(t *testing.T) {
	fake := &fakeGateway{}
	server := newFakeServer(t, fake)
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"--api-url", server.URL,
		"--api-key", "evs_test_key",
		"chat", "hello",
		"-m", "model-a",
		"--system", "be brief",
		"--temperature", "0.4",
		"--max-tokens", "42",
	})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := stdout.String(); got != "hello\n" {
		t.Fatalf("stdout = %q", got)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.request.GetModel() != "model-a" || len(fake.request.GetMessages()) != 2 {
		t.Fatalf("request = %#v", fake.request)
	}
	if got := messageText(fake.request.GetMessages()[0]); got != "be brief" {
		t.Fatalf("system = %q", got)
	}
	if fake.request.GetSampling().GetTemperature() != 0.4 || fake.request.GetSampling().GetMaxTokens() != 42 {
		t.Fatalf("sampling = %#v", fake.request.GetSampling())
	}
	if got := fake.header.Get("x-evs-api-key"); got != "evs_test_key" {
		t.Fatalf("api key header = %q", got)
	}
	if !strings.Contains(stderr.String(), "model-a") || !strings.Contains(stderr.String(), "4 in / 2 out tokens") {
		t.Fatalf("footer = %q", stderr.String())
	}
}

func TestCredentialKindGate(t *testing.T) {
	if err := requireAPIKey(cliruntime.Session{APIKey: "key"}); err != nil {
		t.Fatal(err)
	}
	err := requireAPIKey(cliruntime.Session{AccessToken: "header.payload.signature"})
	if err == nil || !strings.Contains(err.Error(), "Settings > Vault > API Keys") {
		t.Fatalf("error = %v", err)
	}
	err = requireAPIKey(cliruntime.Session{APIKey: "stored", AccessToken: "login"})
	if err == nil {
		t.Fatal("expected the login credential to win and be rejected")
	}
}

func TestParseSlash(t *testing.T) {
	command, args := parseSlash("  /compare model-a model-b  ")
	if command != "/compare" || len(args) != 2 || args[0] != "model-a" || args[1] != "model-b" {
		t.Fatalf("got %q %#v", command, args)
	}
}

func TestJSONOutputShape(t *testing.T) {
	var output bytes.Buffer
	want := Result{Text: "hello", Model: "model-a", LatencyMS: 12, PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6, RequestID: "chat_test"}
	if err := writeJSON(&output, want); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"text", "model", "latency_ms", "prompt_tokens", "completion_tokens", "total_tokens", "request_id"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("missing %q in %s", key, output.String())
		}
	}
}

func TestResolveModelUsesFirstRoutableModel(t *testing.T) {
	fake := &fakeGateway{models: []*gatewayv1.ProviderModels{
		{Provider: "first", Models: []string{"model-first", "model-second"}},
		{Provider: "later", Models: []string{"model-third"}},
	}}
	server := newFakeServer(t, fake)
	factory := client.New(client.Options{APIURL: server.URL, APIKey: "key"})
	model, defaulted, err := resolveModel(context.Background(), factory.Gateway(), "")
	if err != nil {
		t.Fatal(err)
	}
	if model != "model-first" || !defaulted {
		t.Fatalf("model = %q, defaulted = %v", model, defaulted)
	}
}

func TestCompleteConsumesStreamingResponses(t *testing.T) {
	fake := &fakeGateway{}
	server := newFakeServer(t, fake)
	factory := client.New(client.Options{APIURL: server.URL, APIKey: "key"})
	var chunks []string
	result, err := complete(context.Background(), factory.GatewayStreaming(), completionRequest("model-a", &flags{}, []message{{Role: gatewayv1.Role_ROLE_USER, Text: "hi"}}), func(text string) {
		chunks = append(chunks, text)
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "hello" || strings.Join(chunks, "") != "hello" {
		t.Fatalf("result = %#v, chunks = %#v", result, chunks)
	}
	if result.RequestID != "chat_test" || result.TotalTokens != 6 {
		t.Fatalf("metadata = %#v", result)
	}
}
