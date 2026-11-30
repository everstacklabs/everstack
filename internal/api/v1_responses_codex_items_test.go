package api

import (
	"net/http"
	"strings"
	"testing"
)

// The input items and tools the Codex CLI sends, as the compat checker
// (internal/compat, cases responses.*) sends them, through the real
// transform and grpc-gateway decode.

const codexDev = `{"type":"message","role":"developer","content":[{"type":"input_text","text":"You are a coding agent. Be terse."}]}`
const codexWeatherTool = `{"type":"function","name":"get_weather","description":"Get the current weather for a city.","strict":false,"parameters":{"type":"object","properties":{"city":{"type":"string","description":"City name"}},"required":["city"],"additionalProperties":false}}`

func codexUser(text string) string {
	return `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}`
}

func codexBody(stream bool, tools, input string) string {
	s := "false"
	if stream {
		s = "true"
	}
	if tools == "" {
		tools = "[]"
	}
	return `{"model":"gpt-5.4","stream":` + s + `,"input":` + input + `,"tools":` + tools + `,"tool_choice":"auto","parallel_tool_calls":false,"reasoning":{},"store":false,"include":["reasoning.encrypted_content"]}`
}

func TestCodexCompatCasesDecode(t *testing.T) {
	v1, _, _ := realGatewayChain(t)
	cases := map[string]string{
		"function_call_output.string": codexBody(true, "["+codexWeatherTool+"]", "["+codexDev+","+codexUser("What is the weather in Paris?")+
			`,{"type":"function_call","name":"get_weather","arguments":"{\"city\":\"Paris\"}","call_id":"call_compat_01"}`+
			`,{"type":"function_call_output","call_id":"call_compat_01","output":"Sunny, 21 C"}]`),
		"function_call_output.content_array": codexBody(true, "["+codexWeatherTool+"]", "["+codexDev+","+codexUser("What is the weather in Paris?")+
			`,{"type":"function_call","name":"get_weather","arguments":"{\"city\":\"Paris\"}","call_id":"call_compat_02"}`+
			`,{"type":"function_call_output","call_id":"call_compat_02","output":[{"type":"input_text","text":"Sunny, 21 C"}]}]`),
		"reasoning.passback": codexBody(true, "", "["+codexDev+","+codexUser("Say hello.")+
			`,{"type":"reasoning","summary":[{"type":"summary_text","text":"The user wants a greeting."}],"encrypted_content":null}`+
			`,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello."}]}`+
			","+codexUser("Now reply with the single word: pong")+"]"),
		"tools.custom":    codexBody(true, `[`+codexWeatherTool+`,{"type":"custom","name":"apply_patch","description":"Apply a patch to files.","format":{"type":"grammar","syntax":"lark","definition":"start: \"*** Begin Patch\""}}]`, "["+codexDev+","+codexUser("Reply with the single word: pong")+"]"),
		"tools.namespace": codexBody(true, `[`+codexWeatherTool+`,{"type":"namespace","name":"mcp__docs","description":"Tools in the mcp__docs namespace.","tools":[{"type":"function","name":"search","description":"Search the docs.","strict":false,"parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}]}]`, "["+codexDev+","+codexUser("Reply with the single word: pong")+"]"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
			if resp.Code != http.StatusOK {
				t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
			}
		})
	}
}

// A tool output sent as content parts arrives as the text the model is
// given: text parts joined, a part that is not text replaced by a marker.
// custom_tool_call_output uses the same encoding and decodes the same way.
func TestResponsesToolOutputContentArrayArrivesAsText(t *testing.T) {
	v1, _, rec := realGatewayChain(t)
	for _, tc := range []struct{ name, output, want string }{
		{"one text part", `[{"type":"input_text","text":"Sunny, 21 C"}]`, "Sunny, 21 C"},
		{"several text parts", `[{"type":"input_text","text":"line 1"},{"type":"input_text","text":"line 2"}]`, "line 1\nline 2"},
		{"text and image", `[{"type":"input_text","text":"see"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]`, "see\n[input_image omitted: the gateway passes tool output to the model as text]"},
		{"empty", `[]`, ""},
	} {
		for _, typ := range []string{"function_call_output", "custom_tool_call_output"} {
			t.Run(typ+"/"+tc.name, func(t *testing.T) {
				body := codexBody(true, "["+codexWeatherTool+"]", "["+codexUser("weather?")+
					`,{"type":"function_call","name":"get_weather","arguments":"{}","call_id":"c1"}`+
					`,{"type":"`+typ+`","call_id":"c1","output":`+tc.output+`}]`)
				resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
				if resp.Code != http.StatusOK {
					t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
				}
				in := rec.last(t).GetInput()
				// custom_tool_call_output is the output of a custom tool, which
				// the model was offered as a function: it arrives as one.
				if len(in) != 3 || in[2].GetType() != "function_call_output" || in[2].GetCallId() != "c1" || in[2].GetOutput() != tc.want {
					t.Fatalf("input = %v, want output %q", in, tc.want)
				}
			})
		}
	}
}

// A string output is forwarded as it is.
func TestResponsesToolOutputStringUnchanged(t *testing.T) {
	body := codexBody(false, "", `[{"type":"function_call_output","call_id":"c1","output":"[{\"type\":\"input_text\"}]"}]`)
	req := newJSONRequest(t, body)
	got := readBody(t, transformResponsesRequest(req))
	if !strings.Contains(got, `"output":"[{\"type\":\"input_text\"}]"`) {
		t.Fatalf("string output was rewritten: %s", got)
	}
}

// Codex replays reasoning items, and lists custom and namespace tools next
// to its functions. The reasoning item decodes and keeps its type; the
// custom tool and the namespace's function are offered as functions.
func TestResponsesCodexReasoningAndToolKindsReachTheHandler(t *testing.T) {
	v1, _, rec := realGatewayChain(t)
	body := codexBody(true, `[`+codexWeatherTool+`,{"type":"custom","name":"apply_patch","format":{"type":"grammar","syntax":"lark","definition":"start: x"}},{"type":"namespace","name":"mcp__docs","tools":[{"type":"function","name":"search","parameters":{"type":"object"}}]}]`,
		"["+codexUser("Say hello.")+
			`,{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"greeting"}],"encrypted_content":"opaque"}`+
			`,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello."}]}]`)
	resp := doResponses(t, v1, "/v1/responses", body, codexHeaders())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d: %s", resp.Code, resp.Body.String())
	}
	req := rec.last(t)
	if in := req.GetInput(); len(in) != 3 || in[1].GetType() != "reasoning" {
		t.Fatalf("input = %v, want the reasoning item kept by type", in)
	}
	var kinds []string
	for _, tool := range req.GetTools() {
		kinds = append(kinds, tool.GetType()+":"+tool.GetFunction().GetName())
	}
	if want := "function:get_weather,function:apply_patch,function:mcp__docs__search"; strings.Join(kinds, ",") != want {
		t.Fatalf("tools = %v, want %s", kinds, want)
	}
}
