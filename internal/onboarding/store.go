// Package onboarding records durable milestones at the events that complete them.
package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/edition"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/singleflight"
)

const (
	AgentConnected = "agent_connected"
	R1             = "r1"
	R2             = "r2"
	R3             = "r3"
	T1             = "t1"
	T2             = "t2"
	T3             = "t3"
	S1             = "s1"
	S2             = "s2"
	S3             = "s3"
	A1             = "a1"
	A2             = "a2"
	A3             = "a3"
	backfilled     = "_backfilled" // Internal backfill marker, never a public step.
)

var allSteps = []string{AgentConnected, R1, R2, R3, T1, T2, T3, S1, S2, S3, A1, A2, A3}

func valid(id string, internal ...bool) bool {
	if id == backfilled {
		return len(internal) > 0 && internal[0]
	}
	for _, step := range allSteps {
		if step == id {
			return true
		}
	}
	return false
}

// Store uses the onboarding service's PostgreSQL handle and explicit tenant filters.
type Store struct {
	db             *sqlx.DB
	marked         sync.Map
	pending        sync.Map
	failed         sync.Map
	reads          singleflight.Group
	alertsCache    sync.Map
	alertsCheck    func(context.Context) error
	alertsFallback bool
}

// StoreOption configures progress behavior.
type StoreOption func(*Store)

// WithAlertsFallback includes t3 on transient errors where alerts can exist.
func WithAlertsFallback(enabled bool) StoreOption {
	return func(s *Store) { s.alertsFallback = enabled }
}

// NewStore accepts the existing alerts feature gate, shared with AlertsService.
// A nil gate omits the alert step until an edition check is configured.
func NewStore(db *sqlx.DB, alertsCheck func(context.Context) error, options ...StoreOption) *Store {
	s := &Store{db: db, alertsCheck: alertsCheck, alertsFallback: edition.Current() != "ce"}
	for _, option := range options {
		option(s)
	}
	return s
}

var defaultStore atomic.Pointer[Store]

// Shared across stores and tenants to bound warnings during a database outage.
var lastMarkWarning atomic.Int64

// SetDefault installs the process store. Nil disables event recording.
func SetDefault(store *Store) { defaultStore.Store(store) }

// Mark is safe for binaries and tests that have no onboarding store.
func Mark(ctx context.Context, tenantID, milestone string, detail map[string]any) {
	if s := defaultStore.Load(); s != nil {
		s.Mark(ctx, tenantID, milestone, detail)
	}
}

// Mark never waits for PostgreSQL and never returns a persistence error.
func (s *Store) Mark(ctx context.Context, tenantID, milestone string, detail map[string]any) {
	if s == nil || s.db == nil || tenantID == "" || !valid(milestone) {
		return
	}
	key := tenantID + "|" + milestone
	if _, ok := s.marked.Load(key); ok {
		return
	}
	if until, ok := s.failed.Load(key); ok && time.Now().Before(until.(time.Time)) {
		return
	}
	if _, loaded := s.pending.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	// Another writer may have finished between the cache check and claiming
	// this key. Recheck before issuing another insert.
	if _, ok := s.marked.Load(key); ok {
		s.pending.Delete(key)
		return
	}
	if until, ok := s.failed.Load(key); ok && time.Now().Before(until.(time.Time)) {
		s.pending.Delete(key)
		return
	}
	// Copy the top-level map before handing ownership to the background writer.
	snapshot := make(map[string]any, len(detail))
	for k, v := range detail {
		snapshot[k] = v
	}
	go func() {
		defer s.pending.Delete(key)
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		data, err := json.Marshal(snapshot)
		if err == nil {
			_, err = s.db.ExecContext(writeCtx, `INSERT INTO onboarding_milestones (tenant_id, milestone, detail)
    VALUES ($1, $2, $3) ON CONFLICT (tenant_id, milestone) DO NOTHING`, tenantID, milestone, data)
		}
		if err != nil {
			s.failed.Store(key, time.Now().Add(time.Minute))
			now := time.Now().UnixNano()
			previous := lastMarkWarning.Load()
			if now-previous >= int64(time.Minute) && lastMarkWarning.CompareAndSwap(previous, now) {
				slog.WarnContext(writeCtx, "onboarding: failed to mark milestone", "milestone", milestone, "error", err)
			}
			return
		}
		s.failed.Delete(key)
		s.marked.Store(key, struct{}{})
	}()
}

type Milestone struct {
	ID         string
	FirstAt    time.Time
	Backfilled bool
	Client     string
}

type Progress struct {
	Steps      []string
	Milestones []Milestone
}

type milestoneRow struct {
	ID      string    `db:"milestone"`
	FirstAt time.Time `db:"first_at"`
	Detail  []byte    `db:"detail"`
}

type alertsAnswer struct {
	enabled bool
	expires time.Time
}

