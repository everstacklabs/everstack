package prompts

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

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	promptsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1/promptsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const promptSecret = "prompt-secret-token"

type promptsHandler struct {
	promptsconnect.UnimplementedPromptServiceHandler
	empty          bool
	created        *promptsv1.CreatePromptRequest
	createdVersion *promptsv1.CreatePromptVersionRequest
	deletedID      string
	getRequests    []*promptsv1.GetPromptRequest
	labelsRequest  *promptsv1.SetPromptLabelsRequest
	updated        *promptsv1.UpdatePromptRequest
	latestMessages []*promptsv1.PromptMessage
}

func (h *promptsHandler) UpdatePrompt(_ context.Context, req *connect.Request[promptsv1.UpdatePromptRequest]) (*connect.Response[promptsv1.UpdatePromptResponse], error) {
	h.updated = req.Msg
	return connect.NewResponse(&promptsv1.UpdatePromptResponse{Prompt: &promptsv1.Prompt{Id: req.Msg.GetId()}}), nil
}

func testPrompt() *promptsv1.Prompt {
	return &promptsv1.Prompt{Id: "prompt-1", Name: "support-reply", Description: "Reply to support", Tags: []string{"support"}, LatestVersion: 2, VersionCount: 2, Labels: map[string]int32{"production": 2}, UpdatedAt: timestamppb.Now()}
}

func testVersion() *promptsv1.PromptVersion {
	config, _ := structpb.NewStruct(map[string]any{"api_token": promptSecret, "model": "gpt-test"})
	return &promptsv1.PromptVersion{Id: "version-2", PromptId: "prompt-1", Version: 2, Messages: []*promptsv1.PromptMessage{{Role: "system", Content: "Be helpful"}}, Config: config, Labels: []string{"production"}, CommitMessage: "Improve tone", CreatedAt: timestamppb.Now()}
}

func (h *promptsHandler) ListPrompts(_ context.Context, req *connect.Request[promptsv1.ListPromptsRequest]) (*connect.Response[promptsv1.ListPromptsResponse], error) {
	if h.empty || req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&promptsv1.ListPromptsResponse{}), nil
	}
	return connect.NewResponse(&promptsv1.ListPromptsResponse{Prompts: []*promptsv1.Prompt{testPrompt()}}), nil
}

func (h *promptsHandler) GetPrompt(_ context.Context, req *connect.Request[promptsv1.GetPromptRequest]) (*connect.Response[promptsv1.GetPromptResponse], error) {
	h.getRequests = append(h.getRequests, req.Msg)
	if req.Msg.GetName() == "support-reply" || req.Msg.GetId() == "prompt-1" {
		return connect.NewResponse(&promptsv1.GetPromptResponse{Prompt: testPrompt()}), nil
	}
	return nil, connect.NewError(connect.CodeNotFound, nil)
}

func (h *promptsHandler) CreatePrompt(_ context.Context, req *connect.Request[promptsv1.CreatePromptRequest]) (*connect.Response[promptsv1.CreatePromptResponse], error) {
	h.created = req.Msg
	return connect.NewResponse(&promptsv1.CreatePromptResponse{Prompt: &promptsv1.Prompt{Id: "prompt-new", Name: req.Msg.GetName(), Description: req.Msg.GetDescription(), Tags: req.Msg.GetTags(), LatestVersion: 1, VersionCount: 1}}), nil
}

func (h *promptsHandler) CreatePromptVersion(_ context.Context, req *connect.Request[promptsv1.CreatePromptVersionRequest]) (*connect.Response[promptsv1.CreatePromptVersionResponse], error) {
	h.createdVersion = req.Msg
	version := testVersion()
	version.Messages = req.Msg.GetMessages()
	version.Config = req.Msg.GetConfig()
	version.Labels = req.Msg.GetLabels()
	version.CommitMessage = req.Msg.GetCommitMessage()
	return connect.NewResponse(&promptsv1.CreatePromptVersionResponse{Version: version}), nil
}

func (h *promptsHandler) ListPromptVersions(_ context.Context, req *connect.Request[promptsv1.ListPromptVersionsRequest]) (*connect.Response[promptsv1.ListPromptVersionsResponse], error) {
	if req.Msg.GetOffset() > 0 {
		return connect.NewResponse(&promptsv1.ListPromptVersionsResponse{}), nil
	}
	return connect.NewResponse(&promptsv1.ListPromptVersionsResponse{Versions: []*promptsv1.PromptVersion{testVersion()}}), nil
}

