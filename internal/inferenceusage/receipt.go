package inferenceusage

import (
	"encoding/json"

	usagepb "github.com/everstacklabs/everstack/pkg/grpc/everstack/usage/v1"
)

// Receipt converts captured evidence without consulting live model settings.
// The optional amount stays absent unless every call has a price. In
// particular the known subtotal of a partial receipt is not the total.
func Receipt(calls []Call) *usagepb.InferenceReceipt {
	if len(calls) == 0 {
		return nil
	}
	t := Sum(calls)
	out := &usagepb.InferenceReceipt{
		CallCount: int32(len(calls)), InputTokens: int64(t.Input), OutputTokens: int64(t.Output),
		KnownSubtotalUsd: t.USD, UnpricedCalls: int32(t.Unpriced),
		CacheReadTokens: int32(t.CacheRead), CacheWriteTokens: int32(t.CacheWrite), CacheWrite_1HTokens: int32(t.CacheWrite1h),
		Calls: make([]*usagepb.ModelCallUsage, 0, len(calls)),
	}
	if t.Unpriced == 0 {
		out.EstimatedUsd = &t.USD
	}
	for _, c := range calls {
		item := &usagepb.ModelCallUsage{
			AttemptId: c.ID, Provider: c.Provider, Model: c.Model, PricedModel: c.PricedModel, RateVersion: c.RateVersion,
			Source: c.Source, Reason: c.Reason, Internal: c.Internal, UsageEstimated: c.Estimated,
			InputTokens: int32(c.Input), OutputTokens: int32(c.Output), CacheReadTokens: int32(c.CacheRead),
			CacheWriteTokens: int32(c.CacheWrite), CacheWrite_1HTokens: int32(c.CacheWrite1h),
		}
		if c.Priceable() {
			item.EstimatedUsd = &c.USD
		}
		out.Calls = append(out.Calls, item)
	}
	return out
}

func StoredReceipt(data []byte) *usagepb.InferenceReceipt {
	var calls []Call
	if len(data) == 0 || json.Unmarshal(data, &calls) != nil {
		return nil
	}
	return Receipt(calls)
}
