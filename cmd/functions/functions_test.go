package functions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1/functionsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const functionSecret = "secret-function-token"

type functionsHandler struct {
	functionsconnect.UnimplementedFunctionsServiceHandler
	empty             bool
	created           *functionsv1.CreateFunctionRequest
	updated           *functionsv1.UpdateFunctionRequest
	updateErr         error
	createCalls       int
	updateCalls       int
	deletedID         string
	getByIDHits       int
	getByNameErr      error
	functionPages     [][]*functionsv1.Function
	functionListCalls int
	invoked           *functionsv1.InvokeFunctionRequest
	invokeResp        *functionsv1.InvokeFunctionResponse
	invokeErr         error
	executions        [][]*functionsv1.FunctionExecution
	nextTokens        []string
	listCalls         int
	listErr           error
	onList            func(int)
	execution         *functionsv1.FunctionExecution
	function          *functionsv1.Function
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
	h.functionListCalls++
	if h.functionPages != nil {
		page := int(req.Msg.GetOffset() / req.Msg.GetLimit())
		if page >= len(h.functionPages) {
			return connect.NewResponse(&functionsv1.ListFunctionsResponse{}), nil
		}
		return connect.NewResponse(&functionsv1.ListFunctionsResponse{Functions: h.functionPages[page]}), nil
	}
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&functionsv1.ListFunctionsResponse{}), nil
	}
	return connect.NewResponse(&functionsv1.ListFunctionsResponse{Functions: []*functionsv1.Function{h.currentFunction()}, Total: 1}), nil
}

func (h *functionsHandler) GetFunctionByName(_ context.Context, req *connect.Request[functionsv1.GetFunctionByNameRequest]) (*connect.Response[functionsv1.GetFunctionByNameResponse], error) {
	if h.getByNameErr != nil {
		return nil, h.getByNameErr
	}
	if req.Msg.GetName() != "summarize" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&functionsv1.GetFunctionByNameResponse{Function: h.currentFunction()}), nil
}

func (h *functionsHandler) GetFunction(_ context.Context, req *connect.Request[functionsv1.GetFunctionRequest]) (*connect.Response[functionsv1.GetFunctionResponse], error) {
	h.getByIDHits++
	if req.Msg.GetId() != "fn-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&functionsv1.GetFunctionResponse{Function: h.currentFunction()}), nil
}

func (h *functionsHandler) currentFunction() *functionsv1.Function {
	if h.function != nil {
		return h.function
	}
	return testFunction()
}

func (h *functionsHandler) CreateFunction(_ context.Context, req *connect.Request[functionsv1.CreateFunctionRequest]) (*connect.Response[functionsv1.CreateFunctionResponse], error) {
	h.createCalls++
	h.created = req.Msg
	return connect.NewResponse(&functionsv1.CreateFunctionResponse{Function: &functionsv1.Function{
		Id: "fn-new", Name: req.Msg.GetName(), Description: req.Msg.GetDescription(), Mode: req.Msg.GetMode(),
		Parameters: req.Msg.GetParameters(), Webhook: req.Msg.GetWebhook(), Proxy: req.Msg.GetProxy(), Isolated: req.Msg.GetIsolated(), Enabled: true,
	}}), nil
}

func (h *functionsHandler) UpdateFunction(_ context.Context, req *connect.Request[functionsv1.UpdateFunctionRequest]) (*connect.Response[functionsv1.UpdateFunctionResponse], error) {
	h.updateCalls++
	h.updated = req.Msg
	if h.updateErr != nil {
		return nil, h.updateErr
	}
	return connect.NewResponse(&functionsv1.UpdateFunctionResponse{Function: &functionsv1.Function{
		Id: req.Msg.GetId(), Name: h.currentFunction().GetName(), Description: h.currentFunction().GetDescription(), Mode: h.currentFunction().GetMode(),
		Parameters: req.Msg.GetParameters(), Webhook: req.Msg.GetWebhook(), Proxy: req.Msg.GetProxy(), Isolated: req.Msg.GetIsolated(), Enabled: true,
	}}), nil
}

