package projects

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/jmoiron/sqlx"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type Issues struct {
	AsOf      time.Time `json:"as_of"`
	OpenCount int       `json:"open_count"`
}

type occurrence struct {
	Tenant    string    `json:"tenant"`
	Placement string    `json:"placement"`
	Signature string    `json:"signature"`
	LastSeen  time.Time `json:"seen" db:"seen"`
}

// Record only gateway-observed errors. SDK environment names, trace
// attributes supplied by a guest and release output are not proof of origin.
func (s *Store) recordOccurrences(ctx context.Context, events []occurrence) {
	if s == nil || s.IssueTracer == nil || len(events) == 0 {
		return
	}
	policy := make(map[string]bool)
	recorded := events[:0]
	for _, x := range events {
		if s.For(x.Tenant) == nil {
			continue
		}
		tenant := contextkeys.WithTenantID(ctx, x.Tenant)
		disabled, ok := policy[x.Tenant]
		if !ok {
			disabled = retention.Enabled(tenant)
			policy[x.Tenant] = disabled
		}
		if disabled {
			continue
		}
		// Use a root span with no request baggage or customer error text. For
		// public traffic, report one occurrence per class per flush.
		_, span := s.IssueTracer.Start(contextkeys.WithTenantID(context.Background(), x.Tenant), "hosting.error",
			trace.WithNewRoot(), trace.WithTimestamp(x.LastSeen), trace.WithAttributes(attribute.String("tenant.id", x.Tenant)))
		if span.IsRecording() && span.SpanContext().IsSampled() {
			span.SetStatus(codes.Error, x.Signature)
			x.Signature = issues.NormalizeSignature(x.Signature)
			recorded = append(recorded, x)
		}
		span.End(trace.WithTimestamp(x.LastSeen))
	}
	if len(recorded) == 0 {
		return
	}
	data, err := json.Marshal(recorded)
	if err == nil {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO hosting_issue_occurrences(tenant_id,placement_id,signature,last_seen)
 SELECT h.tenant_id,h.placement_id,x.signature,max(x.seen)
 FROM jsonb_to_recordset($1::jsonb) AS x(tenant text,placement uuid,signature text,seen timestamptz)
 JOIN hosting_placements h ON h.tenant_id=x.tenant AND h.placement_id=x.placement AND h.placed_at<=x.seen
 GROUP BY 1,2,3 ORDER BY 1,2,3
 ON CONFLICT (tenant_id,placement_id,signature) DO UPDATE
 SET last_seen=greatest(hosting_issue_occurrences.last_seen,EXCLUDED.last_seen)`, string(data))
	}
	if err != nil {
		slog.Warn("Hosting could not record issue attribution")
	}
}

// ReleaseFailed and HealthFailed are called only when the controller updated
// the matching release or target. A probe that overlaps a move is discarded.
func (s *Store) ReleaseFailed(ctx context.Context, tenant, label, release string, started time.Time) {
	s.controllerFailure(ctx, tenant, label, release, started, "release failed")
}
func (s *Store) HealthFailed(ctx context.Context, tenant, label, release string, started time.Time) {
	s.controllerFailure(ctx, tenant, label, release, started, "health check failed")
}
func (s *Store) controllerFailure(ctx context.Context, tenant, label, release string, started time.Time, kind string) {
	if s.For(tenant) == nil || s.IssueTracer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var placement string
	err := s.DB.GetContext(ctx, &placement, `SELECT h.placement_id`+appScope+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=$3
 WHERE h.tenant_id=$1 AND a.label=$2 AND h.placed_at<=$4`, tenant, label, release, started)
	if err != nil {
		return
	}
	resource := "app"
	if strings.HasPrefix(label, "worker-") {
		resource = "worker"
	}
	s.recordOccurrences(ctx, []occurrence{{Tenant: tenant, Placement: placement, Signature: "Hosting " + resource + " " + kind, LastSeen: time.Now().UTC()}})
}

func openIssues(ctx context.Context, q sqlx.QueryerContext, tenant string, env *Environment, asOf time.Time) *Issues {
	var rows []struct {
		Signature string
		Seen      time.Time
	}
	err := sqlx.SelectContext(ctx, q, &rows, `SELECT x.signature,max(x.last_seen) AS seen`+appScope+`
 JOIN hosting_issue_occurrences x ON x.tenant_id=h.tenant_id AND x.placement_id=h.placement_id
 WHERE h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3 AND x.last_seen>=h.placed_at
 AND x.last_seen>=$4 AND x.last_seen<=$5 GROUP BY x.signature`, tenant, env.Project.ID, env.ID, asOf.Add(-issues.Retention), asOf)
	if err != nil || len(rows) == 0 {
		return nil
	}
	latest := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		latest[r.Signature] = r.Seen
	}
	n, err := issues.CountAttributedOpen(ctx, q, tenant, latest)
	if err != nil {
		return nil
	}
	return &Issues{AsOf: asOf, OpenCount: n}
}