func (h *promptsHandler) GetPromptVersion(context.Context, *connect.Request[promptsv1.GetPromptVersionRequest]) (*connect.Response[promptsv1.GetPromptVersionResponse], error) {
	version := testVersion()
	if h.latestMessages != nil {
		version.Messages = h.latestMessages
	}
	return connect.NewResponse(&promptsv1.GetPromptVersionResponse{Version: version}), nil
}

func (h *promptsHandler) SetPromptLabels(_ context.Context, req *connect.Request[promptsv1.SetPromptLabelsRequest]) (*connect.Response[promptsv1.SetPromptLabelsResponse], error) {
	h.labelsRequest = req.Msg
	return connect.NewResponse(&promptsv1.SetPromptLabelsResponse{Version: &promptsv1.PromptVersion{PromptId: req.Msg.GetPromptId(), Version: req.Msg.GetVersion(), Labels: req.Msg.GetLabels()}}), nil
}

func (h *promptsHandler) DeletePrompt(_ context.Context, req *connect.Request[promptsv1.DeletePromptRequest]) (*connect.Response[promptsv1.DeletePromptResponse], error) {
	h.deletedID = req.Msg.GetId()
	return connect.NewResponse(&promptsv1.DeletePromptResponse{Success: true, Message: "archived"}), nil
}

func TestListAndGetSupportJSONEmptyAndNameOrID(t *testing.T) {
	handler := &promptsHandler{}
	server := newPromptsServer(t, handler)
	table, _, err := executePrompts(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ID", "NAME", "VERSIONS", "support-reply"} {
		if !strings.Contains(table, want) {
			t.Fatalf("list table missing %q:\n%s", want, table)
		}
	}
	jsonOut, _, err := executePrompts(t, server.URL, nil, "-o", "json", "get", "support-reply")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode get JSON: %v\n%s", err, jsonOut)
	}
	if decoded["name"] != "support-reply" {
		t.Fatalf("get JSON = %s", jsonOut)
	}
	if _, _, err := executePrompts(t, server.URL, nil, "get", "prompt-1"); err != nil {
		t.Fatal(err)
	}
	if len(handler.getRequests) != 3 {
		t.Fatalf("get requests = %d, want 3", len(handler.getRequests))
	}

	handler.empty = true
	empty, _, err := executePrompts(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(empty, "evs prompts push") {
		t.Fatalf("empty state = %q", empty)
	}
}

func TestPushCreatesPromptAndVersionWithoutPrintingBody(t *testing.T) {
	handler := &promptsHandler{}
	server := newPromptsServer(t, handler)
	const body = "A private prompt body"
	out, _, err := executePrompts(t, server.URL, strings.NewReader(body), "push", "new-prompt", "-f", "-", "--role", "system", "--description", "New prompt", "--tag", "support")
	if err != nil {
		t.Fatal(err)
	}
	if handler.created == nil || handler.created.GetName() != "new-prompt" || handler.created.GetMessages()[0].GetRole() != "system" || handler.created.GetMessages()[0].GetContent() != body {
		t.Fatalf("create request = %#v", handler.created)
	}
	if strings.Contains(out, body) || !strings.Contains(out, "Created prompt") {
		t.Fatalf("create output = %q", out)
	}

	out, _, err = executePrompts(t, server.URL, strings.NewReader(body), "push", "support-reply", "-f", "-", "--label", "production", "--commit-message", "Improve tone")
	if err != nil {
		t.Fatal(err)
	}
	if handler.createdVersion == nil || handler.createdVersion.GetPromptId() != "prompt-1" || handler.createdVersion.GetMessages()[0].GetContent() != body || handler.createdVersion.GetLabels()[0] != "production" {
		t.Fatalf("version request = %#v", handler.createdVersion)
	}
	if strings.Contains(out, body) || !strings.Contains(out, "Pushed version") {
		t.Fatalf("version output = %q", out)
	}
}

func TestPushNewPromptAppliesLabelsToVersionOne(t *testing.T) {
	handler := &promptsHandler{}
	_, _, err := executePrompts(t, newPromptsServer(t, handler).URL, strings.NewReader("hello"), "push", "new-prompt", "-f", "-", "--label", "production")
	if err != nil {
		t.Fatal(err)
	}
	if handler.labelsRequest == nil || handler.labelsRequest.GetPromptId() != "prompt-new" || handler.labelsRequest.GetVersion() != 1 || strings.Join(handler.labelsRequest.GetLabels(), ",") != "production" {
		t.Fatalf("labels request=%v", handler.labelsRequest)
	}
}

