package issues

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/lib/secretlog"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// The first-seen registry (issue_groups) holds one row per issue
// fingerprint per tenant. The issues loop (internal/issues/issuealerts)
// fills it with INSERT ... ON CONFLICT DO NOTHING RETURNING, so a
// fingerprint is new exactly once however many loops run. It also keeps
// first seen past the trace store's retention, which the list reads.

// GroupSeen is one issue group as a scan of the trace store saw it.
type GroupSeen struct {
	Fingerprint string
	Title       string
	Signature   string
	Provider    string
	Model       string
	// Count is the events in [curFrom, to); PreviousCount those in
	// [scanFrom, curFrom).
	Count         int64
	PreviousCount int64
	// FirstSeen and LastSeen span the whole scan.
	FirstSeen time.Time
	LastSeen  time.Time
}

// MaxScanGroups caps how many groups one loop scan returns, the busiest
// first. Registry scans use it as a batch size and visit every group.
const MaxScanGroups = 5000

// MaxSeedGroups caps a registry seed over the retention.
const MaxSeedGroups = 50000

// ScanGroups aggregates a tenant's error events over [scanFrom, to) by
// fingerprint, splitting the count at curFrom. dedupe applies the
// propagation rule of the list (see issueSource); a seed over the whole
// retention skips it, like the list's first-seen lookback, because it is
// the expensive part of a long scan and an extra registry row for a
// propagating parent is harmless.
func (s *CHStore) ScanGroups(ctx context.Context, tenantID string, scanFrom, curFrom, to time.Time, dedupe bool, limit int) ([]GroupSeen, error) {
	if limit <= 0 {
		limit = MaxScanGroups
	}
	var out []GroupSeen
	err := s.visitGroups(ctx, tenantID, scanFrom, curFrom, to, dedupe, limit, limit, func(batch []GroupSeen) error {
		out = append(out, batch...)
		return nil
	})
	return out, err
}

// VisitRegistryGroups streams the complete window in bounded batches. Only
// a complete visit may advance the registry cursor. A SQL LIMIT here would
// silently mark fingerprints outside the busiest batch as seen.
func (s *CHStore) VisitRegistryGroups(ctx context.Context, tenantID string, from, to time.Time, dedupe bool, batchSize int, visit func([]GroupSeen) error) error {
	return s.visitGroups(ctx, tenantID, from, from, to, dedupe, 0, batchSize, visit)
}