func (h *functionsHandler) DeleteFunction(_ context.Context, req *connect.Request[functionsv1.DeleteFunctionRequest]) (*connect.Response[functionsv1.DeleteFunctionResponse], error) {
	h.deletedID = req.Msg.GetId()
	return connect.NewResponse(&functionsv1.DeleteFunctionResponse{Success: true, Message: "deleted"}), nil
}

func (h *functionsHandler) InvokeFunction(_ context.Context, req *connect.Request[functionsv1.InvokeFunctionRequest]) (*connect.Response[functionsv1.InvokeFunctionResponse], error) {
	h.invoked = req.Msg
	if h.invokeErr != nil {
		return nil, h.invokeErr
	}
	response := h.invokeResp
	if response == nil {
		result, _ := structpb.NewValue(map[string]any{"answer": "ok"})
		response = &functionsv1.InvokeFunctionResponse{ExecutionId: "exec-1", Success: true, Result: result, DurationMs: 235}
	}
	return connect.NewResponse(response), nil
}

func (h *functionsHandler) ListFunctionExecutions(_ context.Context, req *connect.Request[functionsv1.ListFunctionExecutionsRequest]) (*connect.Response[functionsv1.ListFunctionExecutionsResponse], error) {
	h.listCalls++
	if h.onList != nil {
		defer h.onList(h.listCalls)
	}
	if h.listErr != nil {
		return nil, h.listErr
	}
	page := h.listCalls - 1
	if page >= len(h.executions) {
		page = len(h.executions) - 1
	}
	if page < 0 {
		return connect.NewResponse(&functionsv1.ListFunctionExecutionsResponse{}), nil
	}
	next := ""
	if page < len(h.nextTokens) {
		next = h.nextTokens[page]
	}
	return connect.NewResponse(&functionsv1.ListFunctionExecutionsResponse{Executions: h.executions[page], NextPageToken: next}), nil
}

