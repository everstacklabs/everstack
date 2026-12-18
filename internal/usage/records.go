package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// BillingUsageRecord represents a normalized metering row used for tenant billing.
type BillingUsageRecord struct {
	IdempotencyKey string
	TenantID       string
	ResourceType   string
	ResourceID     string
	SourceType     string
	SourceRef      string
	MetricType     string
	Quantity       float64
	Unit           string
	CostUSD        float64
	Currency       string
	Status         string
	Metadata       map[string]interface{}
	PeriodStart    *time.Time
	PeriodEnd      *time.Time
}

// InsertBillingUsageRecord inserts a usage record idempotently.
func InsertBillingUsageRecord(ctx context.Context, db *sqlx.DB, rec BillingUsageRecord) error {
	if db == nil {
		return nil
	}
	return insertBillingUsageRecord(ctx, db, rec, replayAllowed)
}

// InsertBillingUsageRecordTx is the transactional form used when a
// domain-specific usage ledger row and the normalized billing outbox row must
// commit together.
func InsertBillingUsageRecordTx(ctx context.Context, tx *sqlx.Tx, rec BillingUsageRecord) error {
	if tx == nil {
		return nil
	}
	return insertBillingUsageRecord(ctx, tx, rec, replayAllowed)
}

// ProjectAgentTurnTx replaces the non-debit agent usage projection after
// the caller has locked its session and accepted a newer canonical turn.
// Other meters and source identities remain immutable on conflict.
func ProjectAgentTurnTx(ctx context.Context, tx *sqlx.Tx, rec BillingUsageRecord) error {
	if tx == nil || rec.ResourceType != "agent_session" || rec.SourceType != "agent.turn.completed" || rec.MetricType != "agent.tokens" || rec.TenantID == "" || rec.ResourceID == "" || rec.SourceRef == "" || rec.IdempotencyKey != "agent-turn:"+rec.SourceRef {
		return fmt.Errorf("invalid agent usage projection")
	}
	return insertBillingUsageRecord(ctx, tx, rec, replaceTurn)
}

// InsertNewRecordTx is used when the source row is already locked and a
// duplicate is an inconsistency. Do not advance a source checkpoint on a
// collision or a metadata encoding failure.
func InsertNewRecordTx(ctx context.Context, tx *sqlx.Tx, rec BillingUsageRecord) error {
	if tx == nil || strings.TrimSpace(rec.IdempotencyKey) == "" || strings.TrimSpace(rec.TenantID) == "" {
		return fmt.Errorf("missing transaction or usage identity")
	}
	return insertBillingUsageRecord(ctx, tx, rec, requireNew)
}

type recordPolicy uint8

const (
	replayAllowed recordPolicy = iota
	replaceTurn
	requireNew
)

func insertBillingUsageRecord(ctx context.Context, db sqlx.ExtContext, rec BillingUsageRecord, policy recordPolicy) error {
	key := strings.TrimSpace(rec.IdempotencyKey)
	if key == "" {
		return nil
	}

	tenantID := strings.TrimSpace(rec.TenantID)
	if tenantID == "" {
		tenantID = "default"
	}
	currency := strings.TrimSpace(rec.Currency)
	if currency == "" {
		currency = "USD"
	}
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = "recorded"
	}

	metadata := rec.Metadata
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		if policy != replayAllowed {
			return fmt.Errorf("marshal usage data: %w", err)
		}
		metadataJSON = []byte("{}")
	}

	var resourceID interface{}
	if strings.TrimSpace(rec.ResourceID) != "" {
		resourceID = rec.ResourceID
	}

	q := `
		INSERT INTO billing_usage_records (
			idempotency_key, tenant_id, resource_type, resource_id,
			source_type, source_ref, metric_type,
			quantity, unit, cost_usd, currency, status,
			metadata, period_start, period_end
		) VALUES (
			$1, $2, $3, $4,
			$5, $6, $7,
			$8, $9, $10, $11, $12,
			$13, $14, $15
		)
		ON CONFLICT (idempotency_key) `
	if policy == replaceTurn {
		q += `DO UPDATE SET quantity=EXCLUDED.quantity,cost_usd=EXCLUDED.cost_usd,
			metadata=EXCLUDED.metadata,period_start=EXCLUDED.period_start,period_end=EXCLUDED.period_end
			WHERE billing_usage_records.tenant_id=EXCLUDED.tenant_id
			  AND billing_usage_records.resource_type=EXCLUDED.resource_type
			  AND billing_usage_records.resource_id=EXCLUDED.resource_id
			  AND billing_usage_records.source_type=EXCLUDED.source_type
			  AND billing_usage_records.source_ref=EXCLUDED.source_ref
			  AND billing_usage_records.metric_type=EXCLUDED.metric_type`
	} else {
		q += "DO NOTHING"
	}

	result, err := db.ExecContext(ctx, q,
		key, tenantID, rec.ResourceType, resourceID,
		rec.SourceType, rec.SourceRef, rec.MetricType,
		rec.Quantity, rec.Unit, rec.CostUSD, currency, status,
		metadataJSON, rec.PeriodStart, rec.PeriodEnd,
	)
	if err == nil && policy != replayAllowed {
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return fmt.Errorf("conflicting usage identity")
		}
	}
	return err
}
