package v1

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/jmoiron/sqlx"
)

// holdRun streams one request whose turns are given as chunk lists, with
// the tool loop on for ownTenantA, and returns the events and the final
// response. expect scripts the function store; it is not checked here.
func holdRun(t *testing.T, turns [][]gw.ChatResponseChunk, expect func(sqlmock.Sqlmock)) (*scriptedStream, *liveFunctionBackend, sqlmock.Sqlmock, []sseEv, map[string]interface{}) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	expect(mock)
	p := &scriptedStream{turns: turns}
	h := newStreamHarness(t, p)
	backend := &liveFunctionBackend{}
	h.srv.toolLoop = toolloop.NewLoopManagerWithBackend(sqlx.NewDb(db, "sqlmock"), true, backend)
	tenant := ownTenantA
	h.tenant.Store(&tenant)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	events := drain(t, h.postStreamBody(t, ctx, ownershipBody(true)))
	h.inflight.Wait()
	acc := &sdkAccumulator{t: t}
	for _, ev := range events {
		acc.apply(ev)
	}
	if acc.terminal != "response.completed" {
		t.Fatalf("terminal = %s, events %v", acc.terminal, names(events))
	}
	return p, backend, mock, events, acc.final
}

// addedItems returns the items the stream announced, in order, and fails on
// an output index announced twice or out of order.
func addedItems(t *testing.T, events []sseEv) []map[string]interface{} {
	t.Helper()
	var items []map[string]interface{}
	for _, ev := range events {
		if ev.name != "response.output_item.added" {
			continue
		}
		var m map[string]interface{}
		_ = json.Unmarshal([]byte(ev.data), &m)
		if idx, _ := m["output_index"].(float64); int(idx) != len(items) {
			t.Fatalf("item announced at output_index %v, want %d: %s", m["output_index"], len(items), ev.data)
		}
		item, _ := m["item"].(map[string]interface{})
		items = append(items, item)
	}
	return items
}

// The tenant has no functions when the stream starts, so the call is shown
// as it streams. A function of that name enabled before the turn is decided
// must not make the gateway run a call the client has already been shown:
// the store would now say yes, but it is not asked.
func TestResponsesStreamNeverRunsACallAlreadyShown(t *testing.T) {
	_, chunks := ownTurn("owned")
	p, backend, mock, events, final := holdRun(t, [][]gw.ChatResponseChunk{chunks}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownListQuery).WithArgs(ownTenantA).WillReturnRows(sqlmock.NewRows([]string{"name"}))
		// Enabled mid-stream: had the gate been consulted, it would run.
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
		m.ExpectExec("INSERT INTO function_executions").WillReturnResult(sqlmock.NewResult(1, 1))
	})
	if backend.calls != 0 {
		t.Fatalf("the gateway ran a call it had shown the client (%d runs)", backend.calls)
	}
	if sc, cc := p.counts(); sc+cc != 1 {
		t.Fatalf("upstream calls = %d, want the one turn", sc+cc)
	}
	if mock.ExpectationsWereMet() == nil {
		t.Fatal("the function store was asked about a call already shown")
	}
	items := addedItems(t, events)
	fcs := outputItemsOfType(final, "function_call")
	if len(fcs) != 1 || fcs[0]["call_id"] != "call_owned" || len(outputItemsOfType(final, "function_call_output")) != 0 {
		t.Fatalf("output = %v, want the call returned to the client", final["output"])
	}
	if len(items) != len(final["output"].([]interface{})) {
		t.Fatalf("announced %d items, final output has %d", len(items), len(final["output"].([]interface{})))
	}
}

// splitCall is a turn that streams one call's name in two pieces before its
// arguments.
func splitCall(id, head, tail string) []gw.ChatResponseChunk {
	return []gw.ChatResponseChunk{toolChunk(id, head, ""), toolChunk("", tail, ""), toolChunk("", "", `{"city":`), toolChunk("", "", `"Paris"}`), finishChunk("tool_calls", 5, 2)}
}

// A name that streams in pieces is classified on the whole name. "own" then
// "ed" is the tenant's owned function: held throughout, run, never shown.
func TestResponsesStreamSplitNameOfAnOwnedFunctionIsHeldAndRun(t *testing.T) {
	_, answer := ownTurn()
	_, backend, mock, events, final := holdRun(t, [][]gw.ChatResponseChunk{splitCall("call_owned", "own", "ed"), answer}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownListQuery).WithArgs(ownTenantA).WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("owned"))
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
		m.ExpectQuery(ownLookupQuery).WithArgs("owned", ownTenantA).WillReturnRows(ownedRows())
		m.ExpectExec("INSERT INTO function_executions").WillReturnResult(sqlmock.NewResult(1, 1))
	})
	if backend.calls != 1 {
		t.Fatalf("runs = %d, want the owned call run", backend.calls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	for _, item := range addedItems(t, events) {
		if item["type"] == "function_call" {
			t.Fatalf("the held call was announced: %v", item)
		}
	}
	if got := outputText(final); got != "Sunny, 21C" {
		t.Fatalf("answer = %q", got)
	}
}

// "sh" then "ell" is the client's: announced once, under its whole name,
// never under "sh", and never looked up.
func TestResponsesStreamSplitNameIsAnnouncedWhole(t *testing.T) {
	_, backend, mock, events, final := holdRun(t, [][]gw.ChatResponseChunk{splitCall("call_shell", "sh", "ell")}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownListQuery).WithArgs(ownTenantA).WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("owned"))
	})
	if backend.calls != 0 {
		t.Fatal("ran a client call")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	items := addedItems(t, events)
	var calls []map[string]interface{}
	for _, item := range items {
		if item["type"] == "function_call" {
			calls = append(calls, item)
		}
	}
	if len(calls) != 1 || calls[0]["name"] != "shell" {
		t.Fatalf("announced calls = %v, want shell once, by its whole name", calls)
	}
	if fcs := outputItemsOfType(final, "function_call"); len(fcs) != 1 || fcs[0]["name"] != "shell" || fcs[0]["arguments"] != ownCallArguments {
		t.Fatalf("final calls = %v", fcs)
	}
}

// A call with no arguments followed by another call: the first is named
// when the second starts, and both are shown in output order.
func TestResponsesStreamNoArgumentCallIsShownInOrder(t *testing.T) {
	chunks := []gw.ChatResponseChunk{toolChunk("call_apply_patch", "apply_patch", ""), toolChunk("call_shell", "shell", ""), toolChunk("", "", ownCallArguments), finishChunk("tool_calls", 5, 2)}
	_, backend, _, events, final := holdRun(t, [][]gw.ChatResponseChunk{chunks}, func(m sqlmock.Sqlmock) {
		m.ExpectQuery(ownListQuery).WithArgs(ownTenantA).WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("owned"))
	})
	if backend.calls != 0 {
		t.Fatal("ran a client call")
	}
	var order []string
	for _, item := range addedItems(t, events) {
		if item["type"] == "function_call" {
			order = append(order, item["name"].(string))
		}
	}
	if len(order) != 2 || order[0] != "apply_patch" || order[1] != "shell" {
		t.Fatalf("announced calls = %v, want apply_patch then shell", order)
	}
	if fcs := outputItemsOfType(final, "function_call"); len(fcs) != 2 {
		t.Fatalf("final calls = %v", fcs)
	}
}
