package geminiwire

import (
	"encoding/json"
	"fmt"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

type Content struct {
	Role  string `json:"role,omitempty"`
	Parts []Part `json:"parts"`
}

type Part struct {
	ThoughtSignature string            `json:"thoughtSignature,omitempty"`
	Text             *string           `json:"text,omitempty"`
	InlineData       *Blob             `json:"inlineData,omitempty"`
	FileData         *FileData         `json:"fileData,omitempty"`
	FunctionCall     *FunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *functionResponse `json:"functionResponse,omitempty"`
}

type FunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

// GatewayCall retains the signature on its original tool call across a replay.
func (f FunctionCall) GatewayCall(index int, signature string) gw.ToolCall {
	args := "{}"
	if f.Args != nil {
		encoded, _ := json.Marshal(f.Args)
		args = string(encoded)
	}
	call := gw.ToolCall{ID: fmt.Sprintf("call_%d", index), Type: "function", Function: gw.ToolCallFunction{Name: f.Name, Arguments: args}}
	if signature != "" {
		call.ExtraContent = map[string]any{"google": map[string]any{"thought_signature": signature}}
	}
	return call
}

type functionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

// Messages builds the system instruction and conversation for generateContent.
// Function results occupy a single user turn in the model's original call order.
func Messages(msgs []gw.Message, dialect Dialect) ([]Content, *Content, error) {
	var system *Content
	turns := make([]gw.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != gw.RoleSystem {
			turns = append(turns, m)
			continue
		}
		texts, err := SystemText(m)
		if err != nil {
			return nil, nil, err
		}
		for _, text := range texts {
			if system == nil {
				system = &Content{}
			}
			system.Parts = append(system.Parts, Part{Text: &text})
		}
	}

	out := make([]Content, 0, len(turns))
	for i := 0; i < len(turns); i++ {
		m := turns[i]
		if m.Role == gw.RoleTool || m.ToolCallID != "" {
			if i == 0 || turns[i-1].Role != gw.RoleAssistant || len(turns[i-1].ToolCalls) == 0 {
				return nil, nil, InvalidRequest("tool results must follow an assistant tool call")
			}
			calls := turns[i-1].ToolCalls
			turn, err := resultTurn(calls, turns[i:])
			if err != nil {
				return nil, nil, err
			}
			out = append(out, turn)
			i += len(calls) - 1
			continue
		}
		turn := Content{Role: "user"}
		if m.Role == gw.RoleAssistant {
			turn.Role = "model"
		}
		for _, part := range m.Content {
			switch {
			case part.Text != nil:
				turn.Parts = append(turn.Parts, Part{Text: part.Text})
			case part.Type == "image_url" && part.ImageURL != nil:
				blob, file, err := Image(*part.ImageURL, dialect)
				if err != nil {
					return nil, nil, err
				}
				turn.Parts = append(turn.Parts, Part{InlineData: blob, FileData: file})
			}
		}
		for _, call := range m.ToolCalls {
			var args map[string]any
			if call.Function.Arguments != "" {
				if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
					return nil, nil, InvalidRequest("function arguments must be a JSON object")
				}
			}
			google, _ := call.ExtraContent["google"].(map[string]any)
			signature, _ := google["thought_signature"].(string)
			turn.Parts = append(turn.Parts, Part{ThoughtSignature: signature, FunctionCall: &FunctionCall{Name: call.Function.Name, Args: args}})
		}
		if len(turn.Parts) == 0 {
			empty := ""
			turn.Parts = []Part{{Text: &empty}}
		}
		out = append(out, turn)
	}
	return out, system, nil
}

func resultTurn(calls []gw.ToolCall, msgs []gw.Message) (Content, error) {
	turn := Content{Role: "user", Parts: make([]Part, len(calls))}
	if len(msgs) < len(calls) {
		return Content{}, InvalidRequest("expected one tool result for each function call")
	}
	positions := make(map[string]int, len(calls))
	for i, call := range calls {
		if _, duplicate := positions[call.ID]; duplicate || call.ID == "" || call.Function.Name == "" {
			return Content{}, InvalidRequest("function calls need distinct IDs and a function name")
		}
		positions[call.ID] = i
	}
	for _, m := range msgs[:len(calls)] {
		i, ok := positions[m.ToolCallID]
		if !ok {
			return Content{}, InvalidRequest("each tool result must match a distinct call in the preceding assistant turn")
		}
		delete(positions, m.ToolCallID)
		var text strings.Builder
		for _, p := range m.Content {
			if p.Text != nil {
				text.WriteString(*p.Text)
			}
		}
		turn.Parts[i] = Part{FunctionResponse: &functionResponse{Name: calls[i].Function.Name, Response: ToolResultResponse(text.String())}}
	}
	return turn, nil
}
