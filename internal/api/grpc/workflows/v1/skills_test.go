package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/query"
	workflows "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

type skillWorkflowFixture struct{}

func (skillWorkflowFixture) QueryType() string { return "GetWorkflowByID" }
func (skillWorkflowFixture) Handle(context.Context, query.Query) (any, error) {
	return &workflows.WorkflowReadModel{Nodes: []byte(`[
      {"id":"start","type":"start","config":{"skills":[{"name":"routing","description":"Choose a department","content":"Return Finance for invoices."},{"name":"private","description":"Do not offer","content":"Hidden secret skill"}]}},
      {"id":"agent","type":"agent","config":{"inlineAgent":{"model":"gpt-6-astra","skills":[{"name":"routing","content":"Other version"}]},"skillNames":["routing"],"inputTemplate":"Classify {{$input.ticket}}"}},
      {"id":"response","type":"response"}]`),
		Edges: []byte(`[{"source":"start","target":"agent"},{"source":"agent","target":"response"}]`)}, nil
}

// Exercise the real loop and synthetic tool interceptor with a recording
// provider. The full instructions must only be visible after use_skill.
type skillChat struct{ studioChatProvider }

func (p *skillChat) Chat(_ context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.calls++
	encoded, _ := json.Marshal(req)
	raw := string(encoded)
	if strings.Contains(raw, "Hidden secret") || strings.Contains(raw, "Other version") || strings.Contains(raw, "Do not offer") {
		return gw.ChatCompletionResponse{}, fmt.Errorf("unselected or superseded skill leaked")
	}
	if p.calls == 1 {
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "use_skill" || strings.Contains(raw, "Return Finance") || !strings.Contains(raw, "Choose a department") {
			return gw.ChatCompletionResponse{}, fmt.Errorf("invalid tool or manifest")
		}
		var user []string
		for _, msg := range req.Messages {
			if msg.Role == gw.RoleUser {
				user = append(user, *msg.Content[0].Text)
			}
		}
		if strings.Join(user, "|") != "old|Classify invoice" {
			return gw.ChatCompletionResponse{}, fmt.Errorf("unexpected user history %v", user)
		}
		return gw.ChatCompletionResponse{Choices: []gw.Choice{{FinishReason: "tool_calls", Message: gw.Message{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{
			ID: "load-routing", Type: "function", Function: gw.ToolCallFunction{Name: "use_skill", Arguments: `{"skill_name":"routing"}`},
		}}}}}}, nil
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != gw.RoleTool || last.ToolCallID != "load-routing" || !strings.Contains(*last.Content[0].Text, "Return Finance for invoices.") {
		return gw.ChatCompletionResponse{}, fmt.Errorf("no skill result")
	}
	text := "Finance"
	return gw.ChatCompletionResponse{Choices: []gw.Choice{{
		Message: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &text}}}, FinishReason: "stop",
	}}}, nil
}

func TestStudioAgentLoadsSelectedSkillWithoutSandbox(t *testing.T) {
	bus := query.NewQueryBus()
	bus.RegisterHandler(skillWorkflowFixture{})
	ctx := contextkeys.WithTenantID(cqrs.WithSystem(context.Background(), &cqrs.System{QueryBus: bus}), "workspace-a")
	chat := &skillChat{}
	registry := gw.NewRegistry()
	registry.Register(chat)
	source := studioProviderSource{registry, gw.NewRouter(registry, map[string]string{"gpt-6-astra": chat.Name()})}
	server := CreateServerWithDeps(ctx, source, nil, nil)
	req := connect.NewRequest(&pb.ExecuteWorkflowRequest{WorkflowId: "test", Messages: []*pb.ChatMessage{
		{Role: "user", Content: "old"}, {Role: "assistant", Content: "ok"}, {Role: "user", Content: `{"ticket":"invoice"}`},
	}})
	out := &childOutput{}
	if err := server.executeWorkflowInternal(ctx, req, out, "manual"); err != nil {
		t.Fatal(err)
	}
	if chat.calls != 2 || out.content != "Finance" {
		t.Fatalf("calls: %d, content: %q", chat.calls, out.content)
	}
}
