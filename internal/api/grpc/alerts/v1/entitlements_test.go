package alerts

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/enterprise"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

type capResolver struct {
	tier   string
	exempt bool
	err    error
}

func (r capResolver) PlanTier(context.Context, string) (string, bool) { return r.tier, true }
func (r capResolver) ResolveOrgScope(context.Context, string) (enterprise.OrgScope, error) {
	return enterprise.OrgScope{Tier: r.tier, Exempt: r.exempt}, r.err
}

type capStore struct {
	alerts.AlertStore
	rules  []*alerts.AlertRuleRecord
	target *alerts.NotificationTargetRecord
	writes int
}

func (s *capStore) ListNotificationTargets(context.Context, string, *string, int32, int32) ([]*alerts.NotificationTargetRecord, int32, error) {
	return nil, 0, nil
}

func (s *capStore) ListAlertRules(_ context.Context, tenant string, _ *string, enabled *bool, _, _ int32) ([]*alerts.AlertRuleRecord, int32, error) {
	var out []*alerts.AlertRuleRecord
	for _, r := range s.rules {
		if r.TenantID == tenant && (enabled == nil || r.Enabled == *enabled) {
			out = append(out, r)
		}
	}
	return out, int32(len(out)), nil
}
func (s *capStore) GetAlertRule(_ context.Context, id, tenant string) (*alerts.AlertRuleRecord, error) {
	for _, r := range s.rules {
		if r.ID == id && r.TenantID == tenant {
			copy := *r
			return &copy, nil
		}
	}
	return nil, nil
}
func (s *capStore) CreateAlertRule(_ context.Context, r *alerts.AlertRuleRecord, _ ...string) error {
	s.writes++
	s.rules = append(s.rules, r)
	return nil
}
func (s *capStore) UpdateAlertRule(context.Context, *alerts.AlertRuleRecord, ...string) error {
	s.writes++
	return nil
}
func (s *capStore) GetRuleTargetIDs(context.Context, string) ([]string, error) { return nil, nil }
func (s *capStore) GetNotificationTarget(context.Context, string, string) (*alerts.NotificationTargetRecord, error) {
	copy := *s.target
	return &copy, nil
}
func (s *capStore) CreateNotificationTarget(context.Context, *alerts.NotificationTargetRecord) error {
	s.writes++
	return nil
}
func (s *capStore) UpdateNotificationTarget(context.Context, *alerts.NotificationTargetRecord) error {
	s.writes++
	return nil
}

func TestRuleCapRPC(t *testing.T) {
	for _, plan := range []struct {
		name, tier              string
		managed, exempt, capped bool
	}{
		{"free", "free", true, false, true}, {"basic", "basic", true, false, false}, {"exempt", "free", true, true, false}, {"self hosted", "free", false, false, false},
	} {
		t.Run(plan.name, func(t *testing.T) {
			if enterprise.IsDev() && plan.managed {
				t.Skip("dev builds have no Cloud cap")
			}
			enterprise.SetManagedGateway(plan.managed)
			enterprise.SetPlanTierResolver(capResolver{tier: plan.tier, exempt: plan.exempt})
			t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
			for _, op := range []string{"create enabled", "create disabled", "enable", "already enabled", "disable", "edit disabled"} {
				t.Run(op, func(t *testing.T) {
					store := &capStore{rules: []*alerts.AlertRuleRecord{{ID: "existing", TenantID: "tenant", Enabled: true}, {ID: "disabled", TenantID: "tenant", Enabled: false}}}
					server := CreateServer(context.Background(), store, nil)
					ctx := signedIn("tenant")
					var err error
					on, off := true, false
					switch op {
					case "create enabled", "create disabled":
						_, err = server.CreateAlertRule(ctx, connect.NewRequest(&alertspb.CreateAlertRuleRequest{Name: "Errors", Metric: "error_rate", Enabled: op == "create enabled"}))
					default:
						msg := &alertspb.UpdateAlertRuleRequest{Id: "disabled"}
						switch op {
						case "enable":
							msg.Enabled = &on
						case "already enabled":
							msg.Id = "existing"
							msg.Enabled = &on
						case "disable":
							msg.Id = "existing"
							msg.Enabled = &off
						}
						_, err = server.UpdateAlertRule(ctx, connect.NewRequest(msg))
					}
					refused := plan.capped && (op == "create enabled" || op == "enable")
					if refused {
						if connect.CodeOf(err) != connect.CodeResourceExhausted || err.Error() != "resource_exhausted: Your plan includes 1 alert rule. Upgrade to Build for unlimited alert rules." || store.writes != 0 {
							t.Fatalf("err=%v writes=%d", err, store.writes)
						}
					} else if err != nil || store.writes != 1 {
						t.Fatalf("err=%v writes=%d", err, store.writes)
					}
				})
			}
		})
	}
}

func TestTargetTypeRPC(t *testing.T) {
	for _, plan := range []struct {
		name, tier              string
		managed, exempt, capped bool
	}{
		{"free", "free", true, false, true}, {"basic", "basic", true, false, false}, {"exempt", "free", true, true, false}, {"self hosted", "free", false, false, false},
	} {
		t.Run(plan.name, func(t *testing.T) {
			if enterprise.IsDev() && plan.managed {
				t.Skip("dev builds have no Cloud cap")
			}
			enterprise.SetManagedGateway(plan.managed)
			enterprise.SetPlanTierResolver(capResolver{tier: plan.tier, exempt: plan.exempt})
			t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
			for _, typ := range []alertspb.NotificationTargetType{alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL, alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_WEBHOOK, alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_CHANNEL} {
				for _, op := range []string{"create", "update", "edit existing"} {
					t.Run(op+"/"+typ.String(), func(t *testing.T) {
						store := &capStore{target: &alerts.NotificationTargetRecord{ID: "target", TenantID: "tenant", TargetType: targetTypeToString(typ)}}
						server := CreateServer(context.Background(), store, nil)
						ctx := signedIn("tenant")
						var err error
						if op == "create" {
							_, err = server.CreateNotificationTarget(ctx, connect.NewRequest(&alertspb.CreateNotificationTargetRequest{Name: "Operations", TargetType: typ}))
						} else {
							msg := &alertspb.UpdateNotificationTargetRequest{Id: "target"}
							if op == "update" {
								msg.TargetType = &typ
							}
							_, err = server.UpdateNotificationTarget(ctx, connect.NewRequest(msg))
						}
						refused := plan.capped && typ != alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL
						if refused {
							if connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.Is(err, alerts.ErrTargetTypeUnavailable) || store.writes != 0 {
								t.Fatalf("err=%v writes=%d", err, store.writes)
							}
						} else if err != nil || store.writes != 1 {
							t.Fatalf("err=%v writes=%d", err, store.writes)
						}
					})
				}
			}
		})
	}
}

func TestAlertPolicyLookupUnavailableRPC(t *testing.T) {
	if enterprise.IsDev() {
		t.Skip("dev builds have no Cloud cap")
	}
	enterprise.SetManagedGateway(true)
	enterprise.SetPlanTierResolver(capResolver{err: errors.New("offline")})
	t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
	server := CreateServer(context.Background(), &capStore{}, nil)
	_, err := server.CreateAlertRule(signedIn("tenant"), connect.NewRequest(&alertspb.CreateAlertRuleRequest{Enabled: true}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatal(err)
	}
	_, err = server.CreateNotificationTarget(signedIn("tenant"), connect.NewRequest(&alertspb.CreateNotificationTargetRequest{TargetType: alertspb.NotificationTargetType_NOTIFICATION_TARGET_TYPE_EMAIL}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatal(err)
	}
}
