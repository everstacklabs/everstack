package alerts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

// ─── Record Types ────────────────────────────────────────────────────

type AlertRuleRecord struct {
	ID              string         `db:"id"`
	TenantID        string         `db:"tenant_id"`
	Name            string         `db:"name"`
	Description     string         `db:"description"`
	Category        string         `db:"category"`
	Severity        string         `db:"severity"`
	BuiltinKey      sql.NullString `db:"builtin_key"`
	Metric          string         `db:"metric"`
	Operator        string         `db:"operator"`
	Threshold       float64        `db:"threshold"`
	DurationSeconds int32          `db:"duration_seconds"`
	Filters         []byte         `db:"filters"`
	Enabled         bool           `db:"enabled"`
	MutedUntil      sql.NullTime   `db:"muted_until"`
	CreatedAt       time.Time      `db:"created_at"`
	UpdatedAt       time.Time      `db:"updated_at"`
}

type NotificationTargetRecord struct {
	DestinationCiphertext sql.NullString `db:"destination_ciphertext" json:"-"`
	ID                    string         `db:"id"`
	TenantID              string         `db:"tenant_id"`
	Name                  string         `db:"name"`
	TargetType            string         `db:"target_type"`
	ChannelConfigID       sql.NullString `db:"channel_config_id"`
	PlatformChannelRef    sql.NullString `db:"platform_channel_ref"`
	WebhookURL            sql.NullString `db:"webhook_url"`
	WebhookHeaders        []byte         `db:"webhook_headers"`
	EmailAddresses        pq.StringArray `db:"email_addresses"`
	MinSeverity           string         `db:"min_severity"`
	Enabled               bool           `db:"enabled"`
	CreatedAt             time.Time      `db:"created_at"`
	UpdatedAt             time.Time      `db:"updated_at"`
}

type AlertEventRecord struct {
	ID                string         `db:"id"`
	TenantID          string         `db:"tenant_id"`
	AlertRuleID       string         `db:"alert_rule_id"`
	Status            string         `db:"status"`
	MetricValue       float64        `db:"metric_value"`
	Threshold         float64        `db:"threshold"`
	FiredAt           time.Time      `db:"fired_at"`
	AcknowledgedAt    sql.NullTime   `db:"acknowledged_at"`
	AcknowledgedBy    sql.NullString `db:"acknowledged_by"`
	ResolvedAt        sql.NullTime   `db:"resolved_at"`
	LastNotifiedAt    sql.NullTime   `db:"last_notified_at"`
	NotificationCount int32          `db:"notification_count"`
	CreatedAt         time.Time      `db:"created_at"`
	UpdatedAt         time.Time      `db:"updated_at"`
	// Subject is what the event is about within its rule: "" for a metric
	// rule (one active event per rule), or an episode key for event-driven
	// rules (see IssueSubject and EvalRunSubject). At most one active event
	// per rule and subject, and one event ever per keyed subject.
	Subject string `db:"subject"`
	// DeliveryAttempts counts notification attempts for an issue alert
	// event (the first send and the loop's retries).
	DeliveryAttempts int32 `db:"delivery_attempts"`
}

// AlertRuleWithTargets is the rule record plus its linked target IDs.
type AlertRuleWithTargets struct {
	AlertRuleRecord
	TargetIDs []string
}

// AlertEventWithRule is the event record plus rule metadata for display.
type AlertEventWithRule struct {
	AlertEventRecord
	AlertRuleName string `db:"alert_rule_name"`
	Severity      string `db:"rule_severity"`
}

// AlertsSummary provides aggregate counts.
type AlertsSummary struct {
	FiringCount       int32 `db:"firing_count"`
	AcknowledgedCount int32 `db:"acknowledged_count"`
	TotalRules        int32 `db:"total_rules"`
	EnabledRules      int32 `db:"enabled_rules"`
}

// ─── Store Interface ─────────────────────────────────────────────────

// ErrForeignTarget means a rule was linked to a target that does not exist
// in the rule's tenant.
var ErrForeignTarget = errors.New("alerts: notification target not found in this workspace")

