package issues

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Errors the label and comment writes return. The RPC layer maps them to
// status codes; their text is safe to show.
var (
	// ErrNoUser: the write needs a signed-in user and the caller has none
	// (a plain API key, for example).
	ErrNoUser = errors.New("this action needs a signed-in user")
	// ErrForbidden: the caller may not change this comment.
	ErrForbidden = errors.New("only the author can edit this comment, and only the author or a workspace admin can delete it")
	// ErrNotFound: no such comment in the caller's workspace.
	ErrNotFound = errors.New("comment not found")
	// ErrLabelLimit: the issue already has MaxLabelsPerIssue labels.
	ErrLabelLimit = errors.New("an issue can have at most 10 labels")
)

// MaxLabelsPerIssue caps the labels on one issue.
const MaxLabelsPerIssue = 10

// MaxWorkspaceLabels caps the autocomplete list.
const MaxWorkspaceLabels = 50

// MaxCommentRead caps one comments read; like activity, the timeline asks
// for one more than it shows.
const MaxCommentRead = 201

// LabelCount is a workspace label and how many issues carry it.
type LabelCount struct {
	Label string `db:"label"`
	Count int64  `db:"count"`
}

// Comment is one comment on an issue. A deleted comment keeps its row with
// an empty body and DeletedAt set.
type Comment struct {
	ID            string     `db:"id"`
	TenantID      string     `db:"tenant_id"`
	Fingerprint   string     `db:"fingerprint"`
	AuthorID      string     `db:"author_id"`
	AuthorDisplay string     `db:"author_display"`
	Body          string     `db:"body"`
	CreatedAt     time.Time  `db:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at"`
	DeletedAt     *time.Time `db:"deleted_at"`
}

// Edited reports a comment changed after it was posted. Deletion also moves
// updated_at, so a deleted comment never reads as edited.
func (c Comment) Edited() bool {
	return c.DeletedAt == nil && c.UpdatedAt.After(c.CreatedAt)
}

const commentColumns = `id::text AS id, tenant_id, fingerprint, author_id, author_display, body, created_at, updated_at, deleted_at`

// ─── Labels ──────────────────────────────────────────────────────────

// withIssueLock runs fn in a transaction holding a per-issue advisory lock,
// so the label cap holds under concurrent adds.
func (s *PGStore) withIssueLock(ctx context.Context, tenantID, fingerprint string, fn func(tx *sqlx.Tx) error) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('issue_labels:' || $1 || ':' || $2, 0))`,
		tenantID, fingerprint); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// AddLabel adds a validated label to an issue and records it in the
// activity log, in one transaction. added is false when the issue already
// had it. Returns the issue's labels after the change.
func (s *PGStore) AddLabel(ctx context.Context, tenantID, fingerprint, label string, actor IssueActivity) (added bool, labels []string, err error) {
	err = s.withIssueLock(ctx, tenantID, fingerprint, func(tx *sqlx.Tx) error {
		current, err := labelsOf(ctx, tx, tenantID, fingerprint)
		if err != nil {
			return err
		}
		for _, l := range current {
			if l == label {
				labels = current
				return nil
			}
		}
		if len(current) >= MaxLabelsPerIssue {
			return ErrLabelLimit
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO issue_labels (tenant_id, fingerprint, label, created_by) VALUES ($1, $2, $3, $4)`,
			tenantID, fingerprint, label, actor.Actor); err != nil {
			return err
		}
		actor.Action, actor.Note = ActionLabeled, label
		if err := insertActivity(ctx, tx, tenantID, fingerprint, actor); err != nil {
			return err
		}
		added = true
		labels = append(append([]string{}, current...), label)
		sort.Strings(labels)
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	return added, labels, nil
}

