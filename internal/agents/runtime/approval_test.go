package runtime

import (
	"context"
	"strings"
	"sync"
	"testing"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

func TestMergeBuiltinApprovals(t *testing.T) {
	t.Run("creates fail closed defaults", func(t *testing.T) {
		got := MergeBuiltinApprovals(nil)
		if got.TimeoutSeconds != 600 || got.DefaultAction != "deny" || got.MatchMode != "exact" {
			t.Fatalf("defaults = %+v", got)
		}
		assertAllBuiltinApprovalTools(t, got.Tools)
	})

	t.Run("preserves settings and patterns without mutating input", func(t *testing.T) {
		cfg := &HITLConfig{Tools: []string{"custom_*"}, TimeoutSeconds: 42, DefaultAction: "approve", MatchMode: "glob"}
		got := MergeBuiltinApprovals(cfg)
		if got == cfg {
			t.Fatal("MergeBuiltinApprovals must return a copy")
		}
		if got.TimeoutSeconds != 42 || got.DefaultAction != "approve" || got.MatchMode != "glob" {
			t.Fatalf("settings changed: %+v", got)
		}
		if len(cfg.Tools) != 1 {
			t.Fatalf("input mutated: %+v", cfg.Tools)
		}
		assertAllBuiltinApprovalTools(t, got.Tools)
	})
}

func TestFilterToolCallsNeedingApprovalAlwaysIncludesBuiltins(t *testing.T) {
	calls := []gw.ToolCall{
		approvalToolCall("builtin", "create_workflow"),
		approvalToolCall("custom", "custom_write"),
	}
	got := FilterToolCallsNeedingApproval(calls, &HITLConfig{Tools: []string{"unrelated_*"}, MatchMode: "glob"})
	if len(got) != 1 || got[0].ID != "builtin" {
		t.Fatalf("matched calls = %+v, want built-in only", got)
	}
}

func assertAllBuiltinApprovalTools(t *testing.T, tools []string) {
	t.Helper()
	seen := make(map[string]int, len(tools))
	for _, name := range tools {
		seen[name]++
	}
	for _, name := range BuiltinApprovalTools {
		if seen[name] != 1 {
			t.Fatalf("tool %q occurs %d times in %v", name, seen[name], tools)
		}
	}
}

func approvalToolCall(id, name string) gw.ToolCall {
	return gw.ToolCall{
		ID:   id,
		Type: "function",
		Function: gw.ToolCallFunction{
			Name:      name,
			Arguments: `{}`,
		},
	}
}

type approvalSequenceProvider struct {
	mu    sync.Mutex
	calls []gw.ToolCall
	seen  int
}

func (*approvalSequenceProvider) Name() string { return "approval-test" }
func (*approvalSequenceProvider) SupportsModel(model string) bool {
	return model == "approval-model"
}
func (p *approvalSequenceProvider) Chat(_ context.Context, _ gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen++
	if p.seen == 1 {
		return gw.ChatCompletionResponse{
			Model: "approval-model",
			Choices: []gw.Choice{{
				Message:      gw.Message{Role: gw.RoleAssistant, ToolCalls: p.calls},
				FinishReason: "tool_calls",
			}},
		}, nil
	}
	done := "done"
	return gw.ChatCompletionResponse{
		Model: "approval-model",
		Choices: []gw.Choice{{
			Message:      gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &done}}},
			FinishReason: "stop",
		}},
	}, nil
}
func (*approvalSequenceProvider) ChatStream(context.Context, gw.ChatCompletionRequest, func(gw.ChatResponseChunk) error) error {
	return nil
}
func (*approvalSequenceProvider) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, nil
}

type approvalCountingInterceptor struct {
	mu     sync.Mutex
	counts map[string]int
}

func newApprovalCountingInterceptor() *approvalCountingInterceptor {
	return &approvalCountingInterceptor{counts: make(map[string]int)}
}
func (*approvalCountingInterceptor) IsSyntheticTool(string) bool { return true }
func (*approvalCountingInterceptor) BuildToolDefinitions(_ context.Context, _ string, names []string) ([]gw.ToolDefinition, error) {
	definitions := make([]gw.ToolDefinition, 0, len(names))
	for _, name := range names {
		definitions = append(definitions, gw.ToolDefinition{
			Type: "function",
			Function: gw.ToolFunctionDef{
				Name:        name,
				Description: "approval test tool",
			},
		})
	}
	return definitions, nil
}
func (i *approvalCountingInterceptor) ExecuteSyntheticTool(_ context.Context, name, _ string) (string, error) {
	i.mu.Lock()
	i.counts[name]++
	i.mu.Unlock()
	return "executed", nil
}
func (*approvalCountingInterceptor) CollectExposedURLs() []string { return nil }
func (i *approvalCountingInterceptor) count(name string) int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.counts[name]
}

func runApprovalLoop(t *testing.T, calls []gw.ToolCall, input *LoopInput, interceptor *approvalCountingInterceptor) *LoopState {
	t.Helper()
	provider := &approvalSequenceProvider{calls: calls}
	registry := gw.NewRegistry()
	registry.Register(provider)
	engine := NewEngine(registry, gw.NewRouter(registry, nil), nil)
	loop := NewLoop(engine, nil, NewEmitter(), LoopConfig{MaxIterations: 3})
	input.SessionID = "approval-session"
	input.TenantID = "approval-tenant"
	input.AgentID = "approval-agent"
	input.Model = "@approval-test/approval-model"
	input.UserInput = "do it"
	input.Interceptor = interceptor
	input.Tools = make([]string, 0, len(calls))
	for _, call := range calls {
		input.Tools = append(input.Tools, call.Function.Name)
	}
	state, err := loop.Run(context.Background(), &LoopState{}, input)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return state
}

