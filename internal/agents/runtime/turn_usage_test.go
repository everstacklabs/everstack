package runtime

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/stretchr/testify/require"
)

type meteredAgentProvider struct {
	cacheUsageProvider
	chat   func(context.Context, gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error)
	stream func(context.Context, gw.ChatCompletionRequest, func(gw.ChatResponseChunk) error) error
}

func (p meteredAgentProvider) SupportsModel(string) bool { return true }
func (p meteredAgentProvider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	return p.chat(ctx, req)
}
func (p meteredAgentProvider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, cb func(gw.ChatResponseChunk) error) error {
	return p.stream(ctx, req, cb)
}

func meteredAgentLoop(p meteredAgentProvider) *Loop {
	r := gw.NewRegistry()
	r.Register(p)
	c := DefaultLoopConfig()
	c.MaxIterations = 1
	c.EnableStreaming = p.stream != nil
	return NewLoop(NewEngine(r, gw.NewRouter(r, nil), nil), nil, NewEmitter(), c)
}

func meteredAgentInput() *LoopInput {
	return &LoopInput{SessionID: "session", AgentID: "agent", TenantID: "tenant", Model: "@openai/primary", UserInput: "test"}
}

func TestAgentUsageAutoContinue(t *testing.T) {
	i := 0
	loop := meteredAgentLoop(meteredAgentProvider{chat: func(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
		i++
		resp, _ := cacheUsageProvider{model: "served"}.Chat(ctx, req)
		resp.Usage = gw.Usage{PromptTokens: 10 * i, CompletionTokens: 2, TotalTokens: 10*i + 2}
		if i == 1 {
			resp.Choices[0].FinishReason = "length"
			resp.Choices[0].Message.ToolCalls = []gw.ToolCall{{ID: "truncated"}}
		}
		return resp, nil
	}})
	var saved []int
	var reports []int
	var turns []int32
	runner := NewSessionRunner("session", "agent", "tenant", loop, loop.emitter, &LoopState{TurnNumber: 3, PriorSessionTokens: 500}, SessionRunnerConfig{
		OnRunUsage: func(calls []inferenceusage.Call) {
			sum := inferenceusage.Sum(calls)
			reports = append(reports, sum.Input+sum.Output)
		},
		CheckpointFunc: func(ctx context.Context, s *LoopState) error {
			saved = append(saved, s.TurnUsage.TotalTokens)
			turns = append(turns, s.TurnNumber)
			return nil
		},
	})
	runner.Start(context.Background(), meteredAgentInput())
	runner.Wait()
	require.NoError(t, runner.LastError())
	require.Equal(t, 34, runner.State().CumulativeUsage.TotalTokens)
	require.Equal(t, []int{12, 22}, saved)
	require.Equal(t, []int{34}, reports)
	require.Equal(t, []int32{4, 5}, turns)
}

func TestAgentUsageAfterFailedPrimary(t *testing.T) {
	loop := meteredAgentLoop(meteredAgentProvider{chat: func(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
		if req.Model == "primary" {
			u := billingmeter.SettledUsage{AttemptID: "one", Kind: billingmeter.AttemptKindFrom(ctx), Provider: "openai", Model: "primary-v1", InputTokens: 80, OutputTokens: 7, CacheReadTokens: 20, CacheWriteTokens: 11, CacheWrite1hTokens: 9, CatalogUSD: .032, Priceable: true, RateVersion: "v1", Estimated: true}
			billingmeter.ObserveSettle(ctx, u)
			billingmeter.ObserveSettle(ctx, u)
			return gw.ChatCompletionResponse{}, errors.New("unavailable")
		}
		resp, _ := cacheUsageProvider{model: "served-v2"}.Chat(ctx, req)
		billingmeter.ObserveSettle(ctx, billingmeter.SettledUsage{AttemptID: "two", Kind: billingmeter.AttemptKindFrom(ctx), Provider: "actual", Model: resp.Model, InputTokens: 100, OutputTokens: 10, CatalogUSD: .08, Priceable: true, RateVersion: "v2"})
		return resp, nil
	}})
	input := meteredAgentInput()
	input.FallbackConfig = &FallbackConfig{Models: []string{"@openai/fallback"}, MaxAttempts: 1, Enabled: true}
	state, err := loop.Run(context.Background(), &LoopState{}, input)
	require.NoError(t, err)
	require.Equal(t, 197, state.TurnUsage.TotalTokens)
	require.Len(t, state.TurnCalls, 2)
	require.Equal(t, "fallback", state.TurnCalls[1].Reason)
	require.Equal(t, "actual", state.LastProvider)
	require.Equal(t, "served-v2", state.TurnCalls[1].Model)
	require.Equal(t, 9, state.TurnUsage.CacheWrite1hTokens)
	require.InDelta(t, .112, inferenceusage.Sum(state.TurnCalls).USD, 1e-12)
	require.Equal(t, 20, state.TurnUsage.CacheReadTokens)
	require.Equal(t, state.TurnUsage, state.CumulativeUsage)
}

func TestAgentUsageInterruptedUnmeteredStream(t *testing.T) {
	loop := meteredAgentLoop(meteredAgentProvider{stream: func(ctx context.Context, req gw.ChatCompletionRequest, cb func(gw.ChatResponseChunk) error) error {
		if err := cb(gw.ChatResponseChunk{Model: "actual", Usage: &gw.Usage{PromptTokens: 14, CompletionTokens: 5, TotalTokens: 19}}); err != nil {
			return err
		}
		return errors.New("interrupted")
	}})
	state, err := loop.Run(context.Background(), &LoopState{}, meteredAgentInput())
	require.Error(t, err)
	require.Equal(t, 19, state.TurnUsage.TotalTokens)
	require.Len(t, state.TurnCalls, 1)
	require.Equal(t, "actual", state.TurnCalls[0].Model)
	require.Equal(t, "unpriced", inferenceusage.Sum(state.TurnCalls).PricingStatus())
}

func TestAgentUsagePersistsFailureAndStillReports(t *testing.T) {
	loop := meteredAgentLoop(meteredAgentProvider{chat: cacheUsageProvider{model: "served"}.Chat})
	var reports []int
	runner := NewSessionRunner("session", "agent", "tenant", loop, loop.emitter, nil, SessionRunnerConfig{
		CheckpointFunc: func(ctx context.Context, s *LoopState) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("storage failed")
		},
		OnRunUsage: func(calls []inferenceusage.Call) {
			total := inferenceusage.Sum(calls)
			reports = append(reports, total.Input+total.Output)
		},
	})
	runner.Start(context.Background(), meteredAgentInput())
	runner.Wait()
	require.ErrorContains(t, runner.LastError(), "storage failed")
	require.Equal(t, []int{110}, reports)
	require.Equal(t, "error", runner.State().FinishReason)
}
