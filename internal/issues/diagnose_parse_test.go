package issues

import "testing"

const founderMessage = "LLM call failed: openai returned 404: The model `gpt-5.2-codex` does not exist or you do not have access to it. (type=invalid_request_error, code=model_not_found)"

func TestParseProviderError(t *testing.T) {
	cases := []struct {
		name, msg string
		want      ProviderError
	}{
		{"founder", founderMessage, ProviderError{Provider: "openai", Status: 404, Type: "invalid_request_error", Code: "model_not_found", Message: "The model `gpt-5.2-codex` does not exist or you do not have access to it.", Model: "gpt-5.2-codex"}},
		{"anthropic adapter", `anthropic chat error: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, ProviderError{Provider: "anthropic", Status: 529, Type: "overloaded_error", Message: "Overloaded"}},
		{"anthropic gateway", `anthropic returned 401: {"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, ProviderError{Provider: "anthropic", Status: 401, Type: "authentication_error", Message: "invalid x-api-key"}},
		{"anthropic stream", `anthropic stream error: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, ProviderError{Provider: "anthropic", Status: 529, Type: "overloaded_error", Message: "Overloaded"}},
		{"google", `LLM call failed: google error: {"error":{"code":404,"message":"models/gemini-missing is not found","status":"NOT_FOUND"}}`, ProviderError{Provider: "google", Status: 404, Type: "NOT_FOUND", Message: "models/gemini-missing is not found", Model: "gemini-missing"}},
		{"google string code", `google stream error: {"error":{"code":"invalid_model","message":"The model 'gemini-99' is invalid"}}`, ProviderError{Provider: "google", Code: "invalid_model", Message: "The model 'gemini-99' is invalid", Model: "gemini-99"}},
		{"double quotes", `openai returned 404: The model "gpt-x" does not exist. (type=invalid_request_error, code=model_not_found, param=model)`, ProviderError{Provider: "openai", Status: 404, Type: "invalid_request_error", Code: "model_not_found", Message: `The model "gpt-x" does not exist.`, Model: "gpt-x"}},
		{"model with backtick in quotes", "openai returned 404: The model \"gpt`example\" does not exist.", ProviderError{Provider: "openai", Status: 404, Message: "The model \"gpt`example\" does not exist.", Model: "gpt`example"}},
		{"type only", `openai returned 400: invalid (type=invalid_request_error)`, ProviderError{Provider: "openai", Status: 400, Type: "invalid_request_error", Message: "invalid"}},
		{"openai adapter timeout", "openai responses error: context deadline exceeded", ProviderError{Provider: "openai", Message: "context deadline exceeded"}},
		{"plain digits", `integration request 429 failed`, ProviderError{Message: "integration request 429 failed"}},
		{"bad json", `google error: {bad json`, ProviderError{Provider: "google", Message: "{bad json"}},
		{"standalone json", `{"error":{"type":"authentication_error","message":"invalid key","code":null}}`, ProviderError{Status: 401, Type: "authentication_error", Message: "invalid key"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseProviderError(tc.msg); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
