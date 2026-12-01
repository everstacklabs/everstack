package issues

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Triage status values persisted in Postgres. REGRESSED is derived at read time
// (a resolved issue that recurred), never stored.
const (
	StatusUnresolved = "unresolved"
	StatusResolved   = "resolved"
	StatusIgnored    = "ignored"
)

// IssueState is the mutable triage overlay for an issue, keyed by fingerprint.
type IssueState struct {
	TenantID    string     `db:"tenant_id"`
	Fingerprint string     `db:"fingerprint"`
	Status      string     `db:"status"`
	Assignee    *string    `db:"assignee"`
	SnoozeUntil *time.Time `db:"snooze_until"`
	ResolvedAt  *time.Time `db:"resolved_at"`
	Signature   string     `db:"signature"`
	Title       string     `db:"title"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

// PGStore persists issue triage state.
type PGStore struct {
	db *sqlx.DB
}

func NewPGStore(db *sqlx.DB) *PGStore {
	return &PGStore{db: db}
}

// GetStates batch-loads triage state for a set of fingerprints, keyed by
// fingerprint. Always tenant-scoped.
func (s *PGStore) GetStates(ctx context.Context, tenantID string, fingerprints []string) (map[string]IssueState, error) {
	return ReadStates(ctx, s.db, tenantID, fingerprints)
}

// ReadStates reads through the scan transaction when the registry is being
// updated, so the loop does not need an extra pooled connection per batch.
func ReadStates(ctx context.Context, q sqlx.QueryerContext, tenantID string, fingerprints []string) (map[string]IssueState, error) {
	out := make(map[string]IssueState)
	if len(fingerprints) == 0 {
		return out, nil
	}
	var rows []IssueState
	if err := sqlx.SelectContext(ctx, q, &rows, `SELECT * FROM issue_states WHERE tenant_id=$1 AND fingerprint=ANY($2::text[])`, tenantID, pq.Array(fingerprints)); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Fingerprint] = r
	}
	return out, nil
}

// GetState returns the triage state for one fingerprint, or nil if untracked.
func (s *PGStore) GetState(ctx context.Context, tenantID, fingerprint string) (*IssueState, error) {
	var st IssueState
	err := s.db.GetContext(ctx, &st,
		`SELECT * FROM issue_states WHERE tenant_id = $1 AND fingerprint = $2`, tenantID, fingerprint)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &st, nil
}

// UpsertState writes the triage state for an issue. resolved_at is set when the
// status transitions to resolved and cleared otherwise.
func (s *PGStore) UpsertState(ctx context.Context, st *IssueState) error {
	var resolvedAt interface{}
	if st.Status == StatusResolved {
		now := time.Now().UTC()
		if st.ResolvedAt != nil {
			now = *st.ResolvedAt
		}
		resolvedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO issue_states (tenant_id, fingerprint, status, assignee, snooze_until, resolved_at, signature, title)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tenant_id, fingerprint) DO UPDATE SET
			status = EXCLUDED.status,
			assignee = EXCLUDED.assignee,
			snooze_until = EXCLUDED.snooze_until,
			resolved_at = EXCLUDED.resolved_at,
			signature = COALESCE(NULLIF(EXCLUDED.signature, ''), issue_states.signature),
			title = COALESCE(NULLIF(EXCLUDED.title, ''), issue_states.title),
			updated_at = NOW()`,
		st.TenantID, st.Fingerprint, st.Status, st.Assignee, st.SnoozeUntil, resolvedAt, st.Signature, st.Title,
	)
	return err
}

// ─── Triage activity log ─────────────────────────────────────────────

// IssueActivity is one entry in an issue's triage history.
type IssueActivity struct {
	ID     int64  `db:"id"`
	Actor  string `db:"actor"`
	Action string `db:"action"`
	// ActorDisplay is the actor's name or email captured at write time, for
	// display only. Empty on rows written before it existed.
	ActorDisplay string    `db:"actor_display"`
	FromStatus   string    `db:"from_status"`
	ToStatus     string    `db:"to_status"`
	Note         string    `db:"note"`
	CreatedAt    time.Time `db:"created_at"`
}

// Activity actions besides the status values: assignments and labels.
const (
	ActionReopened   = "reopened"
	ActionAssigned   = "assigned"
	ActionUnassigned = "unassigned"
	ActionLabeled    = "labeled"
	ActionUnlabeled  = "unlabeled"
	// An issue alert notification was sent; the note is the rule's name.
	ActionAlertNew       = "alert_new"
	ActionAlertRegressed = "alert_regressed"
	ActionAlertSpike     = "alert_spike"
)

// InsertActivity records a triage event (status change, assignment, label).
func (s *PGStore) InsertActivity(ctx context.Context, tenantID, fingerprint string, a IssueActivity) error {
	return insertActivity(ctx, s.db, tenantID, fingerprint, a)
}

func insertActivity(ctx context.Context, db sqlx.ExecerContext, tenantID, fingerprint string, a IssueActivity) error {
	const q = `
		INSERT INTO issue_activity (tenant_id, fingerprint, actor, actor_display, action, from_status, to_status, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := db.ExecContext(ctx, q, tenantID, fingerprint, a.Actor, a.ActorDisplay, a.Action, a.FromStatus, a.ToStatus, a.Note)
	return err
}

// MaxActivityRead caps one activity read. The timeline asks for one more
// than it shows, to tell whether there is more.
const MaxActivityRead = 201

// ListActivity returns an issue's triage history, newest first. A limit
// outside 1..MaxActivityRead reads 50.
func (s *PGStore) ListActivity(ctx context.Context, tenantID, fingerprint string, limit int) ([]IssueActivity, error) {
	if limit <= 0 || limit > MaxActivityRead {
		limit = 50
	}
	const q = `
		SELECT id, actor, actor_display, action, from_status, to_status, note, created_at
		FROM issue_activity
		WHERE tenant_id = $1 AND fingerprint = $2
		ORDER BY created_at DESC, id DESC
		LIMIT $3`
	var out []IssueActivity
	if err := s.db.SelectContext(ctx, &out, q, tenantID, fingerprint, limit); err != nil {
		return nil, err
	}
	return out, nil
}
