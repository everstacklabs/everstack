// Package backfill repairs historical workflow logs using independently checked
// span and Postgres ownership. No tenant reader uses this administrative package.
package backfill

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

var jobMutex sync.Mutex
var ErrBusy = errors.New("telemetry backfill or an otel_logs mutation is already running")
var runPattern = regexp.MustCompile(`^bf_[a-f0-9]{32}$`)

func NewRunID() string          { return "bf_" + strings.ReplaceAll(uuid.NewString(), "-", "") }
func ValidRunID(id string) bool { return runPattern.MatchString(id) }

type Counts struct {
	TenantID     string `json:"tenant_id"`
	Eligible     uint64 `json:"eligible"`
	NoRunSpan    uint64 `json:"no_run_span"`
	Collision    uint64 `json:"collision"`
	PostgresVeto uint64 `json:"postgres_veto"`
	MultiTrace   uint64 `json:"multi_trace"`
	Changed      uint64 `json:"changed"`
}
type Result struct {
	RunID   string   `json:"run_id"`
	Tenants []Counts `json:"tenants"`
}
type postgres interface {
	SelectContext(context.Context, interface{}, string, ...interface{}) error
}
type Service struct {
	ch       clickhouse.Conn
	pg       postgres
	database string
}

func New(ch clickhouse.Conn, pg *sqlx.DB) *Service {
	s := &Service{ch: ch, database: "everstack"}
	if pg != nil {
		s.pg = pg
	}
	return s
}
func (s *Service) configured() error {
	if s == nil || s.ch == nil || s.pg == nil {
		return errors.New("backfill requires gateway ClickHouse and Postgres")
	}
	return nil
}

type candidate struct {
	tenant, execution, trace, correlation, spanReason string
	logs                                              uint64
}

func (s *Service) candidates(ctx context.Context) ([]candidate, error) {
	rows, err := s.ch.Query(ctx, candidatesSQL(s.database))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.tenant, &c.execution, &c.logs, &c.trace, &c.correlation, &c.spanReason); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// vetoes queries the gateway's existing workflow store in batches. Missing rows
// do not veto. Any error aborts the entire job before any mutation starts.
func (s *Service) vetoes(ctx context.Context, candidates []candidate) (map[string]string, error) {
	ids := make([]string, 0, len(candidates))
	seen := map[string]bool{}
	for _, c := range candidates {
		if c.execution != "" && !seen[c.execution] {
			ids = append(ids, c.execution)
			seen[c.execution] = true
		}
	}
	owners := map[string]string{}
	for start := 0; start < len(ids); start += 500 {
		end := start + 500
		if end > len(ids) {
			end = len(ids)
		}
		query, args, err := sqlx.In(`SELECT id, COALESCE(tenant_id, '') AS tenant_id FROM everstack.workflow_executions WHERE id IN (?)`, ids[start:end])
		if err != nil {
			return nil, err
		}
		var rows []struct {
			ID       string `db:"id"`
			TenantID string `db:"tenant_id"`
		}
		if err := s.pg.SelectContext(ctx, &rows, sqlx.Rebind(sqlx.DOLLAR, query), args...); err != nil {
			return nil, err
		}
		for _, row := range rows {
			owners[row.ID] = row.TenantID
		}
	}
	return owners, nil
}
func classify(c candidate, owners map[string]string) string {
	if c.spanReason != "eligible" {
		return c.spanReason
	}
	if owner, exists := owners[c.execution]; exists && owner != c.tenant {
		return "postgres_veto"
	}
	return "eligible"
}
func (s *Service) plan(ctx context.Context) (*Result, map[string][]candidate, error) {
	if err := s.configured(); err != nil {
		return nil, nil, err
	}
	candidates, err := s.candidates(ctx)
	if err != nil {
		return nil, nil, err
	}
	owners, err := s.vetoes(ctx, candidates)
	if err != nil {
		return nil, nil, err
	}
	counts := map[string]*Counts{}
	mapping := map[string][]candidate{}
	for _, c := range candidates {
		count := counts[c.tenant]
		if count == nil {
			count = &Counts{TenantID: c.tenant}
			counts[c.tenant] = count
		}
		switch classify(c, owners) {
		case "no_run_span":
			count.NoRunSpan += c.logs
		case "collision":
			count.Collision += c.logs
		case "multi_trace":
			count.MultiTrace += c.logs
		case "postgres_veto":
			count.PostgresVeto += c.logs
		case "eligible":
			count.Eligible += c.logs
			mapping[c.tenant] = append(mapping[c.tenant], c)
		}
	}
	result := &Result{}
	for _, count := range counts {
		result.Tenants = append(result.Tenants, *count)
	}
	sort.Slice(result.Tenants, func(i, j int) bool { return result.Tenants[i].TenantID < result.Tenants[j].TenantID })
	return result, mapping, nil
}
func (s *Service) Preview(ctx context.Context) (*Result, error) {
	result, _, err := s.plan(ctx)
	return result, err
}
func (s *Service) lock(ctx context.Context) (func(), error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	if !jobMutex.TryLock() {
		return nil, ErrBusy
	}
	var count uint64
	err := s.ch.QueryRow(ctx, `SELECT count() FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND is_done = 0`, s.database).Scan(&count)
	if err != nil || count != 0 {
		jobMutex.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, ErrBusy
	}
	return jobMutex.Unlock, nil
}

