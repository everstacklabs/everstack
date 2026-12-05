package alerts

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// checkEnabledWrite serializes admission on the tenant across gateway
// replicas. All three insertion/enabling paths use this same lock. Counts
// include muted rules and every category, including automatic built-ins.
func checkEnabledWrite(ctx context.Context, tx *sqlx.Tx, rule *AlertRuleRecord, update, clamp bool) error {
	if !rule.Enabled {
		return nil
	}
	e := entitlement(ctx, rule.TenantID)
	if e.err != nil {
		return e.err
	}
	if !e.applies || e.policy.Unlimited() {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "alert-rule-cap/"+rule.TenantID); err != nil {
		return err
	}
	if update {
		var enabled bool
		if err := tx.GetContext(ctx, &enabled, `SELECT enabled FROM alert_rules WHERE id = $1 AND tenant_id = $2`, rule.ID, rule.TenantID); err != nil {
			return err
		}
		if enabled {
			return nil
		}
	}
	var count int
	if err := tx.GetContext(ctx, &count, `SELECT count(*) FROM alert_rules WHERE tenant_id = $1 AND enabled`, rule.TenantID); err != nil {
		return err
	}
	if count >= e.policy.MaxEnabledRules {
		if clamp {
			rule.Enabled = false
			return nil
		}
		return &RuleCapError{Max: e.policy.MaxEnabledRules}
	}
	return nil
}