type AlertStore interface {
	// AlertRule CRUD
	CreateAlertRule(ctx context.Context, rule *AlertRuleRecord, targetIDs ...string) error
	GetAlertRule(ctx context.Context, id, tenantID string) (*AlertRuleRecord, error)
	UpdateAlertRule(ctx context.Context, rule *AlertRuleRecord, targetIDs ...string) error
	DeleteAlertRule(ctx context.Context, id, tenantID string) error
	ListAlertRules(ctx context.Context, tenantID string, category *string, enabled *bool, limit, offset int32) ([]*AlertRuleRecord, int32, error)
	GetAlertRuleByBuiltinKey(ctx context.Context, tenantID, builtinKey string) (*AlertRuleRecord, error)
	// CreateBuiltinRuleIfMissing inserts a built-in rule unless the tenant
	// already has one with its builtin key; concurrent calls insert once.
	CreateBuiltinRuleIfMissing(ctx context.Context, rule *AlertRuleRecord) (created bool, err error)
	// ListEnabledRulesByMetricPrefix lists a tenant's enabled, unmuted rules
	// whose metric starts with prefix.
	ListEnabledRulesByMetricPrefix(ctx context.Context, tenantID, prefix string) ([]*AlertRuleRecord, error)

	// Rule-Target associations
	GetRuleTargetIDs(ctx context.Context, ruleID string) ([]string, error)

	// NotificationTarget CRUD
	CreateNotificationTarget(ctx context.Context, target *NotificationTargetRecord) error
	GetNotificationTarget(ctx context.Context, id, tenantID string) (*NotificationTargetRecord, error)
	UpdateNotificationTarget(ctx context.Context, target *NotificationTargetRecord) error
	DeleteNotificationTarget(ctx context.Context, id, tenantID string) error
	ListNotificationTargets(ctx context.Context, tenantID string, targetType *string, limit, offset int32) ([]*NotificationTargetRecord, int32, error)

	// AlertEvent operations
	CreateAlertEvent(ctx context.Context, event *AlertEventRecord) error
	// ClaimAlertEvent inserts the event unless the rule already has an
	// active event for its subject, or the keyed subject was ever claimed.
	// Only the caller whose insert won (claimed true) notifies.
	ClaimAlertEvent(ctx context.Context, event *AlertEventRecord) (claimed bool, err error)
	// GetActiveEventForRule returns a metric rule's active event (subject
	// ""). Event-driven subjects are never returned.
	GetActiveEventForRule(ctx context.Context, ruleID string) (*AlertEventRecord, error)
	UpdateAlertEvent(ctx context.Context, event *AlertEventRecord) error
	// AcknowledgeEvent and ResolveEvent change a tenant's event only from a
	// state that allows it; false means it was not changed.
	AcknowledgeEvent(ctx context.Context, id, tenantID, by string) (bool, error)
	ResolveEvent(ctx context.Context, id, tenantID string) (bool, error)
	// RetryDeliverySoon lets a metric event whose notification reached no
	// target be retried after retryAfter rather than the renotify interval.
	RetryDeliverySoon(ctx context.Context, eventID string, interval, retryAfter time.Duration) error
	// ClaimRenotify stamps last_notified_at on a firing event when the last
	// notification is at least interval old; only the winner renotifies.
	ClaimRenotify(ctx context.Context, eventID string, interval time.Duration) (claimed bool, err error)
	// ResolveActiveEvent resolves a metric rule's active event (subject "");
	// only the caller that resolved it sends the resolution.
	ResolveActiveEvent(ctx context.Context, eventID, tenantID string) (resolved bool, err error)
	// RecordDelivery adds delivered notifications to an event.
	RecordDelivery(ctx context.Context, eventID string, delivered int, metricValue float64) error
	ListAlertEvents(ctx context.Context, tenantID string, ruleID *string, status *string, limit, offset int32) ([]*AlertEventWithRule, int32, error)
	// GetAlertEvent returns one of a tenant's events, or nil.
	GetAlertEvent(ctx context.Context, id, tenantID string) (*AlertEventWithRule, error)

	// Targets for a rule (for notifier)
	GetTargetsForRule(ctx context.Context, ruleID, tenantID string) ([]*NotificationTargetRecord, error)

	// Summary
	GetAlertsSummary(ctx context.Context, tenantID string) (*AlertsSummary, error)

	// For evaluator: list enabled rules across all tenants
	ListAllEnabledRules(ctx context.Context) ([]*AlertRuleRecord, error)
}
