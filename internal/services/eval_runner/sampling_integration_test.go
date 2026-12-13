package eval_runner

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
)

// The reader uses a native connection and the production recorder uses
// database/sql. Exercise both, including the crash gap between stores.
func TestSamplingAcrossStores(t *testing.T) {
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	pg := migratedpg.New(t, "live_score")
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := "sampling_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ctx := t.Context()
	if err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name)
	opts.Auth.Database = name
	ch, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	sink := clickhouse.OpenDB(opts)
	defer sink.Close()
	for _, stmt := range []string{
		`CREATE TABLE otel_traces (Timestamp DateTime64(9),TraceId String,ParentSpanId String,SpanName String,ServiceName String,SpanAttributes Map(String,String),ResourceAttributes Map(String,String)) ENGINE=Memory`,
		`CREATE TABLE otel_trace_scores (ScoreId String,TraceId String,ObservationId String,
             Timestamp DateTime64(9),CreatedAt DateTime64(9),UpdatedAt DateTime64(9),
             Name String,Source String,DataType String,NumericValue Nullable(Float64),
             StringValue Nullable(String),BooleanValue Nullable(UInt8),Comment String,AuthorUserId String,
             ConfigId String,QueueId String,Metadata String,Environment String,TenantId String) ENGINE=Memory`,
	} {
		if err := ch.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pg.Exec(`INSERT INTO score_configs (id,tenant_id,name,data_type,eval_prompt,scorer_type,output_type)
        VALUES('cfg','t','Concise','BUILTIN_LENGTH_BUDGET','{"max_chars":5}','builtin','boolean')`); err != nil {
		t.Fatal(err)
	}
	rule := &SamplingEvalRuleRecord{TenantID: "t", Name: "Traffic", ScorerConfigIDs: pq.StringArray{"cfg"}, Enabled: true, LookbackSeconds: 3600, SampleRate: 1}
	if err := SaveSamplingEvalRule(ctx, pg, rule); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-time.Minute)
	for id, text := range map[string]string{"a": "Paris", "b": "Long answer"} {
		attrs := map[string]string{"tenant.id": "t", "trace.input": "example", "trace.output": `[{"message":{"role":"assistant","content":[{"type":"text","text":"` + text + `"}]}}]`}
		if err := ch.Exec(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanAttributes) VALUES(fromUnixTimestamp64Nano(?),?,?)`, at.UnixNano(), id, attrs); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{db: pg, chConn: ch, scoreRecorder: scores.NewRecorder(sink)}
	run := func(want int) {
		t.Helper()
		summary, err := r.ExecuteSamplingRule(ctx, "t", rule.ID)
		if err != nil || summary.TracesMatched != want || summary.TracesSampled != want || summary.ScoresRecorded != want {
			t.Fatalf("summary %+v err %v", summary, err)
		}
	}
	run(2)
	history, err := r.TrafficScores(ctx, "t", "cfg", rule.ID, 10, 0)
	if err != nil || len(history) != 2 || history[0].ItemID != "b" || history[0].Value != false || history[1].Value != true {
		t.Fatalf("history %+v err %v", history, err)
	}
	if other, err := r.TrafficScores(ctx, "other", "cfg", "", 10, 0); err != nil || len(other) != 0 {
		t.Fatalf("foreign evidence %+v err %v", other, err)
	}
	quality, err := r.TrafficQuality(ctx, "t", "", 7)
	if err != nil || len(quality) != 1 || quality[0].LatestFlaggedTraceID != "b" || len(quality[0].Days) != 1 || quality[0].Days[0].Flagged != 1 ||
		quality[0].Days[0].Scored != 2 || quality[0].Days[0].Mean == nil || *quality[0].Days[0].Mean != .5 {
		t.Fatalf("quality %+v %v", quality, err)
	}
	if foreign, err := r.TrafficQuality(ctx, "other", "", 7); err != nil || len(foreign) > 0 {
		t.Fatalf("other tenant %+v %v", foreign, err)
	}
	if foreign, err := r.TrafficQuality(ctx, "t", "unlinked", 7); err != nil || len(foreign) > 0 {
		t.Fatalf("unlinked rule %+v %v", foreign, err)
	}
	if flagged, err := r.FlaggedTraffic(ctx, "t", rule.ID, "cfg", 7, 100, nil); err != nil || len(flagged) != 1 || flagged[0].TraceID != "b" || flagged[0].Value != false || flagged[0].Threshold != nil {
		t.Fatalf("flagged live answers %v %v", flagged, err)
	}
	if flagged, err := r.FlaggedTraffic(ctx, "t", rule.ID, "cfg", 7, 100, map[string]bool{"b": true}); err != nil || len(flagged) > 0 {
		t.Fatalf("duplicate live answers %v %v", flagged, err)
	}
	run(0)
	saved, err := GetSamplingEvalRule(ctx, pg, rule.ID, "t")
	if err != nil || saved.LastProcessedTraceID != "b" || !saved.LastProcessedTraceAt.Time.Equal(at.Truncate(time.Microsecond)) {
		t.Fatalf("empty tick advanced cursor: %+v err %v", saved, err)
	}
	// Simulate a worker stopping before it persisted the new checkpoint.
	if _, err := pg.Exec(`UPDATE sampling_eval_rules SET last_processed_trace_id='',last_processed_trace_at=NULL,claim_until=now()-interval '1 second' WHERE id=$1`, rule.ID); err != nil {
		t.Fatal(err)
	}
	run(0)
	if history, err := r.TrafficScores(ctx, "t", "", rule.ID, 10, 0); err != nil || len(history) != 2 {
		t.Fatalf("duplicate write %+v err %v", history, err)
	}
	if _, err := pg.Exec(`UPDATE sampling_eval_rules SET claim_until=now()+interval '1 minute' WHERE id=$1`, rule.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ExecuteSamplingRule(ctx, "t", rule.ID); !errors.Is(err, ErrSamplingBusy) {
		t.Fatalf("concurrent claim: %v", err)
	}
	if _, err := pg.Exec(`UPDATE sampling_eval_rules SET claim_until=NULL,filter_predicate='{"unsupported":true}' WHERE id=$1`, rule.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ExecuteSamplingRule(ctx, "t", rule.ID); !errors.Is(err, ErrInvalidEvaluation) {
		t.Fatalf("invalid legacy filter: %v", err)
	}
	saved, err = GetSamplingEvalRule(ctx, pg, rule.ID, "t")
	if err != nil || saved.LastProcessedTraceID != "b" || saved.LastRunError == "" || saved.ClaimUntil.Valid {
		t.Fatalf("bad error checkpoint: %+v err %v", saved, err)
	}

	t.Run("live choice flags preserve the original score mapping", func(t *testing.T) {
		if _, err := pg.Exec(`INSERT INTO score_configs (id,tenant_id,name,data_type,eval_prompt,eval_model,scorer_type,output_type,choice_scores,pass_threshold)
          VALUES('choice','t','Clarity','LLM_JUDGE','Grade clarity','example','llm_judge','choice',
           '[{"choice":"Clear","score":1},{"choice":"Unclear","score":0}]',0.7)`); err != nil {
			t.Fatal(err)
		}
		rule = &SamplingEvalRuleRecord{TenantID: "t", Name: "Grade clarity", ScorerConfigIDs: pq.StringArray{"choice"}, Enabled: true, LookbackSeconds: 3600, SampleRate: 1}
		if err := SaveSamplingEvalRule(ctx, pg, rule); err != nil {
			t.Fatal(err)
		}
		r.judgeCall = func(context.Context, string, []map[string]any, map[string]any, map[string]any) (string, error) {
			return `{"choice":"Unclear"}`, nil
		}
		run(2)
		if _, err := pg.Exec(`UPDATE score_configs SET choice_scores='[]' WHERE id='choice'`); err != nil {
			t.Fatal(err)
		}
		flags, err := r.FlaggedTraffic(ctx, "t", rule.ID, "choice", 7, 10, nil)
		if err != nil || len(flags) != 2 || len(flags[0].ChoiceScores) != 2 || flags[0].ChoiceScores[1].Choice != "Unclear" || flags[0].ChoiceScores[1].Score != 0 {
			t.Fatalf("choice evidence %+v, %v", flags, err)
		}
	})
}
