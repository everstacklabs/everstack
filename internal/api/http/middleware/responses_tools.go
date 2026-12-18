package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Responses tools the chat-backed loop cannot offer as they are.
//
// The Codex CLI lists, next to its function tools (codex-rs/tools/src/
// tool_spec.rs, responses_api.rs at openai/codex 9baf978):
//
//   - namespace tools, {"type":"namespace","name":ns,"tools":[...]}, a group of
//     function or custom tools (Codex puts each MCP server's tools in one);
//   - custom (freeform) tools, {"type":"custom","name":n,"format":{...}},
//     which take raw text instead of JSON arguments (apply_patch).
//
// Chat providers know only functions. On the OpenAI-compatible surface, a
// namespace's tools are therefore offered as functions with flattened names,
// and a custom tool as a function taking one string, input. The model's calls
// are mapped back before the client sees them, into the shapes Codex parses
// (ResponseItem in codex-rs/protocol/src/models.rs): a function_call with its
// namespace, and a custom_tool_call with its input. Items the client replays
// in input (function_call with a namespace, custom_tool_call,
// custom_tool_call_output) are rewritten the same way on the way in, so the
// model sees one consistent conversation.
//
// A flattened name depends only on the namespace and the tool's name, never
// on the rest of the request, because replayed and stored history carries it
// into later requests with other tool lists.

// maxToolNameLen is the longest function name every chat provider accepts
// (OpenAI allows 64 characters of [a-zA-Z0-9_-]).
const maxToolNameLen = 64

// ResponsesTool is how one offered function maps back to what the client
// declared.
type ResponsesTool struct {
	Namespace string // "" for a top-level tool
	Name      string // the name the client declared
	Custom    bool   // a custom (freeform) tool, offered as a function
}

// ResponsesToolNames is the mapping for one request, keyed by the name the
// model is offered.
type ResponsesToolNames struct {
	byOffered map[string]ResponsesTool
}

type responsesToolNamesKey struct{}

// WithResponsesToolNames attaches a request's tool mapping to ctx.
func WithResponsesToolNames(ctx context.Context, names *ResponsesToolNames) context.Context {
	return context.WithValue(ctx, responsesToolNamesKey{}, names)
}

// ResponsesToolNamesFrom returns the tool mapping attached to ctx, or nil.
// Without one (a native proto caller), tools are not rewritten.
func ResponsesToolNamesFrom(ctx context.Context) *ResponsesToolNames {
	names, _ := ctx.Value(responsesToolNamesKey{}).(*ResponsesToolNames)
	return names
}

// FlatToolName is the function name a namespace's tool is offered under:
// namespace and name joined by "__" (Codex's own spelling of MCP tool names,
// mcp__server__tool), with characters outside [a-zA-Z0-9_-] replaced and the
// result kept within maxToolNameLen. When anything had to be replaced or cut,
// a hash of the original pair is appended so different pairs stay distinct.
func FlatToolName(namespace, name string) string {
	joined := namespace + "__" + name
	clean := sanitizeToolName(joined)
	if clean == joined && len(clean) <= maxToolNameLen {
		return clean
	}
	sum := sha256.Sum256([]byte(namespace + "\x00" + name))
	suffix := "_" + hex.EncodeToString(sum[:])[:8]
	if len(clean) > maxToolNameLen-len(suffix) {
		clean = clean[:maxToolNameLen-len(suffix)]
	}
	return clean + suffix
}

