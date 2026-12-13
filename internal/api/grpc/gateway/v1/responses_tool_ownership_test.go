package v1

// The chat-backed /v1/responses fallback runs a tool call itself only when
// the gateway owns it: every call in the turn must be an enabled function of
// the request's tenant. These tests drive the real Connect handler behind
// the production REST gateway (the streamHarness) with a tool loop that is
// ON, a DB-backed function lookup, a tenant on the request, and a function
// backend that counts what actually ran. Each case runs unary and streamed.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/jmoiron/sqlx"
)

const (
	ownTenantA       = "a1111111-1111-4111-8111-111111111111"
	ownTenantB       = "b1111111-1111-4111-8111-111111111111"
	ownLookupQuery   = `SELECT .* FROM functions\s+WHERE name = \$1 AND tenant_id = \$2 AND enabled = true`
	ownCallArguments = `{"city":"Paris"}`
	ownListQuery     = `SELECT name FROM functions\s+WHERE enabled = true AND tenant_id = \$1`
)

// ownTurn scripts one model turn that calls the named tools, for both the
// unary and the streamed provider call. With no names it is the final text
// turn.
func ownTurn(names ...string) (gw.ChatCompletionResponse, []gw.ChatResponseChunk) {
	if len(names) == 0 {
		return sunnyTurn(), []gw.ChatResponseChunk{textChunk("Sunny, "), textChunk("21C"), finishChunk("stop", 9, 3)}
	}
	msg := gw.Message{Role: gw.RoleAssistant}
	var chunks []gw.ChatResponseChunk
	for _, name := range names {
		msg.ToolCalls = append(msg.ToolCalls, gw.ToolCall{ID: "call_" + name, Type: "function",
			Function: gw.ToolCallFunction{Name: name, Arguments: ownCallArguments}})
		chunks = append(chunks, toolChunk("call_"+name, name, ""), toolChunk("", "", `{"city":`), toolChunk("", "", `"Paris"}`))
	}
	chunks = append(chunks, finishChunk("tool_calls", 5, 2))
	return gw.ChatCompletionResponse{ID: "x", Model: streamModelName,
		Choices: []gw.Choice{{Message: msg, FinishReason: "tool_calls"}},
		Usage:   gw.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}}, chunks
}

// ownershipBody is a request offering the tools the scripted turns call, as
// a client that declares its own tools sends one.
func ownershipBody(stream bool) string {
	tools := ""
	for i, name := range []string{"owned", "shell", "apply_patch"} {
		if i > 0 {
			tools += ","
		}
		tools += `{"type":"function","function":{"name":"` + name + `","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}`
	}
	return fmt.Sprintf(`{"model":%q,"stream":%t,"input":[{"type":"message","role":"ROLE_USER","content":[{"type":"text","text":"hi"}]}],"tools":[%s]}`, streamModelName, stream, tools)
}

type ownershipRun struct {
	h        *streamHarness
	final    map[string]interface{}
	provider *scriptedStream
	backend  *liveFunctionBackend
	events   []sseEv
}

// runOwnership posts one /v1/responses request whose first model turn calls
// the given tools. tenant is the authenticated tenant ("" for none), expect
// declares the function lookups the request may make.
func runOwnership(t *testing.T, stream bool, tenant string, calls []string, expect func(sqlmock.Sqlmock)) ownershipRun {
	t.Helper()
	return runOwnershipTurns(t, stream, tenant, [][]string{calls, nil}, expect)
}

// runOwnershipTurns is runOwnership with every model turn scripted: each
// entry is the tools that turn calls, and an empty one is the text answer.
func runOwnershipTurns(t *testing.T, stream bool, tenant string, turns [][]string, expect func(sqlmock.Sqlmock)) ownershipRun {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if stream && tenant != "" {
		// A streamed request lists the tenant's functions once, to know
		// which calls it must withhold while their turn is undecided.
		mock.ExpectQuery(ownListQuery).WithArgs(tenant).WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("owned"))
	}
	expect(mock)

	p := &scriptedStream{}
	for _, calls := range turns {
		unary, chunks := ownTurn(calls...)
		p.unary = append(p.unary, unary)
		p.turns = append(p.turns, chunks)
	}
	h := newStreamHarness(t, p)
	backend := &liveFunctionBackend{}
	h.srv.toolLoop = toolloop.NewLoopManagerWithBackend(sqlx.NewDb(db, "sqlmock"), true, backend)
	if !h.srv.toolLoop.IsEnabled() {
		t.Fatal("tool loop is off; this test is about the loop being on")
	}
	if tenant != "" {
		h.tenant.Store(&tenant)
	}

	run := ownershipRun{h: h, provider: p, backend: backend}
	if stream {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		run.events = drain(t, h.postStreamBody(t, ctx, ownershipBody(true)))
		acc := &sdkAccumulator{t: t}
		for _, ev := range run.events {
			acc.apply(ev)
		}
		if acc.terminal != "response.completed" {
			t.Fatalf("terminal = %s, events %v", acc.terminal, names(run.events))
		}
		run.final = acc.final
	} else {
		run.final = h.postUnary(t, ownershipBody(false))
	}
	h.inflight.Wait()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("function lookups: %v", err)
	}
	return run
}

