package engine

import (
	"strconv"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
)

// Usage is separate from Response. Templates may rewrite the last
// response and a failing call may leave no response at all.
func (ec *ExecutionContext) Usage() *inferenceusage.Recorder {
	if ec.usage == nil {
		ec.usage = new(inferenceusage.Recorder)
	}
	return ec.usage
}

// WriteUsage replaces any single-response fields on the node or run
// event with totals for the corresponding scope.
func WriteUsage(data map[string]string, calls []inferenceusage.Call) {
	if len(calls) == 0 {
		return
	}
	t := inferenceusage.Sum(calls)
	data["prompt_tokens"] = strconv.Itoa(t.Input)
	data["completion_tokens"] = strconv.Itoa(t.Output)
	data["total_tokens"] = strconv.Itoa(t.Input + t.Output)
	data["pricing_status"] = t.PricingStatus()
	data["unpriced_calls"] = strconv.Itoa(t.Unpriced)
	data["known_subtotal_usd"] = strconv.FormatFloat(t.USD, 'f', -1, 64)
	if t.Unpriced == 0 {
		data["estimated_usd"] = data["known_subtotal_usd"]
	}
}
