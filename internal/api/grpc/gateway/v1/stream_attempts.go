package v1

import (
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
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

// chunkCarriesContent reports whether a chunk carries anything a client
// renders or acts on: text or any other content part, a tool call, or a
// finish reason. Role-only, empty and usage-only chunks do not.
func chunkCarriesContent(c gw.ChatResponseChunk) bool {
	for _, d := range c.Choices {
		if d.FinishReason != "" || len(d.Delta.ToolCalls) > 0 || d.Delta.ToolCallID != "" {
			return true
		}
		for _, p := range d.Delta.Content {
			if (p.Text != nil && *p.Text != "") || p.ImageURL != nil || p.FileID != nil ||
				p.ToolCallID != nil || p.FunctionCall != nil || p.ProviderJSON != nil {
				return true
			}
		}
	}
	return false
}

// streamDelivery decides when a streaming request has put content on the
// wire. gw.ToolStream holds tool calls back until an attempt succeeds but
// passes every other chunk through as it arrives, including chunks it
// stripped down to nothing; each one is a message on the wire (and the first
// one commits the response headers). So the gate holds leading content-free
// chunks (role-only, empty, usage-only) and releases them in front of the
// first chunk that carries content, or when the attempt succeeds. Until then
// nothing has been sent and a failed attempt's held chunks are dropped; after
// it, delivered is true and the request may not retry, rotate keys or fall
// back, because the client would receive model A's partial answer followed by
// model B's complete one in a single response.
type streamDelivery struct {
	// sink sends one chunk to the client. first is true for the first chunk
	// of the response (headers can still be set).
	sink      func(c gw.ChatResponseChunk, first bool) error
	held      []gw.ChatResponseChunk
	delivered bool
}

func (g *streamDelivery) push(c gw.ChatResponseChunk) error {
	if !g.delivered && !chunkCarriesContent(c) {
		g.held = append(g.held, c)
		return nil
	}
	if err := g.flush(); err != nil {
		return err
	}
	return g.emit(c)
}

// flush sends the held chunks. Called on success and before the first chunk
// that carries content.
func (g *streamDelivery) flush() error {
	held := g.held
	g.held = nil
	for _, c := range held {
		if err := g.emit(c); err != nil {
			return err
		}
	}
	return nil
}

// discard drops the held chunks of a failed attempt.
func (g *streamDelivery) discard() { g.held = nil }

func (g *streamDelivery) emit(c gw.ChatResponseChunk) error {
	first := !g.delivered
	// Set before sending: a send that fails may still have written bytes.
	g.delivered = true
	return g.sink(c, first)
}