func TestBuiltinApprovalLoopContract(t *testing.T) {
	builtin := approvalToolCall("builtin-1", "create_workflow")

	t.Run("nil config denies and never executes", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		state := runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{}, interceptor)
		if interceptor.count("create_workflow") != 0 {
			t.Fatal("built-in tool executed without config")
		}
		assertToolResultContains(t, state, "builtin-1", "no approver is available")
	})

	t.Run("nil channels deny and never execute", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		state := runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
		}, interceptor)
		if interceptor.count("create_workflow") != 0 {
			t.Fatal("built-in tool executed without approval channels")
		}
		assertToolResultContains(t, state, "builtin-1", "no approver is available")
	})

	t.Run("matching human approval executes", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 1)
		go func() {
			req := <-approvalCh
			decisionCh <- ApprovalDecision{ReviewID: req.ReviewID, Action: "approve", ResolvedBy: "human"}
		}()
		runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
		}, interceptor)
		if interceptor.count("create_workflow") != 1 {
			t.Fatalf("executions = %d, want 1", interceptor.count("create_workflow"))
		}
	})

	t.Run("stale review decision is ignored", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 2)
		go func() {
			req := <-approvalCh
			decisionCh <- ApprovalDecision{ReviewID: "another-review", Action: "deny"}
			decisionCh <- ApprovalDecision{ReviewID: req.ReviewID, Action: "approve", ResolvedBy: "human"}
		}()
		runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
		}, interceptor)
		if interceptor.count("create_workflow") != 1 {
			t.Fatalf("executions = %d, want 1", interceptor.count("create_workflow"))
		}
	})

	t.Run("timeout denies built-in despite approve default", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision)
		timedOut := ""
		state := runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{
			HITLConfig: &HITLConfig{Tools: []string{"create_workflow"}, TimeoutSeconds: 1, DefaultAction: "approve", MatchMode: "exact"},
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
			ApprovalTimeout: func(reviewID string) {
				timedOut = reviewID
			},
		}, interceptor)
		if interceptor.count("create_workflow") != 0 {
			t.Fatal("built-in tool executed after timeout")
		}
		if timedOut == "" {
			t.Fatal("timeout was not reported to the loop owner")
		}
		assertToolResultContains(t, state, "builtin-1", "approval_timeout")
	})

	t.Run("automatic approve decision denies built-in", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 1)
		go func() {
			req := <-approvalCh
			decisionCh <- ApprovalDecision{
				ReviewID:  req.ReviewID,
				Action:    "approve",
				Reason:    "reaper_timeout",
				Automatic: true,
			}
		}()
		state := runApprovalLoop(t, []gw.ToolCall{builtin}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
		}, interceptor)
		if interceptor.count("create_workflow") != 0 {
			t.Fatal("built-in tool executed after automatic approval")
		}
		assertToolResultContains(t, state, "builtin-1", "reaper_timeout")
	})

	t.Run("partial per-tool approval denies uncovered built-in", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 1)
		go func() {
			req := <-approvalCh
			decisionCh <- ApprovalDecision{
				ReviewID:   req.ReviewID,
				Action:     "approve",
				ResolvedBy: "human",
				Decisions: []PerToolDecision{{
					ToolCallID: "builtin-1",
					Action:     "approve",
				}},
			}
		}()
		secondBuiltin := approvalToolCall("builtin-2", "update_workflow")
		state := runApprovalLoop(t, []gw.ToolCall{builtin, secondBuiltin}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
		}, interceptor)
		if interceptor.count("create_workflow") != 0 || interceptor.count("update_workflow") != 0 {
			t.Fatalf("partially approved batch executed handlers: %+v", interceptor.counts)
		}
		assertToolResultContains(t, state, "builtin-2", "denied")
	})

	t.Run("mixed batch denial produces a result for every call", func(t *testing.T) {
		interceptor := newApprovalCountingInterceptor()
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 1)
		go func() {
			req := <-approvalCh
			decisionCh <- ApprovalDecision{ReviewID: req.ReviewID, Action: "deny", Reason: "reviewer_denied"}
		}()
		safe := approvalToolCall("safe-1", "read_data")
		state := runApprovalLoop(t, []gw.ToolCall{builtin, safe}, &LoopInput{
			HITLConfig: MergeBuiltinApprovals(nil),
			ApprovalCh: approvalCh,
			DecisionCh: decisionCh,
		}, interceptor)
		if interceptor.count("create_workflow") != 0 || interceptor.count("read_data") != 0 {
			t.Fatalf("denied batch executed handlers: %+v", interceptor.counts)
		}
		assertToolResultContains(t, state, "builtin-1", "reviewer_denied")
		assertToolResultContains(t, state, "safe-1", "Not executed because another tool call in the same batch was denied.")
	})
}

func assertToolResultContains(t *testing.T, state *LoopState, toolCallID, want string) {
	t.Helper()
	for _, message := range state.Messages {
		if message.Role != gw.RoleTool || message.ToolCallID != toolCallID {
			continue
		}
		for _, part := range message.Content {
			if part.Text != nil && strings.Contains(*part.Text, want) {
				return
			}
		}
	}
	t.Fatalf("tool result %q containing %q not found in %+v", toolCallID, want, state.Messages)
}
