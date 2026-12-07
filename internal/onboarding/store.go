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

	"github.com/jmoiron/sqlx"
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
)

var allSteps = []string{AgentConnected, R1, R2, R3, T1, T2, T3, S1, S2, S3, A1, A2, A3}

func valid(id string) bool {
	for _, step := range allSteps {
		if step == id {
			return true
		}
	}
	return false
}

// Store uses the onboarding service's PostgreSQL handle and explicit tenant filters.
type Store struct {
	db          *sqlx.DB
	marked      sync.Map
	pending     sync.Map
	backfilled  sync.Map
	readLocks   sync.Map
	alertsCheck func(context.Context) error
}

// NewStore accepts the existing alerts feature gate, shared with AlertsService.
// A nil gate omits the alert step until an edition check is configured.
func NewStore(db *sqlx.DB, alertsCheck func(context.Context) error) *Store {
	return &Store{db: db, alertsCheck: alertsCheck}
}

var defaultStore atomic.Pointer[Store]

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
	if _, loaded := s.pending.LoadOrStore(key, struct{}{}); loaded {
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
			slog.WarnContext(writeCtx, "onboarding: failed to mark milestone", "milestone", milestone, "error", err)
			return
		}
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

func (s *Store) steps(ctx context.Context) []string {
	alerts := s.alertsCheck != nil && s.alertsCheck(ctx) == nil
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
	result := Progress{Steps: s.steps(ctx)}
	// Serialize empty reads so backfill also runs once when nothing is derivable.
	lock, _ := s.readLocks.LoadOrStore(tenantID, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	rows, err := s.rows(ctx, tenantID)
	if err != nil {
		return Progress{}, err
	}
	if len(rows) == 0 {
		if _, done := s.backfilled.Load(tenantID); !done {
			if _, err := s.db.ExecContext(ctx, backfillSQL, tenantID); err != nil {
				return Progress{}, err
			}
			s.backfilled.Store(tenantID, struct{}{})
			rows, err = s.rows(ctx, tenantID)
			if err != nil {
				return Progress{}, err
			}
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
 UNION ALL SELECT 't1' WHERE EXISTS (SELECT 1 FROM api_key_activity_daily WHERE tenant_id = $1 AND surface = 'telemetry')
 UNION ALL SELECT 'r1' WHERE EXISTS (SELECT 1 FROM api_key_activity_daily WHERE tenant_id = $1 AND surface = 'inference')
 ) AS derived WHERE NOT EXISTS (SELECT 1 FROM onboarding_milestones WHERE tenant_id = $1)
 ON CONFLICT (tenant_id, milestone) DO NOTHING`