func outputItemsOfType(resp map[string]interface{}, typ string) []map[string]interface{} {
	var items []map[string]interface{}
	out, _ := resp["output"].([]interface{})
	for _, raw := range out {
		if it, _ := raw.(map[string]interface{}); it["type"] == typ {
			items = append(items, it)
		}
	}
	return items
}

func (r ownershipRun) upstreamCalls() int {
	sc, cc := r.provider.counts()
	return sc + cc
}

// assertReturnedToClient checks a turn the gateway must not touch: one
// upstream call, nothing executed, and the response ending with exactly the
// model's function_call items and no tool output or follow-up text.
func assertReturnedToClient(t *testing.T, r ownershipRun, calls []string) {
	t.Helper()
	if r.backend.calls != 0 {
		t.Fatalf("the gateway executed %d functions for a turn it does not own", r.backend.calls)
	}
	if n := r.upstreamCalls(); n != 1 {
		t.Fatalf("upstream calls = %d, want exactly 1", n)
	}
	if r.final["status"] != "completed" {
		t.Fatalf("status = %v", r.final["status"])
	}
	out, _ := r.final["output"].([]interface{})
	fcs := outputItemsOfType(r.final, "function_call")
	// A streamed turn opens its (here empty) assistant message item before
	// it knows the turn is only tool calls; that predates this change and
	// is not what is under test. Nothing else may be in the output.
	extra := 0
	if r.events != nil {
		extra = len(outputItemsOfType(r.final, "message"))
	}
	if len(fcs) != len(calls) || len(out) != len(calls)+extra || extra > 1 {
		t.Fatalf("output = %v, want only the %d function_call items", out, len(calls))
	}
	if n := len(outputItemsOfType(r.final, "function_call_output")); n != 0 {
		t.Fatalf("response carries %d tool outputs the gateway had no business producing", n)
	}
	if got := outputText(r.final); got != "" {
		t.Fatalf("response carries text from a turn that never ran: %q", got)
	}
	for i, name := range calls {
		fc := fcs[i]
		if fc["name"] != name || fc["call_id"] != "call_"+name || fc["arguments"] != ownCallArguments || fc["status"] != "completed" {
			t.Fatalf("function_call %d = %v", i, fc)
		}
	}
}

func ownedRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "tenant_id", "name", "enabled", "mode", "runtime", "code"}).
		AddRow("fn", ownTenantA, "owned", true, "isolated", "nodejs20", "return 1")
}

func eachResponsesMode(t *testing.T, fn func(t *testing.T, stream bool)) {
	t.Run("unary", func(t *testing.T) { fn(t, false) })
	t.Run("stream", func(t *testing.T) { fn(t, true) })
}

// Case 2: the model calls tools the client declared and runs itself (Codex's
// shell, an SDK's function tool). The tenant has no function of that name,
// so the turn goes back as the provider produced it.
func TestResponsesClientOwnedCallsAreReturnedNotExecuted(t *testing.T) {
	calls := []string{"shell", "apply_patch"}
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, ownTenantA, calls, func(m sqlmock.Sqlmock) {
			// Unary: the first call settles it, the second is never looked
			// up. Streamed: shell is not one of the tenant's functions, so
			// the calls were shown as they streamed and are never looked up.
			if !stream {
				m.ExpectQuery(ownLookupQuery).WithArgs("shell", ownTenantA).WillReturnError(sql.ErrNoRows)
			}
		})
		assertReturnedToClient(t, r, calls)
		if stream {
			// The stream carried the calls as they were generated and ended
			// normally: argument deltas, then the completed response.
			var deltas int
			for _, ev := range r.events {
				if ev.name == "response.function_call_arguments.delta" {
					deltas++
				}
			}
			if deltas != 2*len(calls) {
				t.Fatalf("argument delta events = %d, events %v", deltas, names(r.events))
			}
		}
	})
}

