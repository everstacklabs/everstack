package v1

import (
	"strings"
)

// streamAttemptPlan is the order a streaming request dispatches in: the
// requested model first, exactly as the unary path does (one try, no step
// timeout), then the fallback plan in order. An alias is dispatched at most
// once per request, compared case-insensitively (plan aliases are
// lower-cased, the requested model is not), so a plan that also lists the
// requested model or repeats an alias does not try it twice. Steps left with
// no alias are dropped.
//
// The plan used to put the requested model first only when it was absent
// from the plan; when the plan listed it (for example as the
// default_fallback), a stream started at steps[0] and could be served by a
// model the caller did not ask for while the requested one was never tried.
func streamAttemptPlan(model string, plan []FallbackStep) []FallbackStep {
	out := make([]FallbackStep, 0, len(plan)+1)
	out = append(out, FallbackStep{Aliases: []string{model}, Strategy: "priority", Name: "primary"})
	seen := map[string]bool{strings.ToLower(model): true}
	for _, step := range plan {
		aliases := make([]string, 0, len(step.Aliases))
		for _, alias := range step.Aliases {
			key := strings.ToLower(alias)
			if alias == "" || seen[key] {
				continue
			}
			seen[key] = true
			aliases = append(aliases, alias)
		}
		if len(aliases) == 0 {
			continue
		}
		step.Aliases = aliases
		out = append(out, step)
	}
	return out
}
