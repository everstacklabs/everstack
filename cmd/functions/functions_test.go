package functions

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
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1/functionsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

const functionSecret = "secret-function-token"

type functionsHandler struct {
	functionsconnect.UnimplementedFunctionsServiceHandler
	empty       bool
	created     *functionsv1.CreateFunctionRequest
	deletedID   string
	getByIDHits int
}

func testFunction() *functionsv1.Function {
	parameters, _ := structpb.NewStruct(map[string]any{"api_token": functionSecret, "region": "eu"})
	return &functionsv1.Function{
		Id: "fn-1", Name: "summarize", Description: "Summarize text",
		Mode: functionsv1.ExecutionMode_EXECUTION_MODE_WEBHOOK, Parameters: parameters,
		Webhook:   &functionsv1.WebhookConfig{Url: "https://user:password@example.com/hook?signature=" + functionSecret, Method: "POST", Headers: map[string]string{"Authorization": functionSecret, "Cookie": "session-cookie", "X-Region": "eu"}},
		TimeoutMs: 3000, MemoryMb: 128, MaxRetries: 2, Enabled: true,
	}
}

func (h *functionsHandler) ListFunctions(_ context.Context, req *connect.Request[functionsv1.ListFunctionsRequest]) (*connect.Response[functionsv1.ListFunctionsResponse], error) {
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&functionsv1.ListFunctionsResponse{}), nil
	}
	return connect.NewResponse(&functionsv1.ListFunctionsResponse{Functions: []*functionsv1.Function{testFunction()}, Total: 1}), nil
}

func (h *functionsHandler) GetFunctionByName(_ context.Context, req *connect.Request[functionsv1.GetFunctionByNameRequest]) (*connect.Response[functionsv1.GetFunctionByNameResponse], error) {
	if req.Msg.GetName() != "summarize" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&functionsv1.GetFunctionByNameResponse{Function: testFunction()}), nil
}

func (h *functionsHandler) GetFunction(_ context.Context, req *connect.Request[functionsv1.GetFunctionRequest]) (*connect.Response[functionsv1.GetFunctionResponse], error) {
	h.getByIDHits++
	if req.Msg.GetId() != "fn-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&functionsv1.GetFunctionResponse{Function: testFunction()}), nil
}

func (h *functionsHandler) CreateFunction(_ context.Context, req *connect.Request[functionsv1.CreateFunctionRequest]) (*connect.Response[functionsv1.CreateFunctionResponse], error) {
	h.created = req.Msg
	return connect.NewResponse(&functionsv1.CreateFunctionResponse{Function: &functionsv1.Function{
		Id: "fn-new", Name: req.Msg.GetName(), Description: req.Msg.GetDescription(), Mode: req.Msg.GetMode(),
		Parameters: req.Msg.GetParameters(), Webhook: req.Msg.GetWebhook(), Proxy: req.Msg.GetProxy(), Isolated: req.Msg.GetIsolated(), Enabled: true,
	}}), nil
}

func (h *functionsHandler) DeleteFunction(_ context.Context, req *connect.Request[functionsv1.DeleteFunctionRequest]) (*connect.Response[functionsv1.DeleteFunctionResponse], error) {
	h.deletedID = req.Msg.GetId()
	return connect.NewResponse(&functionsv1.DeleteFunctionResponse{Success: true, Message: "deleted"}), nil
}

func TestListSupportsTableJSONAndEmptyStateWithoutSecrets(t *testing.T) {
	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	table, _, err := executeFunctions(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ID", "NAME", "MODE", "fn-1", "summarize"} {
		if !strings.Contains(table, want) {
			t.Fatalf("table missing %q:\n%s", want, table)
		}
	}
	jsonOut, _, err := executeFunctions(t, server.URL, nil, "-o", "json", "list")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode list JSON: %v\n%s", err, jsonOut)
	}
	if strings.Contains(table+jsonOut, functionSecret) {
		t.Fatalf("function output leaked a secret:\n%s", table+jsonOut)
	}

	handler.empty = true
	empty, _, err := executeFunctions(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty, "evs functions deploy") {
		t.Fatalf("empty state = %q", empty)
	}
}

func TestGetResolvesNameAndID(t *testing.T) {
	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	for _, ref := range []string{"summarize", "fn-1"} {
		out, _, err := executeFunctions(t, server.URL, nil, "get", ref)
		if err != nil {
			t.Fatalf("get %s: %v", ref, err)
		}
		if !strings.Contains(out, "Summarize text") || !strings.Contains(out, "***") || strings.Contains(out, functionSecret) || strings.Contains(out, "session-cookie") || strings.Contains(out, "password@") || strings.Contains(out, "?signature=") {
			t.Fatalf("get %s output = %s", ref, out)
		}
	}
	if handler.getByIDHits != 1 {
		t.Fatalf("GetFunction calls = %d, want 1", handler.getByIDHits)
	}
}

func TestGetShowSecretsPrintsWarningAndRawValues(t *testing.T) {
	server := newFunctionsServer(t, &functionsHandler{})
	out, stderr, err := executeFunctions(t, server.URL, nil, "-o", "json", "get", "summarize", "--show-secrets")
	if err != nil || !strings.Contains(out, functionSecret) || !strings.Contains(out, "session-cookie") || !strings.Contains(out, "password@") || !strings.Contains(stderr, "Warning:") {
		t.Fatalf("out=%q stderr=%q err=%v", out, stderr, err)
	}
}

func TestDeployReadsSourceFromStdinAndSendsRequest(t *testing.T) {
	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	const source = "export default () => 'ok'"
	out, _, err := executeFunctions(t, server.URL, strings.NewReader(source),
		"deploy", "transform", "--mode", "isolated", "--runtime", "node", "--package", "zod", "-f", "-", "--description", "Transform input")
	if err != nil {
		t.Fatal(err)
	}
	if handler.created == nil || handler.created.GetName() != "transform" || handler.created.GetDescription() != "Transform input" {
		t.Fatalf("create request = %#v", handler.created)
	}
	if handler.created.GetIsolated().GetRuntime() != "node" || handler.created.GetIsolated().GetCode() != source || len(handler.created.GetIsolated().GetPackages()) != 1 {
		t.Fatalf("isolated config = %#v", handler.created.GetIsolated())
	}
	if !strings.Contains(out, "Deployed function") || strings.Contains(out, source) {
		t.Fatalf("deploy output = %q", out)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executeFunctions(t, server.URL, nil, "delete", "summarize")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("delete without confirmation error = %v", err)
		}
	})
	if handler.deletedID != "" {
		t.Fatalf("delete ran without confirmation for %q", handler.deletedID)
	}
	out, _, err := executeFunctions(t, server.URL, nil, "--yes", "delete", "fn-1")
	if err != nil {
		t.Fatal(err)
	}
	if handler.deletedID != "fn-1" || !strings.Contains(out, "Deleted function") {
		t.Fatalf("deleted ID = %q, output = %q", handler.deletedID, out)
	}
}

func newFunctionsServer(t *testing.T, handler functionsconnect.FunctionsServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := functionsconnect.NewFunctionsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeFunctions(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "functions"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func withClosedStdin(t *testing.T, run func()) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = original
		_ = read.Close()
	})
	run()
	os.Stdin = original
}
