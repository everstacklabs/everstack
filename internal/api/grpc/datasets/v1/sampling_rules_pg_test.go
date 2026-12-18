package v1

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/datasets/v1"
)

func TestPGLiveEvaluationRules(t *testing.T) {
	db := migratedpg.New(t, "sampling_eval")
	s := &EvalServer{db: db}
	ctx := contextkeys.WithTenantID(t.Context(), "t")
	foreign := contextkeys.WithTenantID(t.Context(), "another")
	for _, stmt := range []string{
		`INSERT INTO score_configs (id,tenant_id,name,data_type) VALUES
        ('ref','t','Match','BUILTIN_EXACT_MATCH'),('length','t','Format','BUILTIN_JSON_VALIDITY'),
        ('human','t','Correct','BOOLEAN'),('not-mine','another','Valid','BUILTIN_JSON_VALIDITY')`,
		`INSERT INTO datasets (id,tenant_id,name) VALUES('ds','t','Examples')`,
		`INSERT INTO eval_schedules (id,tenant_id,name,dataset_id,eval_target_type,cron_expression,enabled) VALUES ('def','t','Eval','ds','model','',FALSE)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	create := &pb.CreateSamplingEvalRuleRequest{Name: "Billing answers", TenantId: "another", SampleRate: proto.Float64(0), IntervalSeconds: proto.Int32(0), EvaluationId: proto.String("def")}
	for _, ids := range [][]string{nil, {"ref"}, {"human"}, {"length", "length"}, {"not-mine"}} {
		create.ScorerConfigIds = ids
		if _, err := s.CreateSamplingEvalRule(ctx, connect.NewRequest(create)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("accepted scorers %v: %v", ids, err)
		}
	}
	create.ScorerConfigIds = []string{"length"}
	create.FilterPredicate, _ = structpb.NewStruct(map[string]any{"unknown": "value"})
	if _, err := s.CreateSamplingEvalRule(ctx, connect.NewRequest(create)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("accepted invalid filter %v", err)
	}
	create.FilterPredicate, _ = structpb.NewStruct(map[string]any{"model": "alias"})
	if _, err := s.CreateSamplingEvalRule(t.Context(), connect.NewRequest(create)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("body tenant accepted %v", err)
	}
	made, err := s.CreateSamplingEvalRule(ctx, connect.NewRequest(create))
	if err != nil {
		t.Fatal(err)
	}
	r := made.Msg.Rule
	if r.SampleRate != 0 || r.IntervalSeconds != 0 || r.LookbackSeconds != 300 || !r.Enabled || r.Revision != 1 || r.EvaluationId != "def" || r.TenantId != "t" {
		t.Fatal(r)
	}
	if _, err := s.GetSamplingEvalRule(foreign, connect.NewRequest(&pb.GetSamplingEvalRuleRequest{Id: r.Id, TenantId: "t"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign read %v", err)
	}
	if _, err := s.DeleteEvaluation(ctx, connect.NewRequest(&pb.DeleteEvaluationRequest{Id: "def"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("orphaned rule %v", err)
	}
	if _, err := db.Exec(`UPDATE sampling_eval_rules SET claim_token='inflight',claim_until=now()+interval '1 min' WHERE id=$1`, r.Id); err != nil {
		t.Fatal(err)
	}
	edit := connect.NewRequest(&pb.UpdateSamplingEvalRuleRequest{Id: r.Id, SampleRate: proto.Float64(0.2), ExpectedRevision: &r.Revision})
	if _, err := s.UpdateSamplingEvalRule(ctx, edit); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("lost lease %v", err)
	}
	pause, err := s.UpdateSamplingEvalRule(ctx, connect.NewRequest(&pb.UpdateSamplingEvalRuleRequest{Id: r.Id, Enabled: proto.Bool(false)}))
	if err != nil || pause.Msg.Rule.Enabled || pause.Msg.Rule.Revision != 2 {
		t.Fatalf("pause %v %v", pause, err)
	}
	if _, err := s.UpdateSamplingEvalRule(ctx, edit); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("stale revision %v", err)
	}
	if _, err := db.Exec(`UPDATE sampling_eval_rules SET claim_until=now()-interval '1 min' WHERE id=$1`, r.Id); err != nil {
		t.Fatal(err)
	}
	edit.Msg.ExpectedRevision = proto.Int32(2)
	changed, err := s.UpdateSamplingEvalRule(ctx, edit)
	if err != nil || changed.Msg.Rule.SampleRate != 0.2 || changed.Msg.Rule.Enabled || changed.Msg.Rule.FilterPredicate.AsMap()["model"] != "alias" || changed.Msg.Rule.EvaluationId != "def" {
		t.Fatalf("partial update %v %v", changed, err)
	}
	for owner, want := range map[string]int32{"def": 1, "other": 0} {
		list, err := s.ListSamplingEvalRules(ctx, connect.NewRequest(&pb.ListSamplingEvalRulesRequest{EvaluationId: &owner}))
		if err != nil || list.Msg.Total != want {
			t.Fatalf("link filter %v %v", list, err)
		}
	}
	for range 2 {
		if _, err := s.DeleteSamplingEvalRule(ctx, connect.NewRequest(&pb.DeleteSamplingEvalRuleRequest{Id: r.Id})); err != nil {
			t.Fatal(err)
		}
	}
}