func TestPushReadsYAMLMessageList(t *testing.T) {
	handler := &promptsHandler{}
	file := filepath.Join(t.TempDir(), "prompt.yaml")
	content := "messages:\n  - role: system\n    content: Be concise\n  - role: user\n    content: Answer {{question}}\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := executePrompts(t, newPromptsServer(t, handler).URL, nil, "push", "new-prompt", "-f", file)
	if err != nil {
		t.Fatal(err)
	}
	if got := handler.created.GetMessages(); len(got) != 2 || got[0].GetRole() != "system" || got[1].GetContent() != "Answer {{question}}" {
		t.Fatalf("messages=%v", got)
	}
}

func TestPushSingleMessageRequiresConfirmationWhenLatestIsMultiMessage(t *testing.T) {
	handler := &promptsHandler{latestMessages: []*promptsv1.PromptMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "user"}}}
	server := newPromptsServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executePrompts(t, server.URL, strings.NewReader("replacement"), "push", "support-reply", "-f", "-")
		if err == nil || !strings.Contains(err.Error(), "--yes") {
			t.Fatalf("err=%v", err)
		}
	})
	if handler.createdVersion != nil {
		t.Fatal("version was created without confirmation")
	}
	if _, _, err := executePrompts(t, server.URL, strings.NewReader("replacement"), "--yes", "push", "support-reply", "-f", "-"); err != nil {
		t.Fatal(err)
	}
}

func TestVersionsSupportsJSONAndMasksConfigSecrets(t *testing.T) {
	handler := &promptsHandler{}
	server := newPromptsServer(t, handler)
	table, _, err := executePrompts(t, server.URL, nil, "versions", "support-reply")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table, "Improve tone") || !strings.Contains(table, "production") {
		t.Fatalf("versions table = %q", table)
	}
	jsonOut, _, err := executePrompts(t, server.URL, nil, "-o", "json", "versions", "prompt-1", "--version", "2")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOut, promptSecret) || !strings.Contains(jsonOut, "[REDACTED]") || !strings.Contains(jsonOut, "Be helpful") {
		t.Fatalf("version JSON = %s", jsonOut)
	}
}

func TestDeleteRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &promptsHandler{}
	server := newPromptsServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executePrompts(t, server.URL, nil, "delete", "support-reply")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("delete without confirmation error = %v", err)
		}
	})
	if handler.deletedID != "" {
		t.Fatalf("delete ran without confirmation for %q", handler.deletedID)
	}
	out, _, err := executePrompts(t, server.URL, nil, "--yes", "delete", "prompt-1")
	if err != nil {
		t.Fatal(err)
	}
	if handler.deletedID != "prompt-1" || !strings.Contains(out, "Archived prompt") {
		t.Fatalf("deleted ID = %q, output = %q", handler.deletedID, out)
	}
}

func TestUpdateChangesOnlyPassedMetadataAndPrintsTableAndJSON(t *testing.T) {
	handler := &promptsHandler{}
	server := newPromptsServer(t, handler)
	args := []string{"update", "support-reply", "--name", "support-answer", "--tag", "support", "--tag", "production"}
	out, _, err := executePrompts(t, server.URL, nil, args...)
	if err != nil || !strings.Contains(out, "support-answer") || !strings.Contains(out, "support, production") {
		t.Fatalf("table output = %s, err = %v", out, err)
	}
	jsonArgs := append([]string{"-o", "json"}, args...)
	jsonOut, _, err := executePrompts(t, server.URL, nil, jsonArgs...)
	if err != nil {
		t.Fatal(err)
	}
	var decoded promptSummary
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || decoded.Name != "support-answer" || strings.Join(decoded.Tags, ",") != "support,production" {
		t.Fatalf("JSON output = %s, err = %v", jsonOut, err)
	}
	req := handler.updated
	if req.GetId() != "prompt-1" || req.Name == nil || req.GetName() != "support-answer" || req.Description != nil || !req.GetSetTags() || strings.Join(req.GetTags(), ",") != "support,production" {
		t.Fatalf("update request = %+v", req)
	}
}

func newPromptsServer(t *testing.T, handler promptsconnect.PromptServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := promptsconnect.NewPromptServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executePrompts(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "prompts"}, args...))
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
