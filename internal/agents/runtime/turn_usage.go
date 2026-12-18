package runtime

import (
	"cmp"
	"context"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

func (u *UsageDelta) add(t inferenceusage.Total) {
	u.PromptTokens += t.Input
	u.CompletionTokens += t.Output
	u.TotalTokens += t.Input + t.Output
	u.CacheReadTokens += t.CacheRead
	u.CacheWriteTokens += t.CacheWrite
	u.CacheWrite1hTokens += t.CacheWrite1h
}

func (s *LoopState) recordCalls(calls []inferenceusage.Call) {
	if len(calls) == 0 {
		return
	}
	if s.turnAttemptIDs == nil {
		s.turnAttemptIDs = make(map[string]struct{})
	}
	start := len(s.TurnCalls)
	for _, c := range calls {
		if _, ok := s.turnAttemptIDs[c.ID]; ok {
			continue
		}
		s.turnAttemptIDs[c.ID] = struct{}{}
		s.TurnCalls = append(s.TurnCalls, c)
	}
	t := inferenceusage.Sum(s.TurnCalls[start:])
	s.TurnUsage.add(t)
	s.CumulativeUsage.add(t)
}

func (r *TurnResult) setCalls(calls []inferenceusage.Call) {
	r.ModelCalls = calls
	t := inferenceusage.Sum(calls)
	r.PromptTokens, r.CompletionTokens, r.TotalTokens = int32(t.Input), int32(t.Output), int32(t.Input+t.Output)
	r.CacheReadTokens, r.CacheWriteTokens = int32(t.CacheRead), int32(t.CacheWrite)
	for _, c := range calls {
		if !c.Internal {
			r.ResolvedProvider = cmp.Or(c.Provider, r.ResolvedProvider)
			r.ResolvedModel = cmp.Or(c.Model, r.ResolvedModel)
		}
	}
}

// Capture each dispatch separately so even the failed leg of a fallback
// keeps its own served model, usage and price. Tool callbacks are outside
// this scope and do not get counted as a second copy of the model call.
func trackAgentDispatch(ctx context.Context, provider gw.ChatProvider, requested string, response gw.ChatCompletionResponse, hit bool, observed *inferenceusage.Recorder) []inferenceusage.Call {
	name := ""
	if named, ok := provider.(interface{ Name() string }); ok {
		name = named.Name()
	}
	calls := observed.FinishChat(name, cmp.Or(response.Model, requested), &response.Usage, hit)
	for i := range calls {
		c := &calls[i]
		if c.Source == inferenceusage.SourceCache || c.Reason != "primary" {
			continue
		}
		switch billingmeter.AttemptKindFrom(ctx) {
		case billingmeter.KindFallback:
			c.Reason = "fallback"
		case billingmeter.KindRetry:
			c.Reason = "retry"
		}
	}
	return calls
}