// Apply recomputes the full plan. A caller supplied run ID makes partial results
// recoverable and auditable even when the RPC is interrupted after an ALTER.
func (s *Service) Apply(ctx context.Context, runID string) (*Result, error) {
	if !ValidRunID(runID) {
		return nil, errors.New("invalid backfill run id")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	result, mapping, err := s.plan(ctx)
	if err != nil {
		return nil, err
	}
	result.RunID = runID
	var used uint64
	if err := s.ch.QueryRow(ctx, `SELECT count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ?`, runID).Scan(&used); err != nil {
		return result, err
	}
	if used > 0 {
		return result, errors.New("backfill run id already used; use a new run id")
	}
	for i := range result.Tenants {
		count := &result.Tenants[i]
		entries := mapping[count.TenantID]
		if len(entries) == 0 {
			continue
		}
		// Identifiers are entirely generated by the job, never tenant or request text.
		table := s.database + ".evs_backfill_map_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if err := s.ch.Exec(ctx, `CREATE TABLE `+table+` (execution_id String, trace_id String, correlation_id String) ENGINE = Join(ANY, LEFT, execution_id)`); err != nil {
			return result, err
		}
		if err := s.insertMap(ctx, table, entries); err != nil {
			_ = s.ch.Exec(ctx, "DROP TABLE "+table)
			return result, err
		}
		if err := s.ch.Exec(ctx, mutationSQL(s.database, table), count.TenantID, count.TenantID, runID, count.TenantID, count.TenantID); err != nil {
			// An interrupted ALTER may already be accepted. Keep the map on every
			// submission/wait error, including network errors, to preserve the mutation.
			return result, fmt.Errorf("map %s retained: %w", table, err)
		}
		if err := s.wait(ctx, table); err != nil {
			return result, fmt.Errorf("map %s retained: %w", table, err)
		}
		if err := s.ch.Exec(ctx, "DROP TABLE "+table); err != nil {
			return result, err
		}
		if err := s.ch.QueryRow(ctx, `SELECT count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ? AND LogAttributes['tenant.id'] = ?`, runID, count.TenantID).Scan(&count.Changed); err != nil {
			return result, err
		}
	}
	return result, nil
}
func (s *Service) insertMap(ctx context.Context, table string, entries []candidate) error {
	batch, err := s.ch.PrepareBatch(ctx, "INSERT INTO "+table+" (execution_id, trace_id, correlation_id)")
	if err != nil {
		return err
	}
	defer batch.Close()
	for _, c := range entries {
		if err := batch.Append(c.execution, c.trace, c.correlation); err != nil {
			return err
		}
	}
	return batch.Send()
}

// wait first resolves the mutation ID using the unique job marker in its
// command, then polls that exact ID. Maps survive cancellation or failure.
func (s *Service) wait(ctx context.Context, marker string) error {
	var id string
	if err := s.ch.QueryRow(ctx, `SELECT mutation_id FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND position(command, ?) > 0 ORDER BY create_time DESC, mutation_id DESC LIMIT 1`, s.database, marker).Scan(&id); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var done uint8
		var failure string
		if err := s.ch.QueryRow(ctx, `SELECT is_done, latest_fail_reason FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND mutation_id = ?`, s.database, id).Scan(&done, &failure); err != nil {
			return err
		}
		if done == 1 {
			return nil
		}
		if failure != "" {
			return fmt.Errorf("mutation %s failed: %s", id, failure)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
func (s *Service) Undo(ctx context.Context, runID string) (*Result, error) {
	if !ValidRunID(runID) {
		return nil, errors.New("invalid backfill run id")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	result := &Result{RunID: runID}
	var planned []uint64
	rows, err := s.ch.Query(ctx, `SELECT LogAttributes['tenant.id'], count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ? GROUP BY LogAttributes['tenant.id']`, runID)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var c Counts
		if err := rows.Scan(&c.TenantID, &c.Changed); err != nil {
			rows.Close()
			return result, err
		}
		planned = append(planned, c.Changed)
		c.Changed = 0
		result.Tenants = append(result.Tenants, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(result.Tenants) == 0 {
		return result, nil
	}
	undoMarker := NewRunID()
	err = s.ch.Exec(ctx, `ALTER TABLE `+s.database+`.otel_logs UPDATE LogAttributes = mapFilter((k, v) -> k NOT IN ('tenant.id', 'tenant_id', 'correlation_id', 'evs.backfill_run'), LogAttributes), TraceId = '' WHERE LogAttributes['evs.backfill_run'] = ? AND ? != '' SETTINGS mutations_sync = 0`, runID, undoMarker)
	if err != nil {
		return result, err
	}
	if err := s.wait(ctx, undoMarker); err != nil {
		return result, err
	}
	var remaining uint64
	if err := s.ch.QueryRow(ctx, `SELECT count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ?`, runID).Scan(&remaining); err != nil {
		return result, err
	}
	if remaining != 0 {
		return result, errors.New("undo left stamped rows")
	}
	for i := range result.Tenants {
		result.Tenants[i].Changed = planned[i]
	}
	return result, nil
}
