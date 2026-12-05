// Package backfill repairs historical workflow logs using independently checked
// span and Postgres ownership. No tenant reader uses this administrative package.
package backfill

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const advisoryLockKey int64 = 0x4556534241434b46 // EVSBACKF, shared by every replica
var ErrBusy = errors.New("another backfill is running")
var runPattern = regexp.MustCompile(`^bf_[a-f0-9]{32}$`)

func NewRunID() string          { return "bf_" + strings.ReplaceAll(uuid.NewString(), "-", "") }
func ValidRunID(id string) bool { return runPattern.MatchString(id) }

type Counts struct {
	TenantID     string `json:"tenant_id"`
	Eligible     uint64 `json:"eligible"`
	InvalidID    uint64 `json:"invalid_id"`
	NoRunSpan    uint64 `json:"no_run_span"`
	Collision    uint64 `json:"collision"`
	PostgresVeto uint64 `json:"postgres_veto"`
	MultiTrace   uint64 `json:"multi_trace"`
	Changed      uint64 `json:"changed"`
}
type Result struct {
	RunID   string   `json:"run_id"`
	Status  string   `json:"status"`
	Tenants []Counts `json:"tenants"`
}
type postgres interface {
	SelectContext(context.Context, interface{}, string, ...interface{}) error
	Conn(context.Context) (*sql.Conn, error)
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
		id, err := uuid.Parse(c.execution)
		if err != nil || c.spanReason != "eligible" {
			continue
		}
		c.execution = id.String()
		if !seen[c.execution] {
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
		query, args, err := sqlx.In(`SELECT id::text, tenant_id::text FROM everstack.workflow_executions WHERE id IN (?)`, ids[start:end])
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
			owners[strings.ToLower(row.ID)] = row.TenantID
		}
	}
	return owners, nil
}
func classify(c candidate, owners map[string]string) string {
	id, err := uuid.Parse(c.execution)
	if err != nil {
		return "invalid_id"
	}
	c.execution = id.String()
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
		if id, err := uuid.Parse(c.execution); err == nil {
			c.execution = id.String()
		}
		count := counts[c.tenant]
		if count == nil {
			count = &Counts{TenantID: c.tenant}
			counts[c.tenant] = count
		}
		switch classify(c, owners) {
		case "invalid_id":
			count.InvalidID += c.logs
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

// Preview is read-only and never acquires the advisory lock.
func (s *Service) Preview(ctx context.Context) (*Result, error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	rows, err := s.ch.Query(ctx, `SELECT mutation_id, latest_fail_reason FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND (is_done = 0 OR latest_fail_reason != '') AND (position(command, 'evs_backfill_map_') > 0 OR position(command, 'evs.backfill_run') > 0)`, s.database)
	if err != nil {
		return nil, err
	}
	var problems []string
	for rows.Next() {
		var id, reason string
		if err := rows.Scan(&id, &reason); err != nil {
			rows.Close()
			return nil, err
		}
		problems = append(problems, fmt.Sprintf("mutation %s unfinished or failed: %s", id, reason))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = s.ch.Query(ctx, `SELECT name FROM system.tables WHERE database = ? AND startsWith(name, 'evs_backfill_map_') ORDER BY name`, s.database)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		problems = append(problems, "retained/orphan map "+s.database+"."+name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	result, _, err := s.plan(ctx)
	return result, err
}

// The lock is session scoped. The dedicated connection must not return to the
// pool until the mutation worker has finished and explicitly unlocked it.
func (s *Service) advisoryLock(ctx context.Context) (func(), error) {
	conn, err := s.pg.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, advisoryLockKey).Scan(&acquired); err != nil {
		// A lost reply can hide a successful acquisition. Discard that session.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
		return nil, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, ErrBusy
	}
	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var released bool
		err := conn.QueryRowContext(releaseCtx, `SELECT pg_advisory_unlock($1)`, advisoryLockKey).Scan(&released)
		if err != nil || !released {
			slog.Error("telemetry backfill advisory unlock failed", "error", err)
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = conn.Close()
	}, nil
}
func (s *Service) lock(ctx context.Context) (func(), error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	unlock, err := s.advisoryLock(ctx)
	if err != nil {
		return nil, err
	}
	var count uint64
	err = s.ch.QueryRow(ctx, `SELECT count() FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND is_done = 0`, s.database).Scan(&count)
	if err != nil || count != 0 {
		unlock()
		if err != nil {
			return nil, err
		}
		return nil, ErrBusy
	}
	return unlock, nil
}

type mutationJob struct{ marker, table string }

// The worker owns a copy so the running response cannot race with completion.
// It retains the advisory lock even after the RPC has returned or disconnected.
func (s *Service) complete(ctx context.Context, result *Result, jobs []mutationJob, unlock func(), finish func(context.Context, *Result) error) <-chan completion {
	done := make(chan completion, 1)
	copyResult := *result
	copyResult.Tenants = append([]Counts(nil), result.Tenants...)
	go func() {
		bg := context.WithoutCancel(ctx)
		var failures []error
		for _, job := range jobs {
			if err := s.wait(bg, job.marker); err != nil {
				failures = append(failures, fmt.Errorf("map %s retained: %w", job.table, err))
				// A failed mutation can block every later mutation on this table.
				// Keep their maps too, and release the session for investigation.
				break
			}
			if job.table != "" {
				if err := s.ch.Exec(bg, "DROP TABLE "+job.table); err != nil {
					failures = append(failures, err)
				}
			}
		}
		if len(failures) == 0 {
			failures = append(failures, finish(bg, &copyResult))
		}
		err := errors.Join(failures...)
		copyResult.Status = "completed"
		if err != nil {
			copyResult.Status = "failed"
			slog.Error("telemetry backfill failed", "run_id", result.RunID, "error", err)
		} else {
			slog.Info("telemetry backfill completed", "run_id", result.RunID)
		}
		unlock()
		done <- completion{&copyResult, err}
	}()
	return done
}

type completion struct {
	result *Result
	err    error
}

// runWait bounds how long Run blocks before reporting "running". It must stay
// well under the 30s WriteTimeout on both the control-plane listener
// (services/cmd/serve.go) and the ops server (services/operations/serve), since
// the ops request waits on this one.
const runWait = 15 * time.Second

func await(ctx context.Context, result *Result, done <-chan completion) (*Result, error) {
	timer := time.NewTimer(runWait)
	defer timer.Stop()
	select {
	case completed := <-done:
		return completed.result, completed.err
	case <-ctx.Done():
	case <-timer.C:
	}
	result.Status = "running"
	return result, nil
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
	var jobs []mutationJob
	handedOff := false
	defer func() {
		if !handedOff {
			if len(jobs) == 0 {
				unlock()
			} else {
				s.complete(ctx, &Result{RunID: runID}, jobs, unlock, func(context.Context, *Result) error {
					return errors.New("backfill stopped before all planned mutations were submitted")
				})
			}
		}
	}()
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
		jobs = append(jobs, mutationJob{marker: table, table: table})
		if err := s.ch.Exec(ctx, mutationSQL(s.database, table), count.TenantID, count.TenantID, runID, count.TenantID, count.TenantID); err != nil {
			// An interrupted ALTER may already be accepted. Keep the map on every
			// submission/wait error, including network errors, to preserve the mutation.
			return result, fmt.Errorf("map %s retained: %w", table, err)
		}
	}
	handedOff = true
	done := s.complete(ctx, result, jobs, unlock, func(ctx context.Context, completed *Result) error {
		for i := range completed.Tenants {
			count := &completed.Tenants[i]
			if err := s.ch.QueryRow(ctx, `SELECT count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ? AND LogAttributes['tenant.id'] = ?`, runID, count.TenantID).Scan(&count.Changed); err != nil {
				return err
			}
		}
		return nil
	})
	return await(ctx, result, done)
}

func (s *Service) insertMap(ctx context.Context, table string, entries []candidate) error {
	batch, err := s.ch.PrepareBatch(ctx, "INSERT INTO "+table+" (execution_id, trace_id, correlation_id)")
	if err != nil {
		return err
	}
	defer batch.Close()
	for _, c := range entries {
		if err := batch.Append(strings.ToLower(c.execution), c.trace, c.correlation); err != nil {
			return err
		}
	}
	return batch.Send()
}

// wait resolves the mutation's unique marker and polls that exact ID. A
// transport failure must not release the advisory lock while ClickHouse may
// still be using the map. Only a terminal result permits the worker to finish.
func (s *Service) wait(ctx context.Context, marker string) error {
	var id string
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var done uint8
		var failure string
		var err error
		resolving := id == ""
		if resolving {
			err = s.ch.QueryRow(queryCtx, `SELECT mutation_id FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND position(command, ?) > 0 ORDER BY create_time DESC, mutation_id DESC LIMIT 1`, s.database, marker).Scan(&id)
		} else {
			err = s.ch.QueryRow(queryCtx, `SELECT is_done, latest_fail_reason FROM system.mutations WHERE database = ? AND table = 'otel_logs' AND mutation_id = ?`, s.database, id).Scan(&done, &failure)
		}
		cancel()
		if err != nil {
			// A rejected submission or an externally removed mutation has no record
			// to await. Retain its map for inspection rather than guessing completion.
			if errors.Is(err, sql.ErrNoRows) {
				return err
			}
			slog.Warn("telemetry backfill mutation poll failed; retaining lock and retrying", "marker", marker, "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		if resolving {
			continue
		}
		if failure != "" {
			return fmt.Errorf("mutation %s failed: %s", id, failure)
		}
		if done == 1 {
			return nil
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
	handedOff := false
	defer func() {
		if !handedOff {
			unlock()
		}
	}()
	result := &Result{RunID: runID, Status: "completed"}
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
		handedOff = true
		s.complete(ctx, result, []mutationJob{{marker: undoMarker}}, unlock, func(context.Context, *Result) error { return nil })
		return result, err
	}
	handedOff = true
	done := s.complete(ctx, result, []mutationJob{{marker: undoMarker}}, unlock, func(ctx context.Context, completed *Result) error {
		var remaining uint64
		if err := s.ch.QueryRow(ctx, `SELECT count() FROM `+s.database+`.otel_logs WHERE LogAttributes['evs.backfill_run'] = ?`, runID).Scan(&remaining); err != nil {
			return err
		}
		if remaining != 0 {
			return errors.New("undo left stamped rows")
		}
		for i := range completed.Tenants {
			completed.Tenants[i].Changed = planned[i]
		}
		return nil
	})
	return await(ctx, result, done)
}