func (s *Store) steps(ctx context.Context, tenantID string) []string {
	alerts := false
	if s.alertsCheck != nil {
		if cached, ok := s.alertsCache.Load(tenantID); ok && time.Now().Before(cached.(alertsAnswer).expires) {
			alerts = cached.(alertsAnswer).enabled
		} else {
			err := s.alertsCheck(ctx)
			// A plan denial is a successful negative lookup. Other errors are transient.
			if err == nil || connect.CodeOf(err) == connect.CodeFailedPrecondition {
				alerts = err == nil
				s.alertsCache.Store(tenantID, alertsAnswer{alerts, time.Now().Add(5 * time.Minute)})
			} else {
				alerts = s.alertsFallback
			}
		}
	}
	steps := make([]string, 0, len(allSteps))
	for _, id := range allSteps {
		if id != T3 || alerts {
			steps = append(steps, id)
		}
	}
	return steps
}

// Progress returns a tenant's immutable timestamps and the edition's step matrix.
func (s *Store) Progress(ctx context.Context, tenantID string) (Progress, error) {
	if s == nil || s.db == nil {
		return Progress{}, errors.New("onboarding store not configured")
	}
	if tenantID == "" {
		return Progress{}, errors.New("tenant context missing")
	}
	// Shared work is bounded independently of any one poll, and each waiting
	// reader can cancel without waiting for another reader's database query.
	resultCh := s.reads.DoChan(tenantID, func() (any, error) {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.progress(readCtx, tenantID)
	})
	select {
	case <-ctx.Done():
		return Progress{}, ctx.Err()
	case result := <-resultCh:
		if result.Err != nil {
			return Progress{}, result.Err
		}
		return result.Val.(Progress), nil
	}
}

func (s *Store) progress(ctx context.Context, tenantID string) (Progress, error) {
	result := Progress{Steps: s.steps(ctx, tenantID)}
	rows, err := s.rows(ctx, tenantID)
	if err != nil {
		return Progress{}, err
	}
	done := false
	for _, row := range rows {
		if row.ID == backfilled {
			done = true
			break
		}
	}
	if !done {
		if _, err := s.db.ExecContext(ctx, backfillSQL, tenantID); err != nil {
			return Progress{}, err
		}
		rows, err = s.rows(ctx, tenantID)
		if err != nil {
			return Progress{}, err
		}
	}
	for _, row := range rows {
		if !valid(row.ID) {
			continue
		}
		var detail struct {
			Backfilled bool   `json:"backfilled"`
			Client     string `json:"client"`
		}
		if err := json.Unmarshal(row.Detail, &detail); err != nil {
			return Progress{}, err
		}
		mark := Milestone{ID: row.ID, FirstAt: row.FirstAt, Backfilled: detail.Backfilled}
		if row.ID == AgentConnected {
			mark.Client = detail.Client
		}
		result.Milestones = append(result.Milestones, mark)
	}
	return result, nil
}

func (s *Store) rows(ctx context.Context, tenantID string) ([]milestoneRow, error) {
	var rows []milestoneRow
	err := s.db.SelectContext(ctx, &rows, `SELECT milestone, first_at, detail FROM onboarding_milestones WHERE tenant_id = $1 ORDER BY first_at, milestone`, tenantID)
	return rows, err
}

// Provider ownership is organization_id; the remaining tables use tenant_id.
// The NOT EXISTS guard and conflict handling preserve marks from concurrent events.
const backfillSQL = `INSERT INTO onboarding_milestones (tenant_id, milestone, detail)
 SELECT $1, milestone, '{"backfilled":true}'::jsonb FROM (
 SELECT 'r3' AS milestone WHERE EXISTS (SELECT 1 FROM provider_configurations WHERE organization_id::text = $1 AND NOT is_trial)
 UNION ALL SELECT 's1' WHERE EXISTS (SELECT 1 FROM sandbox_instances WHERE tenant_id = $1 AND COALESCE(agent_id, '') = '' AND COALESCE(config->>'agent_session', 'false') != 'true')
 UNION ALL SELECT 'a1' WHERE EXISTS (SELECT 1 FROM agent_definitions WHERE tenant_id::text = $1)
 UNION ALL SELECT 'a2' WHERE EXISTS (SELECT 1 FROM agent_sessions WHERE tenant_id::text = $1 AND turn_count > 0)
 UNION ALL SELECT 'agent_connected' WHERE EXISTS (SELECT 1 FROM api_key_activity_daily WHERE tenant_id = $1 AND surface = 'mcp')
 UNION ALL SELECT '_backfilled'
 ) AS derived WHERE NOT EXISTS (SELECT 1 FROM onboarding_milestones WHERE tenant_id = $1 AND milestone = '_backfilled')
 ON CONFLICT (tenant_id, milestone) DO NOTHING`