// RemoveLabel removes a label from an issue and records it, in one
// transaction. removed is false when the issue did not have it.
func (s *PGStore) RemoveLabel(ctx context.Context, tenantID, fingerprint, label string, actor IssueActivity) (removed bool, labels []string, err error) {
	err = s.withIssueLock(ctx, tenantID, fingerprint, func(tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM issue_labels WHERE tenant_id = $1 AND fingerprint = $2 AND label = $3`,
			tenantID, fingerprint, label)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			removed = true
			actor.Action, actor.Note = ActionUnlabeled, label
			if err := insertActivity(ctx, tx, tenantID, fingerprint, actor); err != nil {
				return err
			}
		}
		labels, err = labelsOf(ctx, tx, tenantID, fingerprint)
		return err
	})
	if err != nil {
		return false, nil, err
	}
	return removed, labels, nil
}

func labelsOf(ctx context.Context, q sqlx.QueryerContext, tenantID, fingerprint string) ([]string, error) {
	out := []string{}
	if err := sqlx.SelectContext(ctx, q, &out,
		`SELECT label FROM issue_labels WHERE tenant_id = $1 AND fingerprint = $2 ORDER BY label`,
		tenantID, fingerprint); err != nil {
		return nil, err
	}
	return out, nil
}

// GetLabels batch-loads labels for a set of fingerprints, each list sorted.
// Always tenant-scoped.
func (s *PGStore) GetLabels(ctx context.Context, tenantID string, fingerprints []string) (map[string][]string, error) {
	out := make(map[string][]string)
	if len(fingerprints) == 0 {
		return out, nil
	}
	query, args, err := sqlx.In(
		`SELECT fingerprint, label FROM issue_labels WHERE tenant_id = ? AND fingerprint IN (?) ORDER BY fingerprint, label`,
		tenantID, fingerprints,
	)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Fingerprint string `db:"fingerprint"`
		Label       string `db:"label"`
	}
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Fingerprint] = append(out[r.Fingerprint], r.Label)
	}
	return out, nil
}

// WorkspaceLabels returns the tenant's labels by use, most used first, at
// most MaxWorkspaceLabels.
func (s *PGStore) WorkspaceLabels(ctx context.Context, tenantID string) ([]LabelCount, error) {
	out := []LabelCount{}
	if err := s.db.SelectContext(ctx, &out, `
		SELECT label, count(*) AS count
		FROM issue_labels
		WHERE tenant_id = $1
		GROUP BY label
		ORDER BY count(*) DESC, label
		LIMIT $2`, tenantID, MaxWorkspaceLabels); err != nil {
		return nil, err
	}
	return out, nil
}

// ─── Comments ────────────────────────────────────────────────────────

// AddComment stores a comment. The author id must be non-empty; the body is
// validated by the caller (ValidateCommentBody).
func (s *PGStore) AddComment(ctx context.Context, tenantID, fingerprint, authorID, authorDisplay, body string) (*Comment, error) {
	if authorID == "" {
		return nil, ErrNoUser
	}
	var c Comment
	err := s.db.GetContext(ctx, &c, `
		INSERT INTO issue_comments (id, tenant_id, fingerprint, author_id, author_display, body)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING `+commentColumns,
		uuid.NewString(), tenantID, fingerprint, authorID, authorDisplay, body)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// GetComment returns a comment in the tenant, or nil. A malformed id is no
// comment.
func (s *PGStore) GetComment(ctx context.Context, tenantID, id string) (*Comment, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, nil
	}
	var c Comment
	err := s.db.GetContext(ctx, &c,
		`SELECT `+commentColumns+` FROM issue_comments WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateComment replaces a comment's body. Only its author may: the update
// itself carries the author check, so a concurrent change cannot slip past
// it. A deleted comment cannot be edited.
func (s *PGStore) UpdateComment(ctx context.Context, tenantID, id, authorID, body string) (*Comment, error) {
	if authorID == "" {
		return nil, ErrNoUser
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	var c Comment
	err := s.db.GetContext(ctx, &c, `
		UPDATE issue_comments SET body = $4, updated_at = NOW()
		WHERE tenant_id = $1 AND id = $2::uuid AND author_id = $3 AND author_id <> '' AND deleted_at IS NULL
		RETURNING `+commentColumns,
		tenantID, id, authorID, body)
	if err == nil {
		return &c, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	existing, err := s.GetComment(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if existing == nil || existing.DeletedAt != nil {
		return nil, ErrNotFound
	}
	return nil, ErrForbidden
}

// DeleteComment deletes a comment for good: the body is cleared and
// deleted_at set, and the row stays as the timeline's marker. Its author or
// a workspace admin may. Deleting a deleted comment returns it unchanged.
func (s *PGStore) DeleteComment(ctx context.Context, tenantID, id, callerID string, admin bool) (*Comment, error) {
	if callerID == "" {
		return nil, ErrNoUser
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrNotFound
	}
	var c Comment
	err := s.db.GetContext(ctx, &c, `
		UPDATE issue_comments SET body = '', deleted_at = NOW(), updated_at = NOW()
		WHERE tenant_id = $1 AND id = $2::uuid AND deleted_at IS NULL
			AND ((author_id = $3 AND author_id <> '') OR $4)
		RETURNING `+commentColumns,
		tenantID, id, callerID, admin)
	if err == nil {
		return &c, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	existing, err := s.GetComment(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotFound
	}
	if !admin && existing.AuthorID != callerID {
		return nil, ErrForbidden
	}
	if existing.DeletedAt != nil {
		return existing, nil
	}
	return nil, ErrForbidden
}

// ListComments returns an issue's comments, deleted markers included,
// newest first. A limit outside 1..MaxCommentRead reads 50.
func (s *PGStore) ListComments(ctx context.Context, tenantID, fingerprint string, limit int) ([]Comment, error) {
	if limit <= 0 || limit > MaxCommentRead {
		limit = 50
	}
	out := []Comment{}
	if err := s.db.SelectContext(ctx, &out, `
		SELECT `+commentColumns+`
		FROM issue_comments
		WHERE tenant_id = $1 AND fingerprint = $2
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, tenantID, fingerprint, limit); err != nil {
		return nil, err
	}
	return out, nil
}
