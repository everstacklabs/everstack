package deployment

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/stretchr/testify/require"
)

type dispatchFixture struct {
	gw.Provider
	count int
}

func (*dispatchFixture) Name() string                    { return "fixture" }
func (*dispatchFixture) SupportsModel(model string) bool { return model == "test" }
func (p *dispatchFixture) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	p.count++
	response := gw.ChatCompletionResponse{Model: "actual", Usage: gw.Usage{PromptTokens: 10 * p.count, CompletionTokens: 2, TotalTokens: 10*p.count + 2}}
	if p.count == 1 {
		response.Choices = []gw.Choice{{Message: gw.Message{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "cut-off"}}}, FinishReason: "length"}}
		return response, nil
	}
	return response, errors.New("provider disconnected")
}

func TestInvokeSummarizesFailedContinuation(t *testing.T) {
	for _, stream := range []bool{false, true} {
		r := gw.NewRegistry()
		r.Register(&dispatchFixture{})
		manager := agentrt.NewSessionManager(agentrt.NewEngine(r, gw.NewRouter(r, nil), nil), nil, nil, nil)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = manager.GracefulShutdown(ctx)
		})
		inv := NewInvoker(manager, nil, nil)
		dep := &Deployment{TenantID: "tenant", AgentID: "agent", ID: "deployment", AgentConfigSnapshot: []byte(`{"model":"@fixture/test","max_turns":1}`), SessionTimeoutSeconds: 10}
		req := &InvokeRequest{Message: "hi"}
		var got *InvokeResponse
		var err error
		if stream {
			got, err = inv.InvokeStream(t.Context(), dep, req, httptest.NewRecorder())
		} else {
			got, err = inv.InvokeSync(t.Context(), dep, req)
		}
		require.NoError(t, err)
		require.Equal(t, string(InvocationFailed), got.Status)
		require.Equal(t, 2, got.Turns)
		require.Equal(t, InvokeTokens{Prompt: 30, Completion: 4}, got.Tokens)
		require.NotEmpty(t, got.Error)
	}
}
