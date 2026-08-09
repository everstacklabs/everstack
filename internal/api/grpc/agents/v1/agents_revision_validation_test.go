package v1

import (
	"bytes"
	"testing"

	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestAgentRevisionRequestsEnforceTransportBounds(t *testing.T) {
	validFile := func() *agentspb.AgentRevisionFile {
		return &agentspb.AgentRevisionFile{
			Path:    "agent.yaml",
			Content: []byte("name: reviewer\n"),
			Mode:    0o644,
		}
	}

	tests := []struct {
		name    string
		message interface{ Validate() error }
	}{
		{
			name: "missing agent id",
			message: &agentspb.CreateAgentRevisionRequest{
				Files: []*agentspb.AgentRevisionFile{validFile()},
			},
		},
		{
			name:    "missing files",
			message: &agentspb.CreateAgentRevisionRequest{AgentId: "agent-1"},
		},
		{
			name: "oversized file",
			message: &agentspb.CreateAgentRevisionRequest{
				AgentId: "agent-1",
				Files: []*agentspb.AgentRevisionFile{{
					Path: "large.ts", Content: bytes.Repeat([]byte("x"), 2<<20+1), Mode: 0o644,
				}},
			},
		},
		{
			name: "invalid file mode",
			message: &agentspb.CreateAgentRevisionRequest{
				AgentId: "agent-1",
				Files:   []*agentspb.AgentRevisionFile{{Path: "agent.yaml", Mode: 0o1000}},
			},
		},
		{
			name: "invalid function runtime",
			message: &agentspb.CreateAgentRevisionRequest{
				AgentId: "agent-1",
				Files:   []*agentspb.AgentRevisionFile{validFile()},
				Functions: []*agentspb.AgentProjectFunction{{
					Name: "review", Path: "agent.yaml", Runtime: "shell",
				}},
			},
		},
		{
			name:    "missing revision id",
			message: &agentspb.GetAgentRevisionRequest{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.message.Validate(); err == nil {
				t.Fatal("invalid request passed generated validation")
			}
		})
	}

	valid := &agentspb.CreateAgentRevisionRequest{
		AgentId: "agent-1",
		Files:   []*agentspb.AgentRevisionFile{validFile()},
		Functions: []*agentspb.AgentProjectFunction{{
			Name: "review", Path: "agent.yaml", Runtime: "deno",
		}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request failed generated validation: %v", err)
	}
}
