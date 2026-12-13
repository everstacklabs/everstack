package eval_runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// AlertRegressionNotifier bridges regression detection to the alert system.
type AlertRegressionNotifier struct {
	store    alerts.AlertStore
	notifier *alerts.NotificationRouter
	// gate skips tenants without the alerts feature; nil notifies all.
	gate alerts.TenantGate
}

// SetGate applies the alerts feature check per tenant, the one the alerts
// RPCs use, so a workspace that cannot manage its alerts is not sent them.
func (n *AlertRegressionNotifier) SetGate(gate alerts.TenantGate) { n.gate = gate }

// NewAlertRegressionNotifier creates a notifier that fires alert events on regressions.
func NewAlertRegressionNotifier(store alerts.AlertStore, notifier *alerts.NotificationRouter) *AlertRegressionNotifier {
	return &AlertRegressionNotifier{store: store, notifier: notifier}
}

func (n *AlertRegressionNotifier) NotifyRegression(ctx context.Context, tenantID, runID string, result *RegressionResult) {
	if n.gate != nil {
		ok, err := n.gate(ctx, tenantID)
		if err != nil {
			logger.WithError(err).Warn("regression notifier: feature check failed; not notifying")
			return
		}
		if !ok {
			return
		}
	}
	// Find the builtin regression rule for this tenant
	rule, err := n.store.GetAlertRuleByBuiltinKey(ctx, tenantID, "eval_regression")
	if err != nil {
		logger.WithError(err).Warn("regression notifier: failed to find builtin rule")
		return
	}
	if rule == nil || !rule.Enabled {
		return
	}

	// Count regressed scores as metric value
	regressedCount := 0
	var details []string
	for _, s := range result.Scores {
		if s.Regressed {
			regressedCount++
			details = append(details, fmt.Sprintf("%s: %.2f → %.2f (%.1f%% drop)",
				s.ScoreName, s.BaselineAvg, s.CurrentAvg, s.DeltaPercent*-100))
		}
	}

	if len(details) == 0 && result.Rationale != "" {
		details = append(details, result.Rationale)
	}

	// Claim the event first, keyed by the run, so a run that reports its
	// regression twice (a retry, a second replica) notifies once.
	event := &alerts.AlertEventRecord{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		AlertRuleID: rule.ID,
		Status:      "firing",
		MetricValue: float64(regressedCount),
		Threshold:   rule.Threshold,
		FiredAt:     time.Now(),
		Subject:     alerts.EvalRunSubject(runID),
	}
	event.LastNotifiedAt.Time, event.LastNotifiedAt.Valid = event.FiredAt, true
	claimed, err := n.store.ClaimAlertEvent(ctx, event)
	if err != nil {
		logger.WithError(err).Warn("regression notifier: failed to create alert event")
		return
	}
	if !claimed {
		return
	}

	fields := make([]alerts.DetailField, 0, len(details)+1)
	fields = append(fields, alerts.DetailField{Name: "Regressed scores", Value: fmt.Sprint(regressedCount)})
	for _, d := range details {
		fields = append(fields, alerts.DetailField{Name: "Score", Value: d})
	}
	delivered := n.notifier.NotifyDetails(ctx, rule, alerts.Details{
		EventID:  event.ID,
		Headline: "Eval scores regressed",
		Subject:  "Run " + runID + " against baseline " + result.BaselineRunID,
		Fields:   fields,
		Data: map[string]any{
			"kind":             "eval_regression",
			"run_id":           runID,
			"baseline_run_id":  result.BaselineRunID,
			"regressed_scores": details,
		},
	})
	if err := n.store.RecordDelivery(ctx, event.ID, delivered, float64(regressedCount)); err != nil {
		logger.WithError(err).Warn("regression notifier: failed to record delivery")
	}

	logger.WithFields(
		"run_id", runID,
		"baseline_run_id", result.BaselineRunID,
		"regressed_scores", strings.Join(details, "; "),
		"delivered", delivered,
	).Warn("regression alert fired")
}