func (h *functionsHandler) GetFunctionExecution(_ context.Context, req *connect.Request[functionsv1.GetFunctionExecutionRequest]) (*connect.Response[functionsv1.FunctionExecution], error) {
	if h.execution == nil || req.Msg.GetId() != h.execution.GetId() {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function execution not found"))
	}
	return connect.NewResponse(h.execution), nil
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

func TestDeployFirstDeployCreatesFunction(t *testing.T) {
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
	if handler.createCalls != 1 || handler.updateCalls != 0 {
		t.Fatalf("create calls = %d, update calls = %d", handler.createCalls, handler.updateCalls)
	}
	if !strings.Contains(out, "Created function transform (fn-new)") || strings.Contains(out, source) {
		t.Fatalf("deploy output = %q", out)
	}
}

func TestDeployExistingFunctionUpdatesCodeAndPreservesOmittedSettings(t *testing.T) {
	codeFile := filepath.Join(t.TempDir(), "function.js")
	const source = "export default () => 'new code'"
	if err := os.WriteFile(codeFile, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	parameters, _ := structpb.NewStruct(map[string]any{"region": "eu"})
	handler := &functionsHandler{function: &functionsv1.Function{
		Id: "fn-1", Name: "summarize", Description: "keep me", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED,
		Parameters: parameters, TimeoutMs: 9000, MemoryMb: 256, MaxRetries: 3, Enabled: true,
		Isolated: &functionsv1.IsolatedConfig{
			Runtime: "node", Code: "old code", Packages: []string{"zod"},
			NetworkMode: "whitelist", AllowedHosts: []string{"api.example.com"},
		},
	}}
	server := newFunctionsServer(t, handler)
	out, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "isolated", "--runtime", "node", "-f", codeFile)
	if err != nil {
		t.Fatal(err)
	}
	if handler.createCalls != 0 || handler.updateCalls != 1 || handler.updated == nil {
		t.Fatalf("create calls = %d, update calls = %d, request = %#v", handler.createCalls, handler.updateCalls, handler.updated)
	}
	isolated := handler.updated.GetIsolated()
	if isolated.GetRuntime() != "node" || isolated.GetCode() != source || !reflect.DeepEqual(isolated.GetPackages(), []string{"zod"}) {
		t.Fatalf("isolated update = %#v", isolated)
	}
	if isolated.GetNetworkMode() != "" || isolated.AllowedHosts != nil {
		t.Fatalf("omitted network request = %#v, want empty mode and nil hosts", isolated)
	}
	if handler.updated.Description != nil || handler.updated.Parameters != nil || handler.updated.TimeoutMs != nil || handler.updated.MemoryMb != nil || handler.updated.MaxRetries != nil {
		t.Fatalf("omitted settings were sent: %#v", handler.updated)
	}
	if !strings.Contains(out, "Updated function summarize (fn-1)") {
		t.Fatalf("deploy output = %q", out)
	}
}

func TestDeployExistingFunctionAppliesExplicitNetworkDeny(t *testing.T) {
	codeFile := filepath.Join(t.TempDir(), "function.py")
	if err := os.WriteFile(codeFile, []byte("def handler(input): return input"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := &functionsHandler{function: &functionsv1.Function{
		Id: "fn-1", Name: "summarize", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, Enabled: true,
		Isolated: &functionsv1.IsolatedConfig{Runtime: "python", Code: "old", NetworkMode: "whitelist", AllowedHosts: []string{"api.example.com"}},
	}}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "isolated", "--runtime", "python", "-f", codeFile, "--network", "deny")
	if err != nil {
		t.Fatal(err)
	}
	isolated := handler.updated.GetIsolated()
	if isolated.GetNetworkMode() != "deny" || len(isolated.GetAllowedHosts()) != 0 {
		t.Fatalf("isolated network update = %#v", isolated)
	}
}

func TestDeployCreateOnlyRefusesExistingFunctionWithoutWriting(t *testing.T) {
	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "webhook", "--url", "https://example.com/new", "--create-only")
	if err == nil || !strings.Contains(err.Error(), "function summarize already exists") {
		t.Fatalf("error = %v", err)
	}
	if handler.createCalls != 0 || handler.updateCalls != 0 {
		t.Fatalf("create calls = %d, update calls = %d", handler.createCalls, handler.updateCalls)
	}
}

func TestDeployStructuredOutputIncludesAction(t *testing.T) {
	createHandler := &functionsHandler{}
	createServer := newFunctionsServer(t, createHandler)
	out, _, err := executeFunctions(t, createServer.URL, nil, "-o", "json",
		"deploy", "transform", "--mode", "webhook", "--url", "https://example.com/hook")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("decode deploy JSON: %v\n%s", err, out)
	}
	if decoded["action"] != "created" || decoded["name"] != "transform" || decoded["id"] != "fn-new" {
		t.Fatalf("deploy JSON = %#v", decoded)
	}

	updateHandler := &functionsHandler{}
	updateServer := newFunctionsServer(t, updateHandler)
	out, _, err = executeFunctions(t, updateServer.URL, nil, "-o", "json",
		"deploy", "summarize", "--mode", "webhook", "--url", "https://example.com/new")
	if err != nil {
		t.Fatal(err)
	}
	decoded = nil
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("decode update JSON: %v\n%s", err, out)
	}
	if decoded["action"] != "updated" || decoded["name"] != "summarize" || decoded["id"] != "fn-1" {
		t.Fatalf("update JSON = %#v", decoded)
	}

	yamlHandler := &functionsHandler{}
	yamlServer := newFunctionsServer(t, yamlHandler)
	out, _, err = executeFunctions(t, yamlServer.URL, nil, "-o", "yaml",
		"deploy", "transform", "--mode", "webhook", "--url", "https://example.com/hook")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "action: created") || !strings.Contains(out, "name: transform") {
		t.Fatalf("deploy YAML = %q", out)
	}
}

func TestDeployLookupFallsBackToEveryListPage(t *testing.T) {
	firstPage := make([]*functionsv1.Function, functionPageSize)
	for i := range firstPage {
		firstPage[i] = &functionsv1.Function{Id: fmt.Sprintf("fn-%d", i), Name: fmt.Sprintf("other-%d", i)}
	}
	target := &functionsv1.Function{
		Id: "fn-page-two", Name: "page-two", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_WEBHOOK, Enabled: true,
		Webhook: &functionsv1.WebhookConfig{Url: "https://example.com/old", Method: "PUT"},
	}
	handler := &functionsHandler{
		getByNameErr:  connect.NewError(connect.CodeUnimplemented, errors.New("not supported")),
		functionPages: [][]*functionsv1.Function{firstPage, {target}},
		function:      target,
	}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "page-two", "--mode", "webhook", "--url", "https://example.com/new")
	if err != nil {
		t.Fatal(err)
	}
	if handler.functionListCalls != 2 || handler.updated.GetId() != "fn-page-two" {
		t.Fatalf("list calls = %d, update = %#v", handler.functionListCalls, handler.updated)
	}
}

