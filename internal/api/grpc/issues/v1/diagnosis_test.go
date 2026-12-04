package issues

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	issuepkg "github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	issuespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestIssueDiagnosisMapping(t *testing.T) {
	for _, d := range []*issuepkg.Diagnosis{nil, {Rule: "provider.auth", Source: "RULE", Headline: "headline", WhatHappened: "happened", LikelyCause: "cause", CauseNote: "note", Fix: "fix", Actions: []issuepkg.DiagnosisAction{{Kind: "provider_keys", Label: "Update provider key", Params: map[string]string{"provider": "openai"}}}}} {
		got := toProtoIssue(issuepkg.Issue{Fingerprint: "abc", Diagnosis: d}).GetDiagnosis()
		if d == nil {
			if got != nil {
				t.Fatal(got)
			}
			continue
		}
		if got == nil || got.Rule != d.Rule || got.Source != issuespb.DiagnosisSource_DIAGNOSIS_SOURCE_RULE || got.Headline != d.Headline || got.WhatHappened != d.WhatHappened || got.LikelyCause != d.LikelyCause || got.CauseNote != d.CauseNote || got.Fix != d.Fix || len(got.Actions) != 1 || got.Actions[0].Params["provider"] != "openai" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestExplainIssueRequiresTenant(t *testing.T) {
	_, err := (&Server{}).ExplainIssue(context.Background(), connect.NewRequest(&issuespb.ExplainIssueRequest{}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("%v", err)
	}
}

func TestAIDiagnosisMapping(t *testing.T) {
	d := toProtoDiagnosis(&issuepkg.Diagnosis{Rule: "ai", Source: "AI", Model: "model", Headline: "headline", WhatHappened: "happened", Fix: "fix"})
	if d.Source != issuespb.DiagnosisSource_DIAGNOSIS_SOURCE_AI || d.Rule != "ai" || d.Model != "model" || len(d.Actions) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestExplainIssueRejectsInvalidInput(t *testing.T) {
	ctx := contextkeys.WithTenantID(context.Background(), "tenant")
	server := CreateServer(ctx, issuepkg.NewService(nil, nil))
	for _, req := range []*issuespb.ExplainIssueRequest{
		{Fingerprint: ""},
		{Fingerprint: "fp", From: &timestamppb.Timestamp{Seconds: 1 << 62}},
		{Fingerprint: "fp", From: &timestamppb.Timestamp{Seconds: 2}, To: &timestamppb.Timestamp{Seconds: 1}},
	} {
		if _, err := server.ExplainIssue(ctx, connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("request=%v error=%v", req, err)
		}
	}
}