// Case 3: every call is an enabled function of the request's tenant. The
// gateway runs it under that tenant and gives the model the result, as it
// always has.
func TestResponsesGatewayOwnedCallsStillExecute(t *testing.T) {
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, ownTenantA, []string{"owned"}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows()) // ownership
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows()) // execution
			m.ExpectExec("INSERT INTO function_executions").WillReturnResult(sqlmock.NewResult(1, 1))
		})
		if r.backend.calls != 1 || r.backend.tenant != ownTenantA {
			t.Fatalf("function runs = %d under tenant %q, want 1 under the request tenant", r.backend.calls, r.backend.tenant)
		}
		if n := r.upstreamCalls(); n != 2 {
			t.Fatalf("upstream calls = %d, want the tool turn and the answer", n)
		}
		r.h.inflight.Wait()
		records := r.h.mon.records()
		if len(records) != 1 || records[0].InputTokens != 14 || records[0].OutputTokens != 5 || records[0].EstimatedCost < .00028999 || records[0].EstimatedCost > .00029001 {
			t.Fatalf("tool and final answer must share one request record, got %+v", records)
		}
		if u, _ := r.final["usage"].(map[string]any); u["input_tokens"] != float64(14) || u["output_tokens"] != float64(5) || u["total_tokens"] != float64(19) {
			t.Fatalf("response did not include both turns: %v", u)
		}
		// The client is not shown a call the gateway ran, nor its output: it
		// would run the call again.
		if len(outputItemsOfType(r.final, "function_call")) != 0 || len(outputItemsOfType(r.final, "function_call_output")) != 0 {
			t.Fatalf("output = %v, want no executed call or its output", r.final["output"])
		}
		for _, ev := range r.events {
			if strings.Contains(ev.data, "call_owned") {
				t.Fatalf("the stream showed the executed call: %s %s", ev.name, ev.data)
			}
		}
		if got := outputText(r.final); got != "Sunny, 21C" {
			t.Fatalf("answer = %q", got)
		}
		// The model's second turn was given the tool result.
		msgs := r.provider.requests[1].Messages
		if last := msgs[len(msgs)-1]; last.Role != gw.RoleTool || last.ToolCallID != "call_owned" {
			t.Fatalf("second turn did not end with the tool result: %+v", last)
		}
	})
}

// Case 4: a turn that mixes one of the tenant's functions with a client
// tool. Nothing runs, not even the owned call, and every call goes back.
func TestResponsesMixedCallsAreAllReturned(t *testing.T) {
	calls := []string{"owned", "shell"}
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, ownTenantA, calls, func(m sqlmock.Sqlmock) {
			// Streamed, shell made the turn the client's as it streamed:
			// the calls were shown, so the gate is never consulted.
			if !stream {
				m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
				m.ExpectQuery(ownLookupQuery).WithArgs("shell", ownTenantA).WillReturnError(sql.ErrNoRows)
			}
		})
		assertReturnedToClient(t, r, calls)
	})
}

// Tenant A registered "owned". The same name in tenant B's request is looked
// up in tenant B only, is not found, and is tenant B's own tool to run.
func TestResponsesAnotherTenantsFunctionIsClientOwned(t *testing.T) {
	calls := []string{"owned"}
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, ownTenantB, calls, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantB).WillReturnError(sql.ErrNoRows)
		})
		assertReturnedToClient(t, r, calls)
	})
}

// Ownership that cannot be established (the lookup failed) is treated as the
// client's: nothing runs and the calls are returned.
func TestResponsesLookupFailureFailsSafe(t *testing.T) {
	calls := []string{"owned"}
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, ownTenantA, calls, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnError(errors.New("connection refused"))
		})
		assertReturnedToClient(t, r, calls)
	})
}

// A request with no authenticated tenant never reaches the function store.
// The loop used to run here under the process-wide license organization.
func TestResponsesWithoutTenantNeverExecute(t *testing.T) {
	calls := []string{"owned"}
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnership(t, stream, "", calls, func(sqlmock.Sqlmock) {})
		assertReturnedToClient(t, r, calls)
	})
}

// Ownership is decided turn by turn. The model first calls the tenant's
// function, which the gateway runs, and then, having its result, calls a tool
// of the client's. The response ends there, carrying only the client's call,
// for the client to run: the executed call and its output are not shown (the
// client would run it again) but stay in the stored response.
func TestResponsesOwnedTurnThenClientTurn(t *testing.T) {
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnershipTurns(t, stream, ownTenantA, [][]string{{"owned"}, {"shell"}, nil}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows()) // ownership
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows()) // execution
			m.ExpectExec("INSERT INTO function_executions").WillReturnResult(sqlmock.NewResult(1, 1))
			if !stream { // streamed, the shown shell call is never looked up
				m.ExpectQuery(ownLookupQuery).WithArgs("shell", ownTenantA).WillReturnError(sql.ErrNoRows)
			}
		})
		if r.backend.calls != 1 {
			t.Fatalf("function runs = %d, want only the owned call", r.backend.calls)
		}
		if n := r.upstreamCalls(); n != 2 {
			t.Fatalf("upstream calls = %d, want the owned turn and the client turn, and no third", n)
		}
		if r.final["status"] != "completed" {
			t.Fatalf("status = %v", r.final["status"])
		}
		fcs := outputItemsOfType(r.final, "function_call")
		outs := outputItemsOfType(r.final, "function_call_output")
		if len(fcs) != 1 || fcs[0]["name"] != "shell" || fcs[0]["call_id"] != "call_shell" || fcs[0]["arguments"] != ownCallArguments {
			t.Fatalf("function_call items = %v, want only the client's call", fcs)
		}
		if len(outs) != 0 {
			t.Fatalf("tool outputs = %v, want none shown", outs)
		}
		for _, ev := range r.events {
			if strings.Contains(ev.data, "call_owned") {
				t.Fatalf("the stream showed the executed call: %s %s", ev.name, ev.data)
			}
		}
		if got := outputText(r.final); got != "" {
			t.Fatalf("response carries text from a turn that never ran: %q", got)
		}
	})
}

