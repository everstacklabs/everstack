package agents

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// TestServeFakeAgentServer is not a test: it serves the fake platform so the
// real binary can be driven by hand in a terminal while working on the
// runner. It is skipped unless EVS_FAKE_AGENT_ADDR is set.
//
//	EVS_FAKE_AGENT_ADDR=127.0.0.1:8765 go test ./cmd/agents -run TestServeFakeAgentServer -timeout 0
//	evs agents run demo-agent --api-url http://127.0.0.1:8765 --api-key dev
//
// The scenario is chosen by a word in the message: tool, parallel, approve,
// ask, spawn, slow, error, ratelimit, nostream. Anything else is echoed.
func TestServeFakeAgentServer(t *testing.T) {
	addr := os.Getenv("EVS_FAKE_AGENT_ADDR")
	if addr == "" {
		t.Skip("set EVS_FAKE_AGENT_ADDR to serve the fake agent platform")
	}
	fake := newFakeAgentServer()
	fake.delay = 35 * time.Millisecond
	t.Logf("fake agent platform listening on http://%s", addr)
	if err := http.ListenAndServe(addr, fake.handler()); err != nil {
		t.Fatal(err)
	}
}