func TestDeployReportsUpdateErrorsWithoutSuggestingDeletion(t *testing.T) {
	handler := &functionsHandler{updateErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox backend unavailable"))}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "proxy", "--base-url", "https://example.com")
	if err == nil || !strings.Contains(err.Error(), "sandbox backend unavailable") || strings.Contains(err.Error(), "delete") {
		t.Fatalf("error = %v", err)
	}
}

func TestRedeployRefusesAllowHostOutsideWhitelist(t *testing.T) {
	codeFile := filepath.Join(t.TempDir(), "function.js")
	if err := os.WriteFile(codeFile, []byte("export default () => 'ok'"), 0o600); err != nil {
		t.Fatal(err)
	}
	existing := testFunction()
	existing.Mode = functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED
	existing.Isolated = &functionsv1.IsolatedConfig{Runtime: "node", Code: "old", NetworkMode: "deny"}
	handler := &functionsHandler{function: existing}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "isolated", "--runtime", "node", "-f", codeFile, "--allow-host", "api.example.com")
	if err == nil || !strings.Contains(err.Error(), "can only be used with --network whitelist") {
		t.Fatalf("error = %v, want the whitelist refusal", err)
	}
	if handler.updateCalls != 0 {
		t.Fatalf("UpdateFunction called %d times with dropped hosts", handler.updateCalls)
	}
}

func TestRedeployFindsADisabledFunction(t *testing.T) {
	codeFile := filepath.Join(t.TempDir(), "function.js")
	if err := os.WriteFile(codeFile, []byte("export default () => 'ok'"), 0o600); err != nil {
		t.Fatal(err)
	}
	disabled := testFunction()
	disabled.Enabled = false
	handler := &functionsHandler{
		getByNameErr:  connect.NewError(connect.CodeNotFound, errors.New("not found")),
		functionPages: [][]*functionsv1.Function{{disabled}},
	}
	server := newFunctionsServer(t, handler)
	_, stderr, err := executeFunctions(t, server.URL, nil,
		"deploy", disabled.GetName(), "--mode", "isolated", "--runtime", "node", "-f", codeFile)
	if err != nil {
		t.Fatal(err)
	}
	if handler.createCalls != 0 || handler.updateCalls != 1 {
		t.Fatalf("create=%d update=%d, want an update of the disabled function", handler.createCalls, handler.updateCalls)
	}
	if !strings.Contains(stderr, "is disabled") {
		t.Fatalf("stderr=%q", stderr)
	}
}

