package database

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const turnUsageMigration = "agent_turn_usage_20261214021501"

func turnSQL(t *testing.T, dir, step string) string {
	t.Helper()
	sql, err := os.ReadFile("migrations/sql/postgres/" + dir + "/" + step + ".sql")
	require.NoError(t, err)
	return string(sql)
}

func turnDB(t *testing.T) (*sqlx.DB, string, string) {
	t.Helper()
	db := pgscratch.New(t, "turn_usage")
	for _, dir := range []string{"agents_init_20260201000000", "agent_session_turns_cache_tokens_20260511233731", "agent_session_turns_add_timeline_20260620224628", "billing_usage_records_20260226223000"} {
		pgscratch.MustExec(t, db, turnSQL(t, dir, "up"))
	}
	agent, session, tenant := uuid.NewString(), uuid.NewString(), uuid.NewString()
	_, err := db.Exec(`INSERT INTO agent_definitions(id,tenant_id,name,model) VALUES ($1,$2,'test','wrong-config')`, agent, tenant)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO agent_sessions(id,agent_id,tenant_id) VALUES ($1,$2,$3)`, session, agent, tenant)
	require.NoError(t, err)
	return db, session, tenant
}

func turnEvent(session string, turn, rev int, calls ...inferenceusage.Call) Event {
	at := time.Date(2026, 12, 10, 10, 0, 0, rev*1000, time.UTC)
	payload := map[string]any{"id": uuid.NewString(), "session_id": session, "turn_number": turn, "status": "completed",
		"created_at": at, "completed_at": at, "prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12, "latency_ms": 9,
		"expected_turn_count": turn - 1, "user_input": "input", "assistant_output": "output", "tool_calls": []any{}}
	if calls != nil {
		payload["model_calls"] = calls
	}
	body, _ := json.Marshal(payload)
	return Event{ID: uuid.NewString(), Type: "agent.turn.completed", Stream: "agent-sessions", Payload: body, CreatedAt: at.Unix()}
}

func checkSession(t *testing.T, db *sqlx.DB, s string, count, sum int) {
	t.Helper()
	var c, n int
	require.NoError(t, db.QueryRow(`SELECT turn_count,total_tokens FROM agent_sessions WHERE id=$1`, s).Scan(&c, &n))
	require.Equal(t, count, c)
	require.Equal(t, sum, n)
}

func TestPGTurnUsage(t *testing.T) {
	db, s, tenant := turnDB(t)
	pgscratch.MustExec(t, db, turnSQL(t, turnUsageMigration, "up"))
	pm := NewProjectionManager(db, nil)
	ctx := context.Background()
	a := inferenceusage.Call{ID: "paid", Provider: "served", Model: "snapshot", RateVersion: "v1", Source: inferenceusage.SourceSettlement, Input: 100, Output: 9, CacheRead: 70, CacheWrite: 20, CacheWrite1h: 8, USD: .013}
	b := inferenceusage.Call{ID: "other", Provider: "another", Model: "other", Source: inferenceusage.SourceUnknown, Input: 22, Output: 1}
	third := turnEvent(s, 3, 1, a, b, a)
	require.NoError(t, pm.handleAgentTurnCompleted(ctx, third))
	checkSession(t, db, s, 1, 132)
	require.NoError(t, pm.handleAgentTurnCompleted(ctx, third))
	require.NoError(t, pm.handleAgentTurnCompleted(ctx, turnEvent(s, 1, 2)))
	checkSession(t, db, s, 2, 144)
	var cost float64
	var qty, missing int
	var provider, model string
	require.NoError(t, db.QueryRow(`SELECT cost_usd,quantity,metadata->>'provider', metadata->>'model', (metadata->>'unpriced_calls')::int FROM billing_usage_records WHERE tenant_id=$1 AND source_ref=$2`, tenant, s+":3").Scan(&cost, &qty, &provider, &model, &missing))
	require.Equal(t, .013, cost)
	require.Equal(t, 132, qty)
	require.Equal(t, 1, missing)
	require.Equal(t, "mixed", model)
	require.Equal(t, "mixed", provider)
	// Older events must never acquire a price from mutable configuration.
	require.NoError(t, db.QueryRow(`SELECT cost_usd,metadata->>'pricing_status' FROM billing_usage_records WHERE source_ref=$1`, s+":1").Scan(&cost, &model))
	require.Zero(t, cost)
	require.Equal(t, "unpriced", model)

	a.USD = .009
	corrected := turnEvent(s, 3, 3, a)
	require.NoError(t, pm.handleAgentTurnCompleted(ctx, corrected))
	require.NoError(t, pm.handleAgentTurnCompleted(ctx, third))
	checkSession(t, db, s, 2, 121)
	require.NoError(t, db.QueryRow(`SELECT cost_usd,quantity,metadata->>'provider',metadata->>'model' FROM billing_usage_records WHERE source_ref=$1`, s+":3").Scan(&cost, &qty, &provider, &model))
	require.Equal(t, .009, cost)
	require.Equal(t, 109, qty)
	require.Equal(t, "served", provider)
	require.Equal(t, "snapshot", model)
	var version string
	require.NoError(t, db.Get(&version, `SELECT model_calls->0->>'rate_version' FROM agent_session_turns WHERE session_id=$1 AND turn_number=3`, s))
	require.Equal(t, "v1", version)
	pgscratch.MustExec(t, db, `ALTER TABLE billing_usage_records ADD CONSTRAINT fault CHECK (quantity<200)`)
	a.Input = 300
	require.Error(t, pm.handleAgentTurnCompleted(ctx, turnEvent(s, 3, 4, a)))
	checkSession(t, db, s, 2, 121)
	require.NoError(t, db.Get(&qty, `SELECT total_tokens FROM agent_session_turns WHERE session_id=$1 AND turn_number=3`, s))
	require.Equal(t, 109, qty)
}

func TestPGConcurrentTurnUsage(t *testing.T) {
	db, s, _ := turnDB(t)
	pgscratch.MustExec(t, db, turnSQL(t, turnUsageMigration, "up"))
	pm := NewProjectionManager(db, nil)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 1; i <= 10; i++ {
		e := turnEvent(s, i, i)
		for range 2 {
			wg.Go(func() {
				if err := pm.handleAgentTurnCompleted(ctx, e); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	checkSession(t, db, s, 10, 120)
	var n int
	require.NoError(t, db.Get(&n, `SELECT count(*) FROM billing_usage_records WHERE resource_id=$1`, s))
	require.Equal(t, 10, n)
}

func TestPGTurnUsageMigrationRepairsOnlyCounters(t *testing.T) {
	db, s, _ := turnDB(t)
	_, err := db.Exec(`INSERT INTO agent_session_turns(session_id,turn_number,total_tokens) VALUES($1,1,10),($1,3,80)`, s)
	require.NoError(t, err)
	pgscratch.MustExec(t, db, turnSQL(t, turnUsageMigration, "up"))
	checkSession(t, db, s, 2, 90)
	var n int
	require.NoError(t, db.Get(&n, `SELECT count(*) FROM billing_usage_records`))
	require.Zero(t, n)
	pgscratch.MustExec(t, db, turnSQL(t, turnUsageMigration, "down"), turnSQL(t, turnUsageMigration, "up"))
	checkSession(t, db, s, 2, 90)
}

func TestPGTurnUsageTenantGuard(t *testing.T) {
	db, s, tenant := turnDB(t)
	pgscratch.MustExec(t, db, turnSQL(t, turnUsageMigration, "up"))
	pm := NewProjectionManager(db, nil)
	event := turnEvent(s, 1, 1)
	var data map[string]any
	require.NoError(t, json.Unmarshal(event.Payload, &data))
	data["tenant_id"] = uuid.NewString()
	event.Payload, _ = json.Marshal(data)
	require.Error(t, pm.handleAgentTurnCompleted(t.Context(), event))
	checkSession(t, db, s, 0, 0)
	data["tenant_id"] = tenant
	event.Payload, _ = json.Marshal(data)
	require.NoError(t, pm.handleAgentTurnCompleted(t.Context(), event))
	checkSession(t, db, s, 1, 12)
}

func TestPGSessionRegistrationRejectsMismatchedOwnerAndPreservesReplay(t *testing.T) {
	db, s, tenant := turnDB(t)
	pgscratch.MustExec(t, db, `ALTER TABLE agent_sessions ADD COLUMN trooper_id UUID, ADD COLUMN revision_id UUID;
 UPDATE agent_sessions SET status='completed',turn_count=4,total_tokens=17`)
	var agent string
	require.NoError(t, db.Get(&agent, `SELECT agent_id FROM agent_sessions WHERE id=$1`, s))
	pm := NewProjectionManager(db, nil)
	register := func(tenantID string) error {
		data, err := json.Marshal(map[string]any{"id": s, "agent_id": agent, "tenant_id": tenantID, "status": "created", "turn_count": 0, "total_tokens": 0,
			"created_at": time.Now(), "updated_at": time.Now()})
		require.NoError(t, err)
		return pm.handleAgentSessionCreated(t.Context(), Event{Payload: data})
	}
	require.Error(t, register(uuid.NewString()))
	require.NoError(t, register(tenant))
	checkSession(t, db, s, 4, 17)
	var status string
	require.NoError(t, db.Get(&status, `SELECT status FROM agent_sessions WHERE id=$1`, s))
	require.Equal(t, "completed", status)
}
