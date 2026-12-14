package v1

import (
	"context"
	"errors"
	"os"
	"testing"

	"connectrpc.com/connect"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type workflowUsageEvents struct{ done map[string]string }

func (s *workflowUsageEvents) Send(evt *pb.ExecuteWorkflowEvent) error {
	if evt.Type == "done" {
		s.done = evt.Data
	}
	return nil
}

func TestPGWorkflowUsageIncludesInterruptedStreamAndPriorNodes(t *testing.T) {
	db := pgscratch.New(t, "workflow_usage")
	pgscratch.MustExec(t, db, "CREATE TABLE workflows(id UUID PRIMARY KEY)")
	for _, dir := range []string{"workflow_executions_init_20260131100000", "workflow_executions_add_ledger_20260201200000", "workflow_execution_usage_20261214022001"} {
		data, err := os.ReadFile("../../../../database/migrations/sql/postgres/" + dir + "/up.sql")
		require.NoError(t, err)
		pgscratch.MustExec(t, db, string(data))
	}
	for _, mode := range []string{"success", "interrupted", "disconnect", "write-error", "insert-error"} {
		fail := mode == "interrupted" || mode == "disconnect"
		client, disconnect := context.WithCancel(t.Context())
		t.Cleanup(disconnect)
		if mode == "write-error" {
			pgscratch.MustExec(t, db, "ALTER TABLE workflow_executions ADD CONSTRAINT reject_final CHECK (status = 'running') NOT VALID")
		}
		if mode == "insert-error" {
			pgscratch.MustExec(t, db, "ALTER TABLE workflow_executions ADD CONSTRAINT reject_insert CHECK (false) NOT VALID")
		}
		tenant, wf, run := uuid.NewString(), uuid.NewString(), uuid.NewString()
		_, err := db.Exec("INSERT INTO workflows VALUES ($1)", wf)
		require.NoError(t, err)
		reg := gw.NewRegistry()
		count := 0
		reg.Register(&gw.ProviderAdapter{ProviderName: "fixture", SupportedModelFunc: func(string) bool { return true },
			ChatStreamImpl: func(ctx context.Context, req gw.ChatCompletionRequest, cb func(gw.ChatResponseChunk) error) error {
				count++
				if count == 1 {
					u := billingmeter.SettledUsage{AttemptID: "one", Modality: billingmeter.MetricChat, Provider: "fixture", Model: "actual-v1", InputTokens: 60, OutputTokens: 4, CacheWriteTokens: 8, CacheWrite1hTokens: 7, CatalogUSD: .031, Priceable: true, RateVersion: "r1"}
					billingmeter.ObserveSettle(ctx, u)
					billingmeter.ObserveSettle(ctx, u)
				}
				text := "ok"
				if err := cb(gw.ChatResponseChunk{Model: "actual-v2", Choices: []gw.ChoiceDelta{{Delta: gw.Message{Content: []gw.ContentPart{{Type: "text", Text: &text}}}}}}); err != nil {
					return err
				}
				for range 2 {
					if err := cb(gw.ChatResponseChunk{Usage: &gw.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}}); err != nil {
						return err
					}
				}
				if count == 2 && fail {
					if mode == "disconnect" {
						disconnect()
						return ctx.Err()
					}
					return errors.New("connection lost after usage")
				}
				return nil
			}})
		ctx := contextkeys.WithTenantID(t.Context(), tenant)
		s := &Server{db: db, ctx: ctx, gateway: agentrt.NewEngine(reg, gw.NewRouter(reg, nil), nil)}
		spec := &workflowRunContext{executionID: run, correlationID: "trace-" + run, preparedWorkflow: &workflowsquery.WorkflowReadModel{
			ID: wf, TenantID: tenant, Enabled: true, Name: "usage",
			Nodes: []byte(`[
    {"id":"start","type":"start","config":{}},
    {"id":"one","type":"provider","config":{"model":"chosen","providerType":"fixture"}},
    {"id":"two","type":"provider","config":{"model":"other","providerType":"fixture"}},
    {"id":"end","type":"response","config":{"streaming":true}}]`),
			Edges: []byte(`[
    {"id":"a","source":"start","target":"one","source_handle":"out","target_handle":"in"},
    {"id":"b","source":"one","target":"two","source_handle":"out","target_handle":"in"},
    {"id":"c","source":"two","target":"end","source_handle":"out","target_handle":"in"}]`),
		}}
		events := new(workflowUsageEvents)
		runCtx := context.WithValue(contextkeys.WithTenantID(client, tenant), workflowRunContextKey{}, spec)
		err = s.runGraph(runCtx, connect.NewRequest(&pb.ExecuteWorkflowRequest{WorkflowId: wf, Messages: []*pb.ChatMessage{{Role: "user", Content: "test"}}}), events, "manual", nil)
		if mode == "write-error" || mode == "insert-error" {
			require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
			require.Nil(t, events.done)
			if mode == "insert-error" {
				require.Zero(t, count)
			} else {
				require.Equal(t, 2, count)
			}
			continue
		}
		if mode == "disconnect" {
			require.ErrorContains(t, err, "context canceled")
		} else if fail {
			require.ErrorContains(t, err, "connection lost")
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, 2, count)
		get := connect.NewRequest(&pb.GetWorkflowExecutionRequest{ExecutionId: run})
		result, err := s.GetWorkflowExecution(ctx, get)
		require.NoError(t, err)
		saved := result.Msg.Execution
		require.EqualValues(t, 76, saved.TotalTokens)
		require.EqualValues(t, 70, saved.PromptTokens)
		require.EqualValues(t, 6, saved.CompletionTokens)
		require.NotNil(t, saved.Inference)
		require.Len(t, saved.Inference.Calls, 2)
		require.Equal(t, .031, saved.Inference.KnownSubtotalUsd)
		require.Nil(t, saved.Inference.EstimatedUsd)
		require.EqualValues(t, 1, saved.Inference.UnpricedCalls)
		require.EqualValues(t, 7, saved.Inference.CacheWrite_1HTokens)
		require.Equal(t, "actual-v2", saved.Inference.Calls[1].Model)
		list, err := s.ListWorkflowExecutions(ctx, connect.NewRequest(&pb.ListWorkflowExecutionsRequest{WorkflowId: wf}))
		require.NoError(t, err)
		require.Len(t, list.Msg.Executions, 1)
		require.True(t, proto.Equal(saved.Inference, list.Msg.Executions[0].Inference))
		if fail {
			require.Equal(t, "failed", saved.Status)
		} else {
			require.Equal(t, "completed", saved.Status)
			require.Equal(t, "76", events.done["total_tokens"])
			require.Equal(t, "partial", events.done["pricing_status"])
			require.NotContains(t, events.done, "estimated_usd")
		}
		_, err = s.GetWorkflowExecution(contextkeys.WithTenantID(ctx, uuid.NewString()), get)
		require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	}
}