func TestDeployValidatesAndSendsNetworkSettings(t *testing.T) {
	codeFile := filepath.Join(t.TempDir(), "function.js")
	if err := os.WriteFile(codeFile, []byte("export default () => 'ok'"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{name: "whitelist needs host", args: []string{"--network", "whitelist"}, want: "requires at least one --allow-host"},
		{name: "host needs whitelist", args: []string{"--allow-host", "api.example.com"}, want: "can only be used with --network whitelist"},
		{name: "invalid mode", args: []string{"--network", "private"}, want: "must be deny, allow, or whitelist"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := newFunctionsServer(t, &functionsHandler{})
			args := []string{"deploy", "isolated", "--mode", "isolated", "--runtime", "node", "-f", codeFile}
			_, _, err := executeFunctions(t, server.URL, nil, append(args, test.args...)...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}

	handler := &functionsHandler{}
	server := newFunctionsServer(t, handler)
	_, _, err := executeFunctions(t, server.URL, nil, "deploy", "isolated", "--mode", "isolated", "--runtime", "node", "-f", codeFile,
		"--network", "whitelist", "--allow-host", "api.example.com", "--allow-host", "10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	isolated := handler.created.GetIsolated()
	if isolated.GetNetworkMode() != "whitelist" || len(isolated.GetAllowedHosts()) != 2 {
		t.Fatalf("isolated network config = %#v", isolated)
	}
}

func TestGetShowsIsolatedNetworkMode(t *testing.T) {
	handler := &functionsHandler{function: &functionsv1.Function{
		Id: "fn-1", Name: "summarize", Mode: functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED, Enabled: true,
		Isolated: &functionsv1.IsolatedConfig{Runtime: "python", NetworkMode: "whitelist", AllowedHosts: []string{"api.example.com"}},
	}}
	server := newFunctionsServer(t, handler)
	out, _, err := executeFunctions(t, server.URL, nil, "get", "summarize")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "network_mode:whitelist") || !strings.Contains(out, "api.example.com") || strings.Contains(strings.ToLower(out), "docker") {
		t.Fatalf("get output = %q", out)
	}
}

func TestInvokeReadsEveryInputSource(t *testing.T) {
	file := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(file, []byte(`{"source":"file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		input io.Reader
		args  []string
		want  map[string]any
	}{
		{name: "inline", args: []string{"--input", `{"source":"inline"}`}, want: map[string]any{"source": "inline"}},
		{name: "file", args: []string{"--input-file", file}, want: map[string]any{"source": "file"}},
		{name: "stdin flag", input: strings.NewReader(`{"source":"dash"}`), args: []string{"--input-file", "-"}, want: map[string]any{"source": "dash"}},
		{name: "implicit stdin", input: strings.NewReader(`{"source":"stdin"}`), want: map[string]any{"source": "stdin"}},
		{name: "empty stdin defaults", input: strings.NewReader(""), want: map[string]any{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := &functionsHandler{}
			server := newFunctionsServer(t, handler)
			out, stderr, err := executeFunctions(t, server.URL, test.input, append([]string{"invoke", "summarize"}, test.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if handler.invoked.GetId() != "fn-1" || !mapsEqual(handler.invoked.GetInput().AsMap(), test.want) {
				t.Fatalf("invoke request = %#v, want input %#v", handler.invoked, test.want)
			}
			if !strings.Contains(out, `"answer": "ok"`) || !strings.Contains(stderr, "ok in 235 ms  execution exec-1") {
				t.Fatalf("stdout=%q stderr=%q", out, stderr)
			}
		})
	}
}

func TestInvokeValidatesInputBeforeCallingServer(t *testing.T) {
	for _, test := range []struct {
		name  string
		input io.Reader
		args  []string
		want  string
	}{
		{name: "invalid JSON", args: []string{"--input", "{"}, want: "valid JSON object"},
		{name: "not object", args: []string{"--input", "[]"}, want: "must be a JSON object"},
		{name: "too large", input: strings.NewReader(strings.Repeat("x", maxFunctionInputSize+1)), want: "larger than 1 MiB"},
		{name: "two sources", args: []string{"--input", "{}", "--input-file", "-"}, want: "cannot be used together"},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := &functionsHandler{}
			server := newFunctionsServer(t, handler)
			_, _, err := executeFunctions(t, server.URL, test.input, append([]string{"invoke", "summarize"}, test.args...)...)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if handler.invoked != nil || handler.getByIDHits != 0 {
				t.Fatalf("server was called before validation: invoked=%#v getByID=%d", handler.invoked, handler.getByIDHits)
			}
		})
	}
}

func TestInvokeFailedExecutionAndJSONOutput(t *testing.T) {
	failedHandler := &functionsHandler{invokeResp: &functionsv1.InvokeFunctionResponse{
		ExecutionId: "exec-failed", Success: false, Error: "dependency timed out", ErrorType: "runtime_error", DurationMs: 91,
	}}
	server := newFunctionsServer(t, failedHandler)
	stdout, stderr, err := executeFunctions(t, server.URL, strings.NewReader("{}"), "invoke", "summarize")
	if !errors.Is(err, errFunctionExecutionFailed) || stdout != "" || !strings.Contains(stderr, "runtime_error") || !strings.Contains(stderr, "dependency timed out") {
		t.Fatalf("stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}

	result, _ := structpb.NewValue([]any{"ok", 2.0})
	jsonHandler := &functionsHandler{invokeResp: &functionsv1.InvokeFunctionResponse{
		ExecutionId: "exec-json", Success: true, Result: result, DurationMs: 12,
	}}
	jsonServer := newFunctionsServer(t, jsonHandler)
	stdout, stderr, err = executeFunctions(t, jsonServer.URL, strings.NewReader("{}"), "invoke", "summarize", "--json")
	if err != nil || stderr != "" {
		t.Fatalf("stderr=%q err=%v", stderr, err)
	}
	var decoded invokeView
	if err := json.Unmarshal([]byte(stdout), &decoded); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if decoded.ExecutionID != "exec-json" || !decoded.Success || decoded.DurationMS != 12 {
		t.Fatalf("JSON response = %#v", decoded)
	}
}

func TestMapFunctionExecutionError(t *testing.T) {
	concurrency := mapFunctionExecutionError(connect.NewError(connect.CodeResourceExhausted, errors.New("function execution capacity is exhausted")))
	if !strings.Contains(concurrency.Error(), "too many concurrent executions for this account") {
		t.Fatalf("concurrency error = %v", concurrency)
	}
	capacity := mapFunctionExecutionError(connect.NewError(connect.CodeResourceExhausted, errors.New("function environment capacity reached")))
	if capacity.Error() != "function environment capacity reached" {
		t.Fatalf("capacity error = %v", capacity)
	}
	disabled := mapFunctionExecutionError(connect.NewError(connect.CodeFailedPrecondition, errors.New("function is disabled")))
	if disabled.Error() != "function is disabled" {
		t.Fatalf("disabled error = %v", disabled)
	}
}

func TestLogsListPaginatesToLimit(t *testing.T) {
	handler := &functionsHandler{
		executions: [][]*functionsv1.FunctionExecution{
			{testExecution("exec-4", true, 4), testExecution("exec-3", false, 3)},
			{testExecution("exec-2", true, 2), testExecution("exec-1", true, 1)},
		},
		nextTokens: []string{"page-2", ""},
	}
	server := newFunctionsServer(t, handler)
	out, _, err := executeFunctions(t, server.URL, nil, "logs", "summarize", "--limit", "3")
	if err != nil {
		t.Fatal(err)
	}
	if handler.listCalls != 2 || !strings.Contains(out, "exec-4") || !strings.Contains(out, "exec-3") || !strings.Contains(out, "exec-2") || strings.Contains(out, "exec-1") {
		t.Fatalf("calls=%d output=%q", handler.listCalls, out)
	}

	handler.listCalls = 0
	jsonOut, _, err := executeFunctions(t, server.URL, nil, "logs", "summarize", "--limit", "3", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded []functionExecutionView
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || len(decoded) != 3 {
		t.Fatalf("decode=%v executions=%d output=%s", err, len(decoded), jsonOut)
	}
}

func TestLogsShowsSingleExecutionInFull(t *testing.T) {
	handler := &functionsHandler{execution: testExecution("exec-1", false, 1)}
	server := newFunctionsServer(t, handler)
	out, _, err := executeFunctions(t, server.URL, nil, "logs", "summarize", "--execution", "exec-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Execution ID", "Input preview", `{"prompt":"hello"}`, "Output preview", "dependency timed out", "runtime_error"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestLogsFollowPrintsEachExecutionOnceOldestFirst(t *testing.T) {
	originalInterval := functionLogsFollowInterval
	originalDuration := functionLogsFollowMaxDuration
	functionLogsFollowInterval = time.Millisecond
	functionLogsFollowMaxDuration = time.Second
	t.Cleanup(func() {
		functionLogsFollowInterval = originalInterval
		functionLogsFollowMaxDuration = originalDuration
	})

	ctx, cancel := context.WithCancel(context.Background())
	handler := &functionsHandler{executions: [][]*functionsv1.FunctionExecution{
		{testExecution("exec-2", true, 2), testExecution("exec-1", true, 1)},
		{testExecution("exec-3", false, 3), testExecution("exec-2", true, 2), testExecution("exec-1", true, 1)},
		{testExecution("exec-3", false, 3), testExecution("exec-2", true, 2)},
	}}
	handler.onList = func(call int) {
		if call == 3 {
			cancel()
		}
	}
	server := newFunctionsServer(t, handler)
	out, _, err := executeFunctionsContext(t, server.URL, ctx, nil, "logs", "summarize", "--follow", "--limit", "10")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "exec-1") != 1 || strings.Count(out, "exec-2") != 1 || strings.Count(out, "exec-3") != 1 {
		t.Fatalf("follow output repeated or missed executions:\n%s", out)
	}
	if !(strings.Index(out, "exec-1") < strings.Index(out, "exec-2") && strings.Index(out, "exec-2") < strings.Index(out, "exec-3")) {
		t.Fatalf("follow output is not oldest first:\n%s", out)
	}
}

func TestLogsFollowStopsAtMaximumDuration(t *testing.T) {
	originalInterval := functionLogsFollowInterval
	originalDuration := functionLogsFollowMaxDuration
	functionLogsFollowInterval = time.Millisecond
	functionLogsFollowMaxDuration = 5 * time.Millisecond
	t.Cleanup(func() {
		functionLogsFollowInterval = originalInterval
		functionLogsFollowMaxDuration = originalDuration
	})
	server := newFunctionsServer(t, &functionsHandler{})
	_, stderr, err := executeFunctions(t, server.URL, nil, "logs", "summarize", "--follow")
	if err != nil || !strings.Contains(stderr, "Stopped following function executions after 30 minutes") {
		t.Fatalf("stderr=%q err=%v", stderr, err)
	}
}

func TestLogsFollowStopsAfterConsecutiveErrors(t *testing.T) {
	originalInterval := functionLogsErrorInterval
	originalErrors := functionLogsMaxConsecutiveError
	functionLogsErrorInterval = time.Millisecond
	functionLogsMaxConsecutiveError = 2
	t.Cleanup(func() {
		functionLogsErrorInterval = originalInterval
		functionLogsMaxConsecutiveError = originalErrors
	})
	handler := &functionsHandler{listErr: connect.NewError(connect.CodeUnavailable, errors.New("temporary outage"))}
	server := newFunctionsServer(t, handler)
	_, stderr, err := executeFunctions(t, server.URL, nil, "logs", "summarize", "--follow")
	if err == nil || !strings.Contains(err.Error(), "2 consecutive errors") || handler.listCalls != 2 || !strings.Contains(stderr, "retrying") {
		t.Fatalf("calls=%d stderr=%q err=%v", handler.listCalls, stderr, err)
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

func testExecution(id string, success bool, second int) *functionsv1.FunctionExecution {
	started := time.Date(2026, 11, 13, 10, 0, second, 0, time.UTC)
	execution := &functionsv1.FunctionExecution{
		Id: id, FunctionId: "fn-1", RequestId: "req-" + id, Mode: "isolated", Source: "api",
		StartedAt: timestamppb.New(started), CompletedAt: timestamppb.New(started.Add(250 * time.Millisecond)),
		DurationMs: 250, Success: success, InputPreview: `{"prompt":"hello"}`, OutputPreview: `{"answer":"world"}`,
	}
	if !success {
		execution.ErrorType = "runtime_error"
		execution.ErrorMessage = "dependency timed out"
	}
	return execution
}

func mapsEqual(left, right map[string]any) bool {
	return reflect.DeepEqual(left, right)
}

func executeFunctions(t *testing.T, apiURL string, input io.Reader, args ...string) (string, string, error) {
	t.Helper()
	return executeFunctionsContext(t, apiURL, context.Background(), input, args...)
}

func executeFunctionsContext(t *testing.T, apiURL string, ctx context.Context, input io.Reader, args ...string) (string, string, error) {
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
	err := root.ExecuteContext(ctx)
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

func TestRedeployKeepsTheWebhookMethodWhenNotPassed(t *testing.T) {
	existing := testFunction()
	existing.Webhook.Method = "PUT"
	handler := &functionsHandler{function: existing}
	server := newFunctionsServer(t, handler)
	if _, _, err := executeFunctions(t, server.URL, nil,
		"deploy", "summarize", "--mode", "webhook", "--url", "https://example.com/new"); err != nil {
		t.Fatal(err)
	}
	if got := handler.updated.GetWebhook().GetMethod(); got != "PUT" {
		t.Fatalf("webhook method sent = %q, want the existing PUT kept", got)
	}
}