func sanitizeToolName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// BuildResponsesToolNames reads a Responses request's tools and returns the
// mapping for it. It never fails: a request without namespace or custom tools
// gets an empty mapping, which still rewrites replayed namespaced items.
func BuildResponsesToolNames(tools interface{}) *ResponsesToolNames {
	names := &ResponsesToolNames{byOffered: map[string]ResponsesTool{}}
	list, _ := tools.([]interface{})
	topLevel := map[string]bool{}
	for _, raw := range list {
		tool, _ := raw.(map[string]interface{})
		if typ, _ := tool["type"].(string); typ == "function" || typ == "custom" {
			if name := toolName(tool); name != "" {
				topLevel[name] = true
			}
		}
	}
	for _, raw := range list {
		tool, _ := raw.(map[string]interface{})
		switch typ, _ := tool["type"].(string); typ {
		case "custom":
			if name, _ := tool["name"].(string); name != "" {
				names.byOffered[name] = ResponsesTool{Name: name, Custom: true}
			}
		case "namespace":
			ns, _ := tool["name"].(string)
			nested, _ := tool["tools"].([]interface{})
			for _, rawNested := range nested {
				inner, _ := rawNested.(map[string]interface{})
				innerType, _ := inner["type"].(string)
				name, _ := inner["name"].(string)
				if ns == "" || name == "" || (innerType != "function" && innerType != "custom") {
					continue
				}
				if deferred, _ := inner["defer_loading"].(bool); deferred {
					// Loaded on demand through Codex's tool_search, which
					// the gateway does not offer; not offered either.
					continue
				}
				flat := FlatToolName(ns, name)
				if _, taken := names.byOffered[flat]; taken || topLevel[flat] {
					logger.WithFields("namespace", ns, "tool", name).
						Info("responses: a namespace tool's flattened name is taken by another tool; it is not offered")
					continue
				}
				names.byOffered[flat] = ResponsesTool{Namespace: ns, Name: name, Custom: innerType == "custom"}
			}
		}
	}
	return names
}

func toolName(tool map[string]interface{}) string {
	if name, ok := tool["name"].(string); ok {
		return name
	}
	if fn, ok := tool["function"].(map[string]interface{}); ok {
		name, _ := fn["name"].(string)
		return name
	}
	return ""
}

// RewriteRequest rewrites, in place, the tools and input items of a decoded
// Responses request into what the chat-backed loop offers and understands,
// and reports whether it changed anything.
func (n *ResponsesToolNames) RewriteRequest(req map[string]interface{}) bool {
	if n == nil {
		return false
	}
	changed := false
	if tools, ok := req["tools"].([]interface{}); ok {
		out := make([]interface{}, 0, len(tools))
		for _, raw := range tools {
			tool, ok := raw.(map[string]interface{})
			if !ok {
				out = append(out, raw)
				continue
			}
			switch typ, _ := tool["type"].(string); typ {
			case "custom":
				if name, _ := tool["name"].(string); name != "" && n.byOffered[name].Custom {
					out = append(out, customAsFunction(name, tool))
					changed = true
					continue
				}
			case "namespace":
				ns, _ := tool["name"].(string)
				nested, _ := tool["tools"].([]interface{})
				for _, rawNested := range nested {
					inner, _ := rawNested.(map[string]interface{})
					name, _ := inner["name"].(string)
					flat := FlatToolName(ns, name)
					entry, offered := n.byOffered[flat]
					if !offered || entry.Namespace != ns || entry.Name != name {
						continue
					}
					if entry.Custom {
						out = append(out, customAsFunction(flat, inner))
					} else {
						fn := map[string]interface{}{"type": "function", "name": flat}
						for _, key := range []string{"description", "parameters", "strict"} {
							if v, ok := inner[key]; ok {
								fn[key] = v
							}
						}
						out = append(out, fn)
					}
				}
				changed = true
				continue
			}
			out = append(out, tool)
		}
		req["tools"] = out
	}
	if choice, ok := req["tool_choice"].(map[string]interface{}); ok {
		if offered, ok := n.offeredChoice(choice); ok {
			req["tool_choice"] = map[string]interface{}{"type": "function", "name": offered}
			changed = true
		}
	}
	if input, ok := req["input"].([]interface{}); ok {
		for i, raw := range input {
			item, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if rewritten, ok := n.rewriteInputItem(item); ok {
				input[i] = rewritten
				changed = true
			}
		}
	}
	return changed
}

// offeredChoice maps a tool_choice naming a custom tool
// ({"type":"custom","name":n}) or a namespace's tool (a "namespace" next to
// the name) to the function the model is offered for it. A choice naming a
// tool the mapping does not know is left alone.
func (n *ResponsesToolNames) offeredChoice(choice map[string]interface{}) (string, bool) {
	typ, _ := choice["type"].(string)
	name, _ := choice["name"].(string)
	ns, _ := choice["namespace"].(string)
	if name == "" || (typ != "custom" && typ != "function") || (typ == "function" && ns == "") {
		return "", false
	}
	offered := name
	if ns != "" {
		offered = FlatToolName(ns, name)
	}
	entry, ok := n.byOffered[offered]
	if !ok || entry.Name != name || entry.Namespace != ns || entry.Custom != (typ == "custom") {
		return "", false
	}
	return offered, true
}