func (s *CHStore) visitGroups(ctx context.Context, tenantID string, scanFrom, curFrom, to time.Time, dedupe bool, limit, batchSize int, visit func([]GroupSeen) error) error {
	if tenantID == "" {
		return errNoTenant
	}
	if batchSize < 1 {
		return fmt.Errorf("issues: positive batch size required")
	}
	src, args := issueSourceOpts(tenantID, scanFrom, to, sourceOpts{dedupe: dedupe})
	q := fmt.Sprintf(`
		SELECT fp, any(msg), any(sig), anyIf(prov, prov != ''), anyIf(mdl, mdl != ''),
			toInt64(countIf(cur)), toInt64(countIf(NOT cur)), min(Timestamp), max(Timestamp)
		FROM (
			SELECT Timestamp, %s AS fp, %s AS msg, %s AS sig, %s AS prov, %s AS mdl,
				Timestamp >= %s AS cur
			FROM %s
		)
		GROUP BY fp
		ORDER BY count() DESC, fp`,
		chFingerprint, chErrorMessage, chSignature, chProvider, chModel, chNanos(curFrom), src)
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.conn.Query(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("issues scan query: %w", err)
	}
	defer rows.Close()
	var out []GroupSeen
	for rows.Next() {
		var g GroupSeen
		if err := rows.Scan(&g.Fingerprint, &g.Title, &g.Signature, &g.Provider, &g.Model,
			&g.Count, &g.PreviousCount, &g.FirstSeen, &g.LastSeen); err != nil {
			return fmt.Errorf("issues scan: %w", err)
		}
		out = append(out, g)
		if len(out) == batchSize {
			if err := visit(out); err != nil {
				return err
			}
			out = out[:0]
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(out) > 0 {
		return visit(out)
	}
	return nil
}

// TenantsWithErrors lists the tenants with error events in [from, to), read
// across tenants so the loop only works on tenants with something to do.
// A span belongs to its span attribute tenant, else to its resource
// attribute tenant only when the span has none: the same bridge rule as the
// tenant-scoped reads, so the tenants found here are exactly those whose
// scoped read sees the span. Spans with neither belong to nobody and are
// skipped; nothing reads them through an empty tenant.
func (s *CHStore) TenantsWithErrors(ctx context.Context, from, to time.Time) ([]string, error) {
	q := `
		SELECT DISTINCT t FROM (
			SELECT if(SpanAttributes['tenant.id'] != '', SpanAttributes['tenant.id'], ResourceAttributes['tenant.id']) AS t
			FROM otel_traces
			WHERE ` + errorStatusClause + ` AND Timestamp >= ? AND Timestamp < ?
			UNION ALL
			SELECT TenantId AS t
			FROM otel_custom_observations
			WHERE Level = 'ERROR' AND StartTime >= ? AND StartTime < ?
		)
		WHERE t != ''
		ORDER BY t`
	rows, err := s.conn.Query(ctx, q, from, to, from, to)
	if err != nil {
		return nil, fmt.Errorf("issues tenants query: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// maxRegistryText caps the title and signature kept in the registry.
const maxRegistryText = 300

// registryText prepares a title or signature for the registry: credentials
// scrubbed, at most maxRegistryText characters.
func registryText(s string) string {
	s = secretlog.ScrubCredentials(strings.ToValidUTF8(s, ""))
	if utf8.RuneCountInString(s) > maxRegistryText {
		s = string([]rune(s)[:maxRegistryText])
	}
	return s
}

// registryArrays splits groups into the parallel arrays the bulk insert
// unnests. Timestamps travel as text so the driver needs no timestamp
// array support.
func registryArrays(groups []GroupSeen) (fps, firsts, titles, sigs []string) {
	for _, g := range groups {
		fps = append(fps, g.Fingerprint)
		firsts = append(firsts, g.FirstSeen.UTC().Format(time.RFC3339Nano))
		titles = append(titles, registryText(g.Title))
		sigs = append(sigs, registryText(g.Signature))
	}
	return
}

const registryInsert = `
	INSERT INTO issue_groups (tenant_id, fingerprint, first_seen, title, signature)
	SELECT $1, u.fp, u.fs::timestamptz, u.title, u.sig
	FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) AS u(fp, fs, title, sig)`

// RegisterGroups inserts groups the registry does not hold yet and returns
// their fingerprints: the groups that are new. Run it in the transaction
// that claims their alert events, so a crash leaves neither.
func RegisterGroups(ctx context.Context, q sqlx.QueryerContext, tenantID string, groups []GroupSeen) ([]string, error) {
	if tenantID == "" {
		return nil, errNoTenant
	}
	groups = mergeGroups(groups)
	if len(groups) == 0 {
		return nil, nil
	}
	fps, firsts, titles, sigs := registryArrays(groups)
	var out []string
	err := sqlx.SelectContext(ctx, q, &out, registryInsert+`
		ON CONFLICT (tenant_id, fingerprint) DO NOTHING
		RETURNING fingerprint`,
		tenantID, pq.Array(fps), pq.Array(firsts), pq.Array(titles), pq.Array(sigs))
	return out, err
}

// AdvanceRegistry records that the registry is complete for a tenant up to
// scannedTo.
func AdvanceRegistry(ctx context.Context, e sqlx.ExecerContext, tenantID string, scannedTo time.Time) error {
	_, err := e.ExecContext(ctx, `
		INSERT INTO issue_registry_tenants (tenant_id, scanned_to) VALUES ($1, $2)
		ON CONFLICT (tenant_id) DO UPDATE SET
			scanned_to = GREATEST(issue_registry_tenants.scanned_to, EXCLUDED.scanned_to)`,
		tenantID, scannedTo.UTC())
	return err
}

// RegistryScannedTo returns how far the registry is complete for a tenant,
// or nil when it was never seeded.
func (s *PGStore) RegistryScannedTo(ctx context.Context, tenantID string) (*time.Time, error) {
	var t time.Time
	err := s.db.GetContext(ctx, &t, `SELECT scanned_to FROM issue_registry_tenants WHERE tenant_id = $1`, tenantID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// SeedRegistryBatch records historical groups in the caller's scan transaction.
func SeedRegistryBatch(ctx context.Context, tx *sqlx.Tx, tenantID string, groups []GroupSeen) error {
	if tenantID == "" {
		return errNoTenant
	}
	groups = mergeGroups(groups)
	if len(groups) > 0 {
		fps, firsts, titles, sigs := registryArrays(groups)
		if _, err := tx.ExecContext(ctx, registryInsert+`
			ON CONFLICT (tenant_id, fingerprint) DO UPDATE SET
				first_seen = LEAST(issue_groups.first_seen, EXCLUDED.first_seen)`,
			tenantID, pq.Array(fps), pq.Array(firsts), pq.Array(titles), pq.Array(sigs)); err != nil {
			return err
		}
	}
	return nil
}

// mergeGroups keeps one group per fingerprint, with the earliest first
// seen: one insert may not touch a row twice.
func mergeGroups(groups []GroupSeen) []GroupSeen {
	idx := make(map[string]int, len(groups))
	out := make([]GroupSeen, 0, len(groups))
	for _, g := range groups {
		if i, ok := idx[g.Fingerprint]; ok {
			if g.FirstSeen.Before(out[i].FirstSeen) {
				out[i].FirstSeen = g.FirstSeen
			}
			continue
		}
		idx[g.Fingerprint] = len(out)
		out = append(out, g)
	}
	return out
}

// RegistryFirstSeen returns the registry's first seen for fingerprints it
// holds.
func (s *PGStore) RegistryFirstSeen(ctx context.Context, tenantID string, fingerprints []string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	if len(fingerprints) == 0 || tenantID == "" {
		return out, nil
	}
	var rows []struct {
		Fingerprint string    `db:"fingerprint"`
		FirstSeen   time.Time `db:"first_seen"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT fingerprint, first_seen FROM issue_groups
		WHERE tenant_id = $1 AND fingerprint = ANY($2)`, tenantID, pq.Array(fingerprints)); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Fingerprint] = r.FirstSeen
	}
	return out, nil
}

// MarkFirstNotified records that an issue.new alert went out for a group.
func (s *PGStore) MarkFirstNotified(ctx context.Context, tenantID, fingerprint string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE issue_groups SET first_notified_at = COALESCE(first_notified_at, NOW())
		WHERE tenant_id = $1 AND fingerprint = $2`, tenantID, fingerprint)
	return err
}

// applyRegistryFirstSeen moves each aggregate's first seen back to the
// registry's when the registry remembers an earlier one (an occurrence that
// has since aged out of the trace store). The registry never moves it
// forward: when it has no row, the trace store's lookback stands.
func applyRegistryFirstSeen(aggs []IssueAgg, reg map[string]time.Time) {
	for i := range aggs {
		if t, ok := reg[aggs[i].Fingerprint]; ok && !t.IsZero() &&
			(aggs[i].FirstSeen.IsZero() || t.Before(aggs[i].FirstSeen)) {
			aggs[i].FirstSeen = t
		}
	}
}

// registryFirstSeen overlays the registry onto aggregates read over both
// sources. SDK-only reads are left alone: the registry covers every source,
// so its first seen could predate the first SDK-captured event.
func (s *Service) registryFirstSeen(ctx context.Context, tenantID string, aggs []IssueAgg, sdkOnly bool) {
	if sdkOnly || len(aggs) == 0 || s.pg == nil || s.pg.db == nil {
		return
	}
	fps := make([]string, 0, len(aggs))
	for _, a := range aggs {
		fps = append(fps, a.Fingerprint)
	}
	reg, err := s.pg.RegistryFirstSeen(ctx, tenantID, fps)
	if err != nil {
		// The trace store's lookback still answers.
		return
	}
	applyRegistryFirstSeen(aggs, reg)
}
