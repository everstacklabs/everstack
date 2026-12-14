package executors

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type auditUsageProvider struct {
	gw.Provider
	usage gw.Usage
}

func (p auditUsageProvider) Chat(_ context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return gw.ChatCompletionResponse{Model: req.Model, Usage: p.usage}, nil
}
func (p auditUsageProvider) ChatStream(_ context.Context, req gw.ChatCompletionRequest, emit func(gw.ChatResponseChunk) error) error {
	body := "fixture"
	if err := emit(gw.ChatResponseChunk{Model: req.Model, Choices: []gw.ChoiceDelta{{Delta: gw.Message{Content: []gw.ContentPart{{Type: "text", Text: &body}}}}}}); err != nil {
		return err
	}
	return emit(gw.ChatResponseChunk{Model: req.Model, Usage: &p.usage})
}
func TestWorkflowPreservesFinalResponseAndRunUsage(t *testing.T) {
	ex := &ProviderExecutor{}
	p := auditUsageProvider{usage: gw.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120}}
	req := gw.ChatCompletionRequest{Model: "fixture"}
	for _, tc := range []struct {
		name   string
		stream bool
		calls  int
	}{{"single_control", false, 1}, {"stream_usage", true, 1}, {"two_nodes", false, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			ec := engine.NewExecutionContext()
			ec.StreamingEnabled = tc.stream
			ec.OnEvent = func(engine.ExecutionEvent) error { return nil }
			for i := 0; i < tc.calls; i++ {
				node := &engine.GraphNode{ID: []string{"first", "second"}[i], Type: "provider"}
				var r engine.NodeResult
				if tc.stream {
					r = ex.executeStreaming(t.Context(), node, ec, p, req, req.Model)
				} else {
					r = ex.executeNonStreaming(t.Context(), node, ec, p, req, req.Model)
				}
				if r.Error != nil {
					t.Fatal(r.Error)
				}
			}
			if ec.Response == nil {
				t.Fatal("empty response")
			}
			if ec.Response.Usage.TotalTokens != 120 {
				t.Fatalf("final response usage = %v", ec.Response.Usage)
			}
			total := inferenceusage.Sum(ec.Usage().Calls())
			if got, want := total.Input+total.Output, tc.calls*120; got != want {
				t.Errorf("tokens in run history = %d, sum across calls = %d", got, want)
			}
		})
	}
}
