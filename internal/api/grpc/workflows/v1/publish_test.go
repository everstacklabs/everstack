package v1

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

func TestPublishValidatesLockedAgentAndAllConnectionsWithoutExecuting(t *testing.T) {
	const nodes = `[
        {"id":"s","type":"start","config":{"skills":[{"name":"route","content":"Read instructions."}]}},
        {"id":"a","type":"agent","label":"Classifier","config":{"useInline":true,"inlineAgent":{}}},
        {"id":"m","type":"agentModel","config":{"model":"primary"}},
        {"id":"f","type":"agentModel","config":{"model":"backup"}},
        {"id":"k","type":"agentSkill","config":{"name":"route"}},
        {"id":"t","type":"agentTool","label":"Lookup","config":{"name":"lookup","description":"Look up an entry.","kind":"mcpTool","settings":{"serverId":"db","toolName":"read","arguments":{"size":10}},"inputs":[{"name":"key","type":"string"}]}},
        {"id":"p","type":"agentOutput","config":{"schema":{"type":"object","required":["label"]}}},
        {"id":"r","type":"response"},{"id":"unused","type":"agent"}
    ]`
	const edges = `[
        {"source":"s","target":"a"},{"source":"a","target":"r"},
        {"source":"a","sourceHandle":"ai:model","target":"m","targetHandle":"binding"},
        {"source":"a","sourceHandle":"ai:fallback","target":"f","targetHandle":"binding"},
        {"source":"a","sourceHandle":"ai:skill","target":"k","targetHandle":"binding"},
        {"source":"a","sourceHandle":"ai:tool","target":"t","targetHandle":"binding"},
        {"source":"a","sourceHandle":"ai:output","target":"p","targetHandle":"binding"}
    ]`
	for _, tt := range []struct{ name, from, to, want string }{
		{"valid", "", "", ""},
		{"no model", "primary", "", "select a model"},
		{"fallback", "backup", "primary", "different fallback"},
		{"unknown skill", `"name":"route","content"`, `"name":"help","content"`, "skill"},
		{"missing action", `"toolName":"read"`, `"toolName":""`, "MCP tool"},
		{"reserved input", `"name":"key"`, `"name":"size"`, "fixed value"},
		{"invalid parser", `"required":["label"]`, `"required":"label"`, "schema"},
		{"loop", `"target":"r"`, `"target":"a"`, "cycle"},
		{"incompatible", "ai:output", "ai:memory", "port"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, mock := newRunnerTestServer(t)
			n, e := strings.Replace(nodes, tt.from, tt.to, 1), strings.Replace(edges, tt.from, tt.to, 1)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .* FROM workflows WHERE id = .* AND tenant_id = .* FOR UPDATE").
				WithArgs("wf", "tenant").WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "name", "nodes", "edges", "viewport", "version"}).
				AddRow("wf", "tenant", "Flow", []byte(n), []byte(e), []byte("{}"), 1))
			if tt.want != "" {
				mock.ExpectRollback()
			} else {
				mock.ExpectExec("UPDATE workflows SET version").WithArgs(2, "wf", "tenant").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec("INSERT INTO workflow_versions").WithArgs("wf", "tenant", 2, "Flow", nil, []byte(n), []byte(e), []byte("{}"), []byte("{}")).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			}
			version, err := s.PublishWorkflowForTenant(context.Background(), "tenant", "wf")
			if tt.want == "" && (err != nil || version != 2) {
				t.Fatalf("unexpected publish %d: %v", version, err)
			}
			if tt.want != "" && (connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("expected precondition containing %q, got %v", tt.want, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWorkflowHistoryFiltersLegacyCredentials(t *testing.T) {
	exec := &pb.WorkflowExecution{OutputContent: "reply to testonly-value", EventsJson: `[{"data":{"password":"private","tool_result":"used testonly-value"}}]`, LedgerJson: `[{"data":{"secret":"private"}}]`, InputMessages: []*pb.ChatMessage{{Content: "testonly-value"}}}
	protectExecutionHistory(exec, []byte(`{"Authorization":"Bearer testonly-value","cookie":"private","region":"test"}`))
	if len(exec.RequestMetadata) != 1 || exec.RequestMetadata["region"] != "test" || strings.Contains(exec.String(), "private") || strings.Contains(exec.String(), "testonly-value") {
		t.Fatal("old workflow history should not disclose credentials")
	}
}
