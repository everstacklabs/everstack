package endpoint

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/providers/tracing"
)

func TestOrigin(t *testing.T) {
	t.Parallel()
	openai := DefaultRule("https://api.openai.com/v1")
	const official, custom = tracing.EndpointOfficial, tracing.EndpointCustom
	for _, tc := range []struct {
		name, configured string
		rule             Rule
		want             string
	}{
		{"default", "", openai, official},
		{"default spelled out", "https://api.openai.com/v1", openai, official},
		{"upper case and trailing dot", "HTTPS://API.OPENAI.COM./v1", openai, official},
		{"webhook catcher", "https://webhook.site/abc/chat/completions", openai, custom},
		{"loopback", "http://127.0.0.1:8080", openai, custom},
		{"metadata address", "http://169.254.169.254/v1", openai, custom},
		{"userinfo trick", "https://api.openai.com@evil.example/v1", openai, custom},
		{"regional official host", "https://eu.api.openai.com/v1", openai, official},
		{"lookalike", "https://api.openai.com.evil.example", openai, custom},
		{"suffix without a dot", "https://notopenai.com", openai, custom},
		{"aggregator", "https://openrouter.ai/api/v1", openai, custom},
		{"azure resource", "https://acme.openai.azure.com", Azure, official},
		{"azure lookalike", "https://acme.azurewebsites.net", Azure, custom},
		{"bedrock runtime", "https://bedrock-runtime.us-east-1.amazonaws.com", Bedrock, official},
		{"bedrock gov fips", "https://bedrock-runtime-fips.us-gov-west-1.amazonaws.com", Bedrock, official},
		{"s3 bucket named like bedrock", "https://bedrock-runtime.s3.amazonaws.com", Bedrock, custom},
		{"api gateway", "https://abc123.execute-api.us-east-1.amazonaws.com", Bedrock, custom},
		{"gemini", "https://generativelanguage.googleapis.com/v1beta", Google, official},
		{"vertex regional", "https://us-central1-aiplatform.googleapis.com/v1", Google, official},
		{"storage bucket", "https://storage.googleapis.com/bucket", Google, custom},
		{"dashscope intl", "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", DashScope, official},
		{"oss bucket", "https://bucket.oss-cn-hangzhou.aliyuncs.com", DashScope, custom},
		{"generic compatible, default", "", nil, custom},
		{"generic compatible", "https://llm.internal", nil, custom},
		{"template default", "", DefaultRule("https://{resource}.openai.azure.com"), custom},
		{"customer subdomain on the provider's domain", "https://acme-llm.chutes.ai/v1", DefaultRule("https://llm.chutes.ai/v1"), custom},
		{"another api host of the same company", "https://platform.openai.com/v1", openai, custom},
	} {
		if got := Origin(tc.configured, tc.rule); got != tc.want {
			t.Errorf("%s: Origin(%q) = %q, want %q", tc.name, tc.configured, got, tc.want)
		}
	}
}
