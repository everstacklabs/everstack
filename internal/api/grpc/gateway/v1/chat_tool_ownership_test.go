package v1

// Chat completions and the server-side tool loop: the cases the ownership
// table in live_toolloop_test.go does not cover. The unary branch is the only
// chat branch that runs the loop (/v1/messages reaches it as a chat request
// with an explicit stream:false); the streaming branch never does.

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/jmoiron/sqlx"
)

type chatOwnershipRun struct {
	provider *liveLoopProvider
	backend  *liveFunctionBackend
	frames   []*pb.ChatCompletionResponse
}

func (r chatOwnershipRun) toolCalls() (n int, finish string) {
	for _, f := range r.frames {
		for _, c := range f.Choices {
			if c.Message != nil {
				n += len(c.Message.ToolCalls)
			}
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
		}
	}
	return n, finish
}

func runChatOwnership(t *testing.T, stream bool, tenant string, calls []string, expect func(sqlmock.Sqlmock)) chatOwnershipRun {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expect(mock)
	p := &liveLoopProvider{scriptedModel: &scriptedModel{name: "pp", model: "m-primary"}, replies: []gw.ChatCompletionResponse{liveReply(calls...), liveReply()}}
	s := attemptServer(t, newAttemptSink(), nil, p.scriptedModel)
	s.defaultBundle.Load().reg.Register(p)
	run := chatOwnershipRun{provider: p, backend: &liveFunctionBackend{}}
	s.toolLoop = toolloop.NewLoopManagerWithBackend(sqlx.NewDb(db, "sqlmock"), true, run.backend)
	ctx := contextkeys.WithTenantID(context.Background(), tenant)
	if err := processChatCompletion(ctx, s, chatReq("m-primary", stream), func(r *pb.ChatCompletionResponse) error {
		run.frames = append(run.frames, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("function lookups: %v", err)
	}
	return run
}

// A lookup that fails leaves ownership undetermined: the unary branch runs
// nothing and returns the model's tool calls after its one upstream call.
func TestChatUnaryLookupFailureFailsSafe(t *testing.T) {
	const tenant = "a1111111-1111-4111-8111-111111111111"
	r := runChatOwnership(t, false, tenant, []string{"owned"}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", tenant).WillReturnError(errors.New("connection refused"))
	})
	n, finish := r.toolCalls()
	if len(r.provider.requests) != 1 || r.backend.calls != 0 || n != 1 || finish != "tool_calls" {
		t.Fatalf("upstream=%d executed=%d tool_calls=%d finish=%q", len(r.provider.requests), r.backend.calls, n, finish)
	}
}

// The streaming branch never runs the loop, whoever owns the call: the
// tenant's own function is streamed back as a tool call like any other, and
// the function store is not even consulted.
func TestChatStreamNeverRunsTheToolLoop(t *testing.T) {
	const tenant = "a1111111-1111-4111-8111-111111111111"
	r := runChatOwnership(t, true, tenant, []string{"owned"}, func(sqlmock.Sqlmock) {})
	n, finish := r.toolCalls()
	if r.provider.streamCalls != 1 || len(r.provider.requests) != 0 || r.backend.calls != 0 || n != 1 || finish != "tool_calls" {
		t.Fatalf("stream calls=%d unary calls=%d executed=%d tool_calls=%d finish=%q",
			r.provider.streamCalls, len(r.provider.requests), r.backend.calls, n, finish)
	}
}

// A function registered under another tenant id (on a self-hosted install,
// an older tenant id of the same deployment) is not the request tenant's: the
// scoped lookup misses, the call is returned to the client and nothing runs.
// That no name-only query is ever issued is proven at the lookup itself
// (toolloop TestDBLookupNeverResolvesByNameAlone); that a row under another
// tenant id is refused even if a lookup returned one, by the invoker and gate
// tests (TestLookupNeverResolvesAnotherTenantsFunction,
// TestOwnershipGateRefusesARowUnderAnotherTenant).
func TestChatUnaryFunctionUnderAnotherTenantIDIsReturned(t *testing.T) {
	const tenant = "a1111111-1111-4111-8111-111111111111"
	r := runChatOwnership(t, false, tenant, []string{"owned"}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", tenant).WillReturnError(sql.ErrNoRows)
	})
	if n, finish := r.toolCalls(); r.backend.calls != 0 || len(r.provider.requests) != 1 || n != 1 || finish != "tool_calls" {
		t.Fatalf("executed=%d upstream=%d tool_calls=%d finish=%q", r.backend.calls, len(r.provider.requests), n, finish)
	}
}
