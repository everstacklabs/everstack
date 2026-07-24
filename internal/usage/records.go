package usage

import (
	"context"
	"encoding/json"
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
}

// InsertBillingUsageRecordTx is the transactional form used when a
// domain-specific usage ledger row and the normalized billing outbox row must
// commit together.
func InsertBillingUsageRecordTx(ctx context.Context, tx *sqlx.Tx, rec BillingUsageRecord) error {
	if tx == nil {
		return nil
	}
}
