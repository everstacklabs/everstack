package alerts

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1/alertsconnect"
)

// Every alerts RPC applies the feature gate before touching the store: the
// gate's refusal comes back from each handler, and the store (whose methods
// panic here) is never reached.
func TestEveryAlertsRPCIsGated(t *testing.T) {
	refused := connect.NewError(connect.CodeFailedPrecondition, errors.New("refused"))
	var seen []string
	s := CreateServer(context.Background(), &targetStore{}, nil)
	s.SetFeatureGate(func(_ context.Context, procedure string) error {
		seen = append(seen, procedure)
		return refused
	})
	handler := reflect.TypeOf((*alertsconnect.AlertsServiceHandler)(nil)).Elem()
	sv := reflect.ValueOf(s)
	for i := 0; i < handler.NumMethod(); i++ {
		m := handler.Method(i)
		reqType := m.Type.In(1) // *connect.Request[T]
		msg := reflect.New(reqType.Elem().Field(0).Type.Elem())
		req := reflect.New(reqType.Elem())
		req.Elem().Field(0).Set(msg)
		out := sv.MethodByName(m.Name).Call([]reflect.Value{reflect.ValueOf(tenantCtx()), req})
		err, _ := out[1].Interface().(error)
		if !errors.Is(err, refused) {
			t.Fatalf("%s: err = %v, want the gate's refusal", m.Name, err)
		}
	}
	if len(seen) != handler.NumMethod() {
		t.Fatalf("gate saw %d calls for %d RPCs", len(seen), handler.NumMethod())
	}
	for _, p := range seen {
		if !strings.HasPrefix(p, "/everstack.alerts.v1.AlertsService/") {
			t.Fatalf("procedure %q", p)
		}
	}
}

// rulesStore serves ListAlertRules for the plan test.
type rulesStore struct {
	alerts.AlertStore
	rules []*alerts.AlertRuleRecord
}

func (s *rulesStore) GetAlertRuleByBuiltinKey(_ context.Context, _, key string) (*alerts.AlertRuleRecord, error) {
	for _, r := range s.rules {
		if r.BuiltinKey.String == key {
			return r, nil
		}
	}
	return nil, nil
}

func (s *rulesStore) CreateBuiltinRuleIfMissing(_ context.Context, r *alerts.AlertRuleRecord) (bool, error) {
	s.rules = append(s.rules, r)
	return true, nil
}

func (s *rulesStore) ListAlertRules(_ context.Context, tenantID string, _ *string, _ *bool, _, _ int32) ([]*alerts.AlertRuleRecord, int32, error) {
	var out []*alerts.AlertRuleRecord
	for _, r := range s.rules {
		if r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, int32(len(out)), nil
}

func (s *rulesStore) GetRuleTargetIDs(context.Context, string) ([]string, error) { return nil, nil }

type planOrgs map[string]string

func (p planOrgs) PlanTier(_ context.Context, tenantID string) (string, bool) {
	t, ok := p[tenantID]
	return t, ok
}

func (p planOrgs) ResolveOrgScope(_ context.Context, tenantID string) (enterprise.OrgScope, error) {
	return enterprise.OrgScope{OrganizationID: "org-" + tenantID, Tier: p[tenantID]}, nil
}

func signedIn(tenantID string) context.Context {
	ctx := contextkeys.WithTenantID(context.Background(), tenantID)
	ctx = contextkeys.WithUserID(ctx, "u1")
	return contextkeys.WithTenantAuthenticated(ctx)
}

func TestAlertsRPCFollowsTheCloudPlan(t *testing.T) {
	if enterprise.IsDev() {
		t.Skip("dev builds open every gate")
	}
	enterprise.SetManagedGateway(true)
	enterprise.SetPlanTierResolver(planOrgs{"t-pro": "pro", "t-free": "free"})
	t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })

	store := &rulesStore{}
	s := CreateServer(context.Background(), store, nil)
	s.SetFeatureGate(middleware.NewFeatureGateInterceptor(nil, "alerts", "Alerts", "ee").CheckWithPlan)

	resp, err := s.ListAlertRules(signedIn("t-pro"), connect.NewRequest(&alertspb.ListAlertRulesRequest{}))
	if err != nil {
		t.Fatalf("pro: %v", err)
	}
	var issueRules int
	for _, r := range resp.Msg.Rules {
		if strings.HasPrefix(r.Metric, alerts.IssueMetricPrefix) {
			issueRules++
			if r.Enabled || r.Category != alertspb.AlertCategory_ALERT_CATEGORY_ISSUES {
				t.Fatalf("issue rule %s: enabled=%v category=%v", r.Metric, r.Enabled, r.Category)
			}
		}
	}
	if issueRules != 3 {
		t.Fatalf("issue rules listed = %d, want 3", issueRules)
	}

	_, err = s.ListAlertRules(signedIn("t-free"), connect.NewRequest(&alertspb.ListAlertRulesRequest{}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("free: err = %v, want FailedPrecondition", err)
	}
	if _, err := s.GetAlertsSummary(signedIn("t-free"), connect.NewRequest(&alertspb.GetAlertsSummaryRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("free summary: err = %v, want FailedPrecondition", err)
	}
}

// Off managed gateways the gate is the license check as before: dev builds
// allow, the Community Edition refuses.
func TestAlertsRPCSelfHosted(t *testing.T) {
	enterprise.SetManagedGateway(false)
	s := CreateServer(context.Background(), &rulesStore{}, nil)
	s.SetFeatureGate(middleware.NewFeatureGateInterceptor(nil, "alerts", "Alerts", "dev").CheckWithPlan)
	if _, err := s.ListAlertRules(signedIn("t"), connect.NewRequest(&alertspb.ListAlertRulesRequest{})); err != nil {
		t.Fatalf("dev: %v", err)
	}
	if enterprise.IsDev() {
		return
	}
	s.SetFeatureGate(middleware.NewFeatureGateInterceptor(nil, "alerts", "Alerts", "ce").CheckWithPlan)
	if _, err := s.ListAlertRules(signedIn("t"), connect.NewRequest(&alertspb.ListAlertRulesRequest{})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("ce: err = %v, want FailedPrecondition", err)
	}
}

func TestIssueRulesAcceptOnlyBuiltInControls(t *testing.T) {
	s, _ := newTestServer()
	for _, metric := range []string{alerts.IssueMetricNew, " issue.custom "} {
		_, err := s.CreateAlertRule(tenantCtx(), connect.NewRequest(&alertspb.CreateAlertRuleRequest{Metric: metric}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("create %s: %v", metric, err)
		}
		if err := validateIssueRuleEdit(&alerts.AlertRuleRecord{Metric: "error_rate"}, &alertspb.UpdateAlertRuleRequest{Metric: &metric}); err == nil {
			t.Fatal("converted metric", metric)
		}
	}
	window := int32(86400)
	update := &alertspb.UpdateAlertRuleRequest{DurationSeconds: &window}
	spike := &alerts.AlertRuleRecord{Metric: alerts.IssueMetricSpike}
	if err := validateIssueRuleEdit(spike, update); err != nil {
		t.Fatal(err)
	}
	if err := validateIssueRuleEdit(&alerts.AlertRuleRecord{Metric: alerts.IssueMetricNew}, update); err == nil {
		t.Fatal("new accepted spike window")
	}
	window++
	if err := validateIssueRuleEdit(spike, update); err == nil {
		t.Fatal("accepted a window over 24 hours")
	}
}
