package alerts

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/enterprise"
)

type alertOrgs struct {
	mu    sync.Mutex
	calls map[string]int
	fail  bool
	tier  string
}

func (r *alertOrgs) PlanTier(context.Context, string) (string, bool) { return "free", true }
func (r *alertOrgs) ResolveOrgScope(_ context.Context, tenant string) (enterprise.OrgScope, error) {
	r.mu.Lock()
	r.calls[tenant]++
	r.mu.Unlock()
	if r.fail {
		return enterprise.OrgScope{}, errors.New("offline")
	}
	if r.tier != "" {
		return enterprise.OrgScope{Tier: r.tier}, nil
	}
	return enterprise.OrgScope{Tier: tenant, Exempt: tenant == "exempt"}, nil
}
func managedAlerts(t *testing.T, managed bool) *alertOrgs {
	t.Helper()
	if enterprise.IsDev() && managed {
		t.Skip("dev builds do not apply Cloud caps")
	}
	r := &alertOrgs{calls: map[string]int{}}
	enterprise.SetManagedGateway(managed)
	enterprise.SetPlanTierResolver(r)
	t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
	return r
}

type policyStore struct {
	AlertStore
	rules   []*AlertRuleRecord
	targets []*NotificationTargetRecord
	listErr error
}

func (s *policyStore) ListAlertRules(_ context.Context, tenant string, _ *string, enabled *bool, limit, offset int32) ([]*AlertRuleRecord, int32, error) {
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	var out []*AlertRuleRecord
	for _, r := range s.rules {
		if r.TenantID == tenant && (enabled == nil || r.Enabled == *enabled) {
			out = append(out, r)
		}
	}
	total := int32(len(out))
	if offset >= total {
		return nil, total, nil
	}
	out = out[offset:]
	if limit > 0 && int(limit) < len(out) {
		out = out[:limit]
	}
	return out, total, nil
}
func (s *policyStore) ListAllEnabledRules(context.Context) ([]*AlertRuleRecord, error) {
	return s.rules, nil
}
func (s *policyStore) GetTargetsForRule(context.Context, string, string) ([]*NotificationTargetRecord, error) {
	return s.targets, nil
}
func (s *policyStore) GetAlertRuleByBuiltinKey(_ context.Context, tenant, key string) (*AlertRuleRecord, error) {
	for _, r := range s.rules {
		if r.TenantID == tenant && r.BuiltinKey.String == key {
			return r, nil
		}
	}
	return nil, nil
}
func (s *policyStore) CreateBuiltinRuleIfMissing(_ context.Context, r *AlertRuleRecord) (bool, error) {
	s.rules = append(s.rules, r)
	return true, nil
}

func TestAlertPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, tenant    string
		managed, capped bool
	}{
		{"free", "free", true, true}, {"basic", "basic", true, false}, {"exempt", "exempt", true, false}, {"self hosted", "free", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := managedAlerts(t, tc.managed)
			at := time.Now()
			rules := []*AlertRuleRecord{
				{ID: "b", TenantID: tc.tenant, Enabled: true, CreatedAt: at},
				{ID: "later", TenantID: tc.tenant, Enabled: true, CreatedAt: at.Add(time.Second)},
				{ID: "a", TenantID: tc.tenant, Enabled: true, CreatedAt: at, MutedUntil: sql.NullTime{Time: at.Add(time.Hour), Valid: true}},
				{ID: "other", TenantID: "another", Enabled: true},
			}
			store := &policyStore{rules: rules}
			ctx := WithEntitlementPass(context.Background())
			var effective []string
			for _, r := range rules[:3] {
				ok, err := RuleEffective(ctx, store, r)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					effective = append(effective, r.ID)
				}
			}
			want := []string{"b", "later", "a"}
			if tc.capped {
				want = []string{"a"}
			}
			if !reflect.DeepEqual(effective, want) {
				t.Fatalf("effective=%v want=%v", effective, want)
			}
			if tc.managed && resolver.calls[tc.tenant] != 1 {
				t.Fatalf("lookups=%v", resolver.calls)
			}
			for _, target := range []string{"email", "webhook", "channel"} {
				err := CheckTargetType(ctx, tc.tenant, target)
				if errors.Is(err, ErrTargetTypeUnavailable) != (tc.capped && target != "email") {
					t.Fatalf("%s: %v", target, err)
				}
			}
			var capErr *RuleCapError
			if err := CheckRuleCapacity(ctx, store, tc.tenant); errors.As(err, &capErr) != tc.capped {
				t.Fatalf("capacity: %v", err)
			}
			store.rules = nil
			if err := CheckRuleCapacity(ctx, store, tc.tenant); err != nil {
				t.Fatalf("empty: %v", err)
			}
		})
	}
}

