package v1

import "testing"

func TestScorerGenGatewayURLSharesTheEvalRunnerDefault(t *testing.T) {
	t.Setenv("MF_EVAL_RUNNER_GATEWAY_URL", "")
	if got := scorerGenGatewayURL(); got != "http://localhost:8089" {
		t.Fatalf("default = %q, want the gateway port 8089", got)
	}
	t.Setenv("MF_EVAL_RUNNER_GATEWAY_URL", "http://gw.internal:9000")
	if got := scorerGenGatewayURL(); got != "http://gw.internal:9000" {
		t.Fatalf("override = %q", got)
	}
}
