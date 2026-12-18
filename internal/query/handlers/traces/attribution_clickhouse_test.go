package traces

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/query"
)

func TestFallbackCostKeepsOneServingIdentityClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp,TraceId,SpanId,SpanName,SpanAttributes,StatusCode)")
	if err != nil {
		t.Fatal(err)
	}
	for id, identity := range map[string]map[string]string{
		"no-provider": {"gen_ai.response.model": "served"},
		"no-model":    {"provider": "winner"},
		"complete":    {"gen_ai.response.model": "served", "provider": "winner", "provider.api_key_id": "winner-key"},
	} {
		identity["tenant.id"] = "a"
		identity["cost_usd"] = "0.03"
		if err := batch.Append(now, id, "a", "provider.winner", identity, "Ok"); err != nil {
			t.Fatal(err)
		}
		if err := batch.Append(now, id, "z", "provider.failed", map[string]string{"tenant.id": "a", "provider": "failed", "model.served": "wrong", "provider.api_key_id": "failed-key", "cost_usd": "0.02"}, "Error"); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	sql, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: now.Add(-time.Second), End: now.Add(time.Second)})
	rows, err := conn.Query(ctx, "SELECT TraceId,model,provider,provider_key,cost FROM ("+sql+")", args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := map[string][3]string{"no-provider": {"served", "", ""}, "no-model": {"", "winner", ""}, "complete": {"served", "winner", "winner-key"}}
	for rows.Next() {
		var id string
		var got [3]string
		var usd float64
		if err := rows.Scan(&id, &got[0], &got[1], &got[2], &usd); err != nil {
			t.Fatal(err)
		}
		if usd != .05 || got != want[id] {
			t.Errorf("%s: %v $%g want %v $0.05", id, got, usd, want[id])
		}
		delete(want, id)
	}
	if rows.Err() != nil || len(want) != 0 {
		t.Fatalf("rows error %v, missing %v", rows.Err(), want)
	}
	res, err := NewGetTraceHandler(conn).Handle(tenantCtx("a"), NewGetTraceQuery("no-provider", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	tr := res.(query.TraceReadModel)
	if tr.LLMModel != "served" || tr.ServedModel == "wrong" || tr.Provider != "" || tr.TotalCost != .05 {
		t.Errorf("trace uses the wrong serving identity: model %q served %q provider %q cost %g", tr.LLMModel, tr.ServedModel, tr.Provider, tr.TotalCost)
	}
}
