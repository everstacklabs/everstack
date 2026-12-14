package eval_runner

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gateway "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// Never reprice a gateway receipt. Even an incomplete receipt contains more
// information than the final response, which can omit earlier tool work.
func (result gatewayResult) inference() *usagepb.InferenceReceipt {
	if result.receipt != nil {
		return result.receipt
	}
	if result.estimatedUSD > 0 {
		// A legacy signed total may cover several calls. Keep the amount
		// without manufacturing identities, prices or attempt counts.
		return &usagepb.InferenceReceipt{EstimatedUsd: &result.estimatedUSD, KnownSubtotalUsd: result.estimatedUSD}
	}
	if !result.dispatched && result.data == nil {
		return nil
	}
	return responseInference(result.data, inferenceusage.FromUsage)
}

// Older and remote gateways can return only the served model and usage.
// Require a complete, valid split and retain the one-hour cache partition.
func responseInference(data map[string]any, price func(string, string, metrics.TokenUsage, bool) inferenceusage.Call) *usagepb.InferenceReceipt {
	model, _ := data["model"].(string)
	provider, _ := data["provider"].(string)
	values, _ := data["usage"].(map[string]any)
	var usage gateway.Usage
	raw, err := json.Marshal(values)
	if values["prompt_tokens"] == nil || values["completion_tokens"] == nil || err != nil || json.Unmarshal(raw, &usage) != nil {
		return &usagepb.InferenceReceipt{UnpricedCalls: 1}
	}
	tokens := modelusage.FromChat(&usage)
	if !tokens.Valid() {
		return &usagepb.InferenceReceipt{UnpricedCalls: 1}
	}
	if strings.TrimSpace(model) == "" {
		return &usagepb.InferenceReceipt{UnpricedCalls: 1, InputTokens: int64(tokens.Input), OutputTokens: int64(tokens.Output)}
	}
	return inferenceusage.Receipt([]inferenceusage.Call{price(provider, model, tokens, false)})
}

type gradingKey struct{}

// A grader can invoke several models, including a jury or a DAG, and
// retrieving context may itself incur embedding usage. Keep these apart
// from the answer so they never affect an answer-cost comparison.
type gradingUsage struct {
	mu    sync.Mutex
	total *usagepb.InferenceReceipt
	local inferenceusage.Recorder
}

func (g *gradingUsage) scope(ctx context.Context) (context.Context, func()) {
	return inferenceusage.Scope(context.WithValue(ctx, gradingKey{}, g), &g.local)
}

func (g *gradingUsage) add(r *usagepb.InferenceReceipt) {
	if r == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.total == nil {
		g.total = &usagepb.InferenceReceipt{}
	}
	t := g.total
	t.CallCount += r.CallCount
	t.InputTokens += r.InputTokens
	t.OutputTokens += r.OutputTokens
	t.CacheReadTokens += r.CacheReadTokens
	t.CacheWriteTokens += r.CacheWriteTokens
	t.CacheWrite_1HTokens += r.CacheWrite_1HTokens
	t.UnpricedCalls += r.UnpricedCalls
	t.KnownSubtotalUsd += r.KnownSubtotalUsd
	t.Calls = append(t.Calls, r.Calls...)
	if t.UnpricedCalls == 0 {
		t.EstimatedUsd = &t.KnownSubtotalUsd
	} else {
		t.EstimatedUsd = nil
	}
}

// Store both receipts in the existing JSONB snapshot under reserved keys.
// Never accept a provider's version of the Everstack receipts.
func itemUsage(data map[string]any, answer, grading *usagepb.InferenceReceipt) ([]byte, error) {
	values := extractTokenUsage(data)
	for name, r := range map[string]*usagepb.InferenceReceipt{"answer_inference": answer, "grading_inference": grading} {
		delete(values, name)
		if r == nil {
			continue
		}
		raw, err := protojson.Marshal(r)
		if err != nil {
			return nil, err
		}
		values[name] = json.RawMessage(raw)
	}
	return json.Marshal(values)
}