// The executed call is hidden from the client but not forgotten: a request
// chained to the response with previous_response_id gives the model the whole
// conversation, the call the gateway ran and its result included, before the
// client's own call and the output the client sends for it.
func TestResponsesExecutedCallsStayInStoredHistory(t *testing.T) {
	eachResponsesMode(t, func(t *testing.T, stream bool) {
		r := runOwnershipTurns(t, stream, ownTenantA, [][]string{{"owned"}, {"shell"}, nil}, func(m sqlmock.Sqlmock) {
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
			m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
			m.ExpectExec("INSERT INTO function_executions").WillReturnResult(sqlmock.NewResult(1, 1))
			if !stream { // streamed, the shown shell call is never looked up
				m.ExpectQuery(ownLookupQuery).WithArgs("shell", ownTenantA).WillReturnError(sql.ErrNoRows)
			}
		})
		id, _ := r.final["id"].(string)
		r.provider.mu.Lock()
		r.provider.unary = nil // the chained turn answers with plain text
		r.provider.mu.Unlock()
		r.h.postUnary(t, fmt.Sprintf(`{"model":%q,"stream":false,"previous_response_id":%q,"input":[{"type":"function_call_output","call_id":"call_shell","output":"ok"}]}`, streamModelName, id))

		r.provider.mu.Lock()
		defer r.provider.mu.Unlock()
		msgs := r.provider.requests[len(r.provider.requests)-1].Messages
		var shape []string
		for _, m := range msgs {
			switch {
			case m.Role == gw.RoleAssistant && len(m.ToolCalls) > 0:
				shape = append(shape, "call:"+m.ToolCalls[0].ID)
			case m.Role == gw.RoleTool:
				shape = append(shape, "result:"+m.ToolCallID)
			}
		}
		if want := "call:call_owned,result:call_owned,call:call_shell,result:call_shell"; strings.Join(shape, ",") != want {
			t.Fatalf("chained history = %v, want %s", shape, want)
		}
	})
}

// When the tenant's functions cannot be listed, a streamed call cannot be
// known to be the client's until its turn is decided: it is withheld until
// then and arrives whole, never run.
func TestResponsesStreamWithheldWhenFunctionsCannotBeListed(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery(ownListQuery).WithArgs(ownTenantA).WillReturnError(errors.New("connection refused"))
	mock.ExpectQuery(ownLookupQuery).WithArgs("shell", ownTenantA).WillReturnError(sql.ErrNoRows)
	unary, chunks := ownTurn("shell")
	p := &scriptedStream{unary: []gw.ChatCompletionResponse{unary}, turns: [][]gw.ChatResponseChunk{chunks}}
	h := newStreamHarness(t, p)
	backend := &liveFunctionBackend{}
	h.srv.toolLoop = toolloop.NewLoopManagerWithBackend(sqlx.NewDb(db, "sqlmock"), true, backend)
	tenant := ownTenantA
	h.tenant.Store(&tenant)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events := drain(t, h.postStreamBody(t, ctx, ownershipBody(true)))
	acc := &sdkAccumulator{t: t}
	var deltas []string
	for _, ev := range events {
		acc.apply(ev)
		if ev.name == "response.function_call_arguments.delta" {
			var m map[string]interface{}
			_ = json.Unmarshal([]byte(ev.data), &m)
			d, _ := m["delta"].(string)
			deltas = append(deltas, d)
		}
	}
	h.inflight.Wait()
	if acc.terminal != "response.completed" || backend.calls != 0 {
		t.Fatalf("terminal = %s, runs = %d", acc.terminal, backend.calls)
	}
	if fcs := outputItemsOfType(acc.final, "function_call"); len(fcs) != 1 || fcs[0]["name"] != "shell" || fcs[0]["arguments"] != ownCallArguments {
		t.Fatalf("function_call items = %v", fcs)
	}
	if len(deltas) != 1 || deltas[0] != ownCallArguments {
		t.Fatalf("argument deltas = %q, want the arguments whole, once", deltas)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