// rewriteInputItem maps a replayed item into the function form the model was
// offered.
func (n *ResponsesToolNames) rewriteInputItem(item map[string]interface{}) (map[string]interface{}, bool) {
	typ, _ := item["type"].(string)
	ns, _ := item["namespace"].(string)
	name, _ := item["name"].(string)
	offered := name
	if ns != "" && name != "" {
		offered = FlatToolName(ns, name)
	}
	switch typ {
	case "function_call":
		if ns == "" {
			return nil, false
		}
		out := cloneMap(item)
		delete(out, "namespace")
		out["name"] = offered
		return out, true
	case "custom_tool_call":
		input, _ := item["input"].(string)
		args, _ := json.Marshal(map[string]string{"input": input})
		out := map[string]interface{}{"type": "function_call", "name": offered, "arguments": string(args)}
		if callID, ok := item["call_id"]; ok {
			out["call_id"] = callID
		}
		return out, true
	case "custom_tool_call_output":
		out := cloneMap(item)
		out["type"] = "function_call_output"
		delete(out, "name")
		delete(out, "namespace")
		return out, true
	}
	return nil, false
}

// customAsFunction offers a custom (freeform) tool as a function taking its
// raw text as one string. The tool's own description may tell the model not
// to use JSON (Codex's apply_patch does); the added note says how the text
// is passed here, and the tool's grammar, if it has one, comes along.
func customAsFunction(name string, tool map[string]interface{}) map[string]interface{} {
	description, _ := tool["description"].(string)
	note := "This tool takes free-form text. It is offered to you as a function: put the entire text, verbatim, in the string argument `input`. The text itself is not JSON."
	if format, ok := tool["format"].(map[string]interface{}); ok {
		if definition, _ := format["definition"].(string); definition != "" {
			syntax, _ := format["syntax"].(string)
			if syntax == "" {
				syntax = "grammar"
			}
			note += "\n\nThe text must follow this " + syntax + " definition:\n" + definition
		}
	}
	if description != "" {
		description += "\n\n"
	}
	return map[string]interface{}{
		"type":        "function",
		"name":        name,
		"description": description + note,
		"strict":      false,
		"parameters": map[string]interface{}{
			"type":                 "object",
			"properties":           map[string]interface{}{"input": map[string]interface{}{"type": "string", "description": "The free-form text, verbatim."}},
			"required":             []interface{}{"input"},
			"additionalProperties": false,
		},
	}
}

// MapOutputItem rewrites, in place, one OpenAI-shaped output item back into
// what the client declared: a call to a flattened namespace tool becomes a
// function_call with its namespace, a call to a custom tool a
// custom_tool_call with its input. An item still in progress gets an empty
// input; the arguments of a partly generated call are not parsed.
func (n *ResponsesToolNames) MapOutputItem(item map[string]interface{}) {
	if n == nil || item["type"] != "function_call" {
		return
	}
	name, _ := item["name"].(string)
	entry, ok := n.byOffered[name]
	if !ok {
		return
	}
	item["name"] = entry.Name
	if entry.Namespace != "" {
		item["namespace"] = entry.Namespace
	}
	if !entry.Custom {
		return
	}
	item["type"] = "custom_tool_call"
	input := ""
	if status, _ := item["status"].(string); status != "in_progress" {
		input = customInput(item["arguments"])
	}
	item["input"] = input
	delete(item, "arguments")
}

// MapResponse applies MapOutputItem to every item of an OpenAI-shaped
// response object.
func (n *ResponsesToolNames) MapResponse(resp map[string]interface{}) {
	if n == nil {
		return
	}
	items, _ := resp["output"].([]interface{})
	for _, raw := range items {
		if item, ok := raw.(map[string]interface{}); ok {
			n.MapOutputItem(item)
		}
	}
}

// customInput is the text a model passed to a custom tool offered as a
// function: the input argument, or, when the model did not produce the
// expected object, its arguments as they are.
func customInput(arguments interface{}) string {
	raw, _ := arguments.(string)
	var args struct {
		Input *string `json:"input"`
	}
	if json.Unmarshal([]byte(raw), &args) == nil && args.Input != nil {
		return *args.Input
	}
	return raw
}
