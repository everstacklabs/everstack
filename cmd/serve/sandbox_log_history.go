package serve

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/billingidentity"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/jmoiron/sqlx"
)

// sandboxLogRetention is independent of usage-limit rollout. History needs a
// current retention window even for tiers where other usage limits are in shadow mode.
func sandboxLogRetention(managed bool, db *sqlx.DB, monitor enterprise.LicenseMonitor, cfg validator.SandboxLogHistoryConfig) loghistory.RetentionResolver {
	catalog, _ := plans.Embedded()
	return func(ctx context.Context, tenantID string) (int, bool) {
		tier := "free"
		var licensedDays int64
		switch {
		case managed:
			lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			org, err := billingidentity.ResolveActiveOrganization(lookup, db, tenantID)
			if err != nil {
				return 0, false
			}
			tier = org.Tier
		case enterprise.HasLicenseMonitor(monitor):
			state := monitor.GetLicenseState()
			if state == nil || (!state.Active && state.Status != "unlicensed" && state.Status != "degraded") {
				return 0, false
			}
			if state.Active {
				tier = state.Tier
				for _, limit := range state.UsageLimits {
					if limit.Type == enterprise.UsageTypeSandboxLogRetention {
						licensedDays = limit.Limit
						break
					}
				}
			}
		}
		tier = plans.CanonicalTier(tier)
		if tier == "enterprise" && cfg.EnterpriseRetentionDays > 0 {
			return cfg.EnterpriseRetentionDays, true
		}
		if licensedDays > 0 {
			return int(licensedDays), true
		}
		days, ok := catalog.GetPlanLimits(tier).GetUsageLimit(string(enterprise.UsageTypeSandboxLogRetention))
		return int(days), ok && days > 0
	}
}

func sandboxLogHistoryStore(ctx context.Context, conn driver.Conn) *loghistory.ClickHouseStore {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	store := loghistory.NewClickHouseStore(conn)
	ready, err := store.SchemaReady(probe)
	if err != nil {
		// Avoid raw driver messages, which can contain connection details.
		reason := fmt.Sprintf("%T", err)
		switch {
		case probe.Err() != nil:
			reason = probe.Err().Error()
		case loghistory.ClickHouseErrorCode(err) != 0:
			reason = fmt.Sprintf("ClickHouse exception %d", loghistory.ClickHouseErrorCode(err))
		}
		logger.WithFields("error", reason).Warn("sandbox log history disabled: could not check sandbox_logs in ClickHouse")
		return nil
	}
	if !ready {
		logger.Warn("sandbox log history disabled: apply the sandbox_logs ClickHouse migration before starting the gateway")
		return nil
	}
	return store
}

func registerSandboxLogHistoryMetrics(recorder *loghistory.Recorder) {
	collector := recorder.MetricsCollector()
	if err := prometheus.Register(collector); err != nil {
		logger.WithFields("error_type", fmt.Sprintf("%T", err)).Warn("could not register sandbox log history recorder metrics")
		return
	}
	go func() {
		<-recorder.Done()
		prometheus.Unregister(collector)
	}()
}
