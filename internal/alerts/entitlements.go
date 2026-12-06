package alerts

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/pkg/plans"
)

// RuleCapError means enabling another rule would exceed the plan's cap.
type RuleCapError struct{ Max int }

func (e *RuleCapError) Error() string {
	noun := "rules"
	if e.Max == 1 {
		noun = "rule"
	}
	return fmt.Sprintf("Your plan includes %d alert %s. Upgrade to Build for unlimited alert rules.", e.Max, noun)
}

var ErrTargetTypeUnavailable = errors.New("This destination requires the Build plan. Starter includes email, Slack, Discord and Google Chat.")

type entitlementKey struct{}
type tenantEntitlement struct {
	policy      plans.AlertEntitlements
	applies     bool
	err         error
	effective   map[string]bool
	rulesLoaded bool
	rulesErr    error
}
type entitlementPass struct {
	mu      sync.Mutex
	tenants map[string]*tenantEntitlement
}

// WithEntitlementPass caches plan lookups and effective rule selection for one
// evaluation pass. A new pass always rechecks the current plan.
func WithEntitlementPass(ctx context.Context) context.Context {
	if _, ok := ctx.Value(entitlementKey{}).(*entitlementPass); ok {
		return ctx
	}
	return context.WithValue(ctx, entitlementKey{}, &entitlementPass{tenants: make(map[string]*tenantEntitlement)})
}

func entitlement(ctx context.Context, tenantID string) *tenantEntitlement {
	p, _ := ctx.Value(entitlementKey{}).(*entitlementPass)
	if p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		if e, ok := p.tenants[tenantID]; ok {
			return e
		}
	}
	policy, applies, err := enterprise.ManagedAlertEntitlementsForTenant(ctx, tenantID)
	e := &tenantEntitlement{policy: policy, applies: applies, err: err}
	if p != nil {
		p.tenants[tenantID] = e
	}
	return e
}

// RuleLister includes all enabled rules, including muted and built-in rules.
type RuleLister interface {
	ListAlertRules(context.Context, string, *string, *bool, int32, int32) ([]*AlertRuleRecord, int32, error)
}

// CheckRuleCapacity is used before enabling a rule. The PostgreSQL store
// repeats the check under a transaction lock to serialize concurrent writes.
func CheckRuleCapacity(ctx context.Context, store RuleLister, tenantID string) error {
	e := entitlement(ctx, tenantID)
	if e.err != nil {
		return e.err
	}
	if !e.applies || e.policy.Unlimited() {
		return nil
	}
	enabled := true
	_, count, err := store.ListAlertRules(ctx, tenantID, nil, &enabled, 1, 0)
	if err != nil {
		return err
	}
	if int(count) >= e.policy.MaxEnabledRules {
		return &RuleCapError{Max: e.policy.MaxEnabledRules}
	}
	return nil
}

// CheckTargetType checks the same target policy at save time and delivery time.
func CheckTargetType(ctx context.Context, tenantID, targetType string) error {
	e := entitlement(ctx, tenantID)
	if e.err != nil {
		return e.err
	}
	if e.applies && !e.policy.AllowsTargetType(targetType) {
		return ErrTargetTypeUnavailable
	}
	return nil
}

// RuleEffective selects the first N enabled rules by creation time and ID,
// across every metric and category. Muting a rule does not free a plan slot.
func RuleEffective(ctx context.Context, store RuleLister, rule *AlertRuleRecord) (bool, error) {
	e := entitlement(ctx, rule.TenantID)
	if e.err != nil {
		return false, e.err
	}
	if !e.applies || e.policy.Unlimited() {
		return true, nil
	}
	p, _ := ctx.Value(entitlementKey{}).(*entitlementPass)
	if p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
	}
	if !e.rulesLoaded {
		enabled := true
		rules, _, err := store.ListAlertRules(ctx, rule.TenantID, nil, &enabled, 1<<31-1, 0)
		e.rulesLoaded, e.rulesErr = true, err
		sort.Slice(rules, func(i, j int) bool {
			if rules[i].CreatedAt.Equal(rules[j].CreatedAt) {
				return rules[i].ID < rules[j].ID
			}
			return rules[i].CreatedAt.Before(rules[j].CreatedAt)
		})
		e.effective = make(map[string]bool)
		for _, r := range rules {
			if r.TenantID != rule.TenantID || !r.Enabled {
				continue
			}
			if len(e.effective) >= e.policy.MaxEnabledRules {
				break
			}
			e.effective[r.ID] = true
		}
	}
	return e.effective[rule.ID], e.rulesErr
}