func TestSeedAlertPolicy(t *testing.T) {
	for _, tc := range []struct {
		tenant  string
		managed bool
		enabled int
	}{
		{"free", true, 1}, {"basic", true, 15}, {"exempt", true, 15}, {"free", false, 15},
	} {
		t.Run(tc.tenant+"/"+map[bool]string{true: "managed", false: "local"}[tc.managed], func(t *testing.T) {
			managedAlerts(t, tc.managed)
			store := &policyStore{}
			ctx := context.Background()
			n, err := SeedBuiltinRules(ctx, store, tc.tenant)
			if err != nil || int(n) != len(AllBuiltinRules()) {
				t.Fatalf("seeded=%d err=%v", n, err)
			}
			count := 0
			for _, r := range store.rules {
				if r.Enabled {
					count++
				}
			}
			if count != tc.enabled {
				t.Fatalf("enabled=%d want=%d", count, tc.enabled)
			}
			if n, err := EnsureIssueRules(ctx, store, tc.tenant); err != nil || n != 0 {
				t.Fatalf("ensure existing: %d %v", n, err)
			}
			missing := &policyStore{rules: []*AlertRuleRecord{{ID: "custom", TenantID: tc.tenant, Enabled: true}}}
			if n, err := EnsureIssueRules(ctx, missing, tc.tenant); err != nil || n != 3 {
				t.Fatalf("ensure missing: %d %v", n, err)
			}
			for _, r := range missing.rules[1:] {
				if r.Enabled {
					t.Fatal("automatic issue rule enabled")
				}
			}
		})
	}
}

func TestAlertPolicyUnavailable(t *testing.T) {
	r := managedAlerts(t, true)
	r.fail = true
	ctx := WithEntitlementPass(context.Background())
	store := &policyStore{}
	if err := CheckRuleCapacity(ctx, store, "free"); !errors.Is(err, enterprise.ErrPlanLookupUnavailable) {
		t.Fatal(err)
	}
	if err := CheckTargetType(ctx, "free", "email"); !errors.Is(err, enterprise.ErrPlanLookupUnavailable) {
		t.Fatal(err)
	}
	if ok, err := RuleEffective(ctx, store, &AlertRuleRecord{TenantID: "free"}); ok || !errors.Is(err, enterprise.ErrPlanLookupUnavailable) {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if r.calls["free"] != 1 {
		t.Fatal(r.calls)
	}
}

func TestEvaluatorRuleCap(t *testing.T) {
	for _, tenant := range []string{"free", "basic", "exempt"} {
		t.Run(tenant, func(t *testing.T) {
			r := managedAlerts(t, true)
			store := &policyStore{rules: []*AlertRuleRecord{
				{ID: "b", TenantID: tenant, Enabled: true, CreatedAt: time.Unix(2, 0), Metric: "error_rate"},
				{ID: "a", TenantID: tenant, Enabled: true, CreatedAt: time.Unix(1, 0), Metric: IssueMetricNew},
			}}
			e := NewEvaluator(store, nil, nil)
			queried := 0
			e.query = func(context.Context, *AlertRuleRecord) (float64, error) {
				queried++
				return 0, errors.New("stop before persistence")
			}
			e.evaluateAll(context.Background())
			want := 1
			if tenant == "free" {
				want = 0
			}
			if queried != want || r.calls[tenant] != 1 {
				t.Fatalf("queried=%d lookups=%v", queried, r.calls)
			}
		})
	}
}
