package v1

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/query"
	workflows "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

type workflowFixture struct{ nodeType string }

func (workflowFixture) QueryType() string { return "GetWorkflowByID" }
func (f workflowFixture) Handle(context.Context, query.Query) (any, error) {
	return &workflows.WorkflowReadModel{
		Nodes: []byte(fmt.Sprintf(`[
            {"id":"start","type":"start"},
            {"id":"test","type":%q,"config":{"inlineAgent":{"model":"gpt-6-astra"},"model":"gpt-6-astra"}},
            {"id":"end","type":"response"}
        ]`, f.nodeType)),
		Edges: []byte(`[{"source":"start","target":"test"},{"source":"test","target":"end"}]`),
	}, nil
}

type discardEvents struct{}

func (discardEvents) Send(*pb.ExecuteWorkflowEvent) error { return nil }

type studioChatProvider struct{ calls int }

func (*studioChatProvider) Name() string                    { return "studio-test" }
func (*studioChatProvider) SupportsModel(model string) bool { return model == "gpt-6-astra" }
func (p *studioChatProvider) Chat(_ context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if !p.SupportsModel(req.Model) {
		return gw.ChatCompletionResponse{}, fmt.Errorf("unexpected model %q", req.Model)
	}
	p.calls++
	text := "monitor checked"
	return gw.ChatCompletionResponse{Choices: []gw.Choice{{
		Message:      gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{{Type: "text", Text: &text}}},
		FinishReason: "stop",
	}}}, nil
}
func (*studioChatProvider) ChatStream(context.Context, gw.ChatCompletionRequest, func(gw.ChatResponseChunk) error) error {
	return errors.New("unexpected stream")
}

func (*studioChatProvider) Embed(context.Context, gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, errors.New("unexpected embedding")
}

type studioProviderSource struct {
	registry *gw.Registry
	router   *gw.Router
}

func (s studioProviderSource) ProviderBundleForRequest(ctx context.Context) (*gw.Registry, *gw.Router, error) {
	if contextkeys.GetTenantID(ctx) != "workspace-a" || database.TenantSchemaFromContext(ctx) != "workspace-a" {
		return nil, nil, errors.New("no workspace provider")
	}
	return s.registry, s.router, nil
}

func TestStudioResolvesGatewayModelForExecutingWorkspace(t *testing.T) {
	for _, kind := range []string{"agent", "provider"} {
		t.Run(kind, func(t *testing.T) {
			bus := query.NewQueryBus()
			bus.RegisterHandler(workflowFixture{kind})
			ctx := cqrs.WithSystem(context.Background(), &cqrs.System{QueryBus: bus})
			chat := &studioChatProvider{}
			registry := gw.NewRegistry()
			registry.Register(chat)
			source := studioProviderSource{registry, gw.NewRouter(registry, map[string]string{"gpt-6-astra": chat.Name()})}
			srv := CreateServerWithDeps(ctx, source, nil, nil)
			// The request body cannot grant access to another workspace's provider.
			req := connect.NewRequest(&pb.ExecuteWorkflowRequest{WorkflowId: "monitor", TenantId: "workspace-a"})
			run := func(tenant string) error {
				return srv.executeWorkflowInternal(contextkeys.WithTenantID(ctx, tenant), req, discardEvents{}, "manual")
			}
			if err := run("workspace-a"); err != nil {
				t.Fatal(err)
			}
			if chat.calls != 1 {
				t.Fatalf("provider calls = %d, want 1", chat.calls)
			}
			if err := run("workspace-b"); err == nil || !strings.Contains(err.Error(), "no workspace provider") {
				t.Fatalf("other workspace: %v", err)
			}
			if chat.calls != 1 {
				t.Fatalf("other workspace reached provider: %d calls", chat.calls)
			}
		})
	}
}
