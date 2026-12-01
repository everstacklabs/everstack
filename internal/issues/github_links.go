package issues

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// GitHubLink is a GitHub issue or pull request linked to an issue. The
// installation and App that made or verified it are kept, so later reads
// use that App and no other.
type GitHubLink struct {
	ID                 string    `db:"id"`
	TenantID           string    `db:"tenant_id"`
	Fingerprint        string    `db:"fingerprint"`
	InstallationID     int64     `db:"installation_id"`
	AppID              int64     `db:"app_id"`
	RepositoryID       int64     `db:"repository_id"`
	RepositoryFullName string    `db:"repository_full_name"`
	IssueID            int64     `db:"issue_id"`
	Number             int       `db:"number"`
	Kind               string    `db:"kind"`
	URL                string    `db:"url"`
	Title              string    `db:"title"`
	State              string    `db:"state"`
	StateReason        string    `db:"state_reason"`
	CreatedBy          string    `db:"created_by"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
	LastSyncedAt       time.Time `db:"last_synced_at"`
}

const githubLinkColumns = `id::text AS id, tenant_id, fingerprint, installation_id, app_id, repository_id,
	repository_full_name, issue_id, number, kind, url, title, state, state_reason, created_by,
	created_at, updated_at, last_synced_at`

// Activity actions for GitHub links.
const (
	ActionGitHubCreated  = "github_created"
	ActionGitHubLinked   = "github_linked"
	ActionGitHubUnlinked = "github_unlinked"
)

// GitHubReasonMoved is the state_reason of a link whose repository and
// number now answer with another item (transferred, or the repository
// replaced). Such a link is no longer refreshed.
const GitHubReasonMoved = "moved"

// MaxGitHubLinksPerIssue caps the links on one issue.
const MaxGitHubLinksPerIssue = 20

var (
	// ErrGitHubLinkLimit: the issue already has MaxGitHubLinksPerIssue links.
	ErrGitHubLinkLimit = errors.New("an issue can have at most 20 GitHub links")
	// ErrGitHubLinkNotFound: no such link in the caller's workspace.
	ErrGitHubLinkNotFound = errors.New("GitHub link not found")
)

// maxStoredTitle caps a stored GitHub title (GitHub's own cap is 256).
const maxStoredTitle = 512

// InsertGitHubLink stores a link and its timeline entry (action, with the
// URL as the note) in one transaction under the issue's lock. When the issue
// already links that GitHub item (by GitHub's stable id), the existing link
// is returned with created false and nothing is recorded.
func (s *PGStore) InsertGitHubLink(ctx context.Context, l GitHubLink, action string, actor IssueActivity) (out *GitHubLink, created bool, err error) {
	if r := []rune(l.Title); len(r) > maxStoredTitle {
		l.Title = string(r[:maxStoredTitle])
	}
	err = s.withIssueLock(ctx, l.TenantID, l.Fingerprint, func(tx *sqlx.Tx) error {
		var existing GitHubLink
		err := tx.GetContext(ctx, &existing, `SELECT `+githubLinkColumns+` FROM issue_github_links
			WHERE tenant_id = $1 AND fingerprint = $2 AND issue_id = $3`,
			l.TenantID, l.Fingerprint, l.IssueID)
		if err == nil {
			out = &existing
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var n int
		if err := tx.GetContext(ctx, &n, `SELECT count(*) FROM issue_github_links WHERE tenant_id = $1 AND fingerprint = $2`,
			l.TenantID, l.Fingerprint); err != nil {
			return err
		}
		if n >= MaxGitHubLinksPerIssue {
			return ErrGitHubLinkLimit
		}
		var row GitHubLink
		if err := tx.GetContext(ctx, &row, `
			INSERT INTO issue_github_links (id, tenant_id, fingerprint, installation_id, app_id, repository_id,
				repository_full_name, issue_id, number, kind, url, title, state, state_reason, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING `+githubLinkColumns,
			uuid.NewString(), l.TenantID, l.Fingerprint, l.InstallationID, l.AppID, l.RepositoryID,
			l.RepositoryFullName, l.IssueID, l.Number, l.Kind, l.URL, l.Title, l.State, l.StateReason, l.CreatedBy); err != nil {
			return err
		}
		actor.Action, actor.Note = action, row.URL
		if err := insertActivity(ctx, tx, l.TenantID, l.Fingerprint, actor); err != nil {
			return err
		}
		out, created = &row, true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return out, created, nil
}

// CountGitHubLinks is how many links an issue has.
func (s *PGStore) CountGitHubLinks(ctx context.Context, tenantID, fingerprint string) (int, error) {
	var n int
	err := s.db.GetContext(ctx, &n, `SELECT count(*) FROM issue_github_links WHERE tenant_id = $1 AND fingerprint = $2`, tenantID, fingerprint)
	return n, err
}

// GetGitHubLink returns a link in the tenant, or ErrGitHubLinkNotFound. A
// malformed id is no link.
func (s *PGStore) GetGitHubLink(ctx context.Context, tenantID, id string) (*GitHubLink, error) {
	if _, err := uuid.Parse(id); err != nil || tenantID == "" {
		return nil, ErrGitHubLinkNotFound
	}
	var l GitHubLink
	err := s.db.GetContext(ctx, &l, `SELECT `+githubLinkColumns+` FROM issue_github_links WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGitHubLinkNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// DeleteGitHubLink removes a link in the tenant and records it, in one
// transaction. Another tenant's id is ErrGitHubLinkNotFound.
func (s *PGStore) DeleteGitHubLink(ctx context.Context, tenantID, id string, actor IssueActivity) (*GitHubLink, error) {
	existing, err := s.GetGitHubLink(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	var out *GitHubLink
	err = s.withIssueLock(ctx, tenantID, existing.Fingerprint, func(tx *sqlx.Tx) error {
		var row GitHubLink
		err := tx.GetContext(ctx, &row, `DELETE FROM issue_github_links WHERE tenant_id = $1 AND id = $2::uuid RETURNING `+githubLinkColumns, tenantID, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrGitHubLinkNotFound
		}
		if err != nil {
			return err
		}
		actor.Action, actor.Note = ActionGitHubUnlinked, row.URL
		if err := insertActivity(ctx, tx, tenantID, row.Fingerprint, actor); err != nil {
			return err
		}
		out = &row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListGitHubLinks returns an issue's links, newest first.
func (s *PGStore) ListGitHubLinks(ctx context.Context, tenantID, fingerprint string) ([]GitHubLink, error) {
	out := []GitHubLink{}
	if err := s.db.SelectContext(ctx, &out, `SELECT `+githubLinkColumns+` FROM issue_github_links
		WHERE tenant_id = $1 AND fingerprint = $2 ORDER BY created_at DESC, id DESC LIMIT $3`,
		tenantID, fingerprint, MaxGitHubLinksPerIssue); err != nil {
		return nil, err
	}
	return out, nil
}

// PrimaryGitHubLinks batch-loads each issue's primary link: its newest open
// link, else its newest link. Always tenant-scoped.
func (s *PGStore) PrimaryGitHubLinks(ctx context.Context, tenantID string, fingerprints []string) (map[string]GitHubLink, error) {
	out := map[string]GitHubLink{}
	if len(fingerprints) == 0 {
		return out, nil
	}
	var rows []GitHubLink
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT DISTINCT ON (fingerprint) `+githubLinkColumns+`
		FROM issue_github_links
		WHERE tenant_id = $1 AND fingerprint = ANY($2)
		ORDER BY fingerprint, (state = 'open') DESC, created_at DESC, id DESC`,
		tenantID, pq.Array(fingerprints)); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Fingerprint] = r
	}
	return out, nil
}

// UpdateGitHubLinkState records what a read of the item returned: title,
// state and reason, with last_synced_at now. updated_at moves only when
// something changed.
func (s *PGStore) UpdateGitHubLinkState(ctx context.Context, tenantID, id, title, state, reason string) (*GitHubLink, error) {
	if r := []rune(title); len(r) > maxStoredTitle {
		title = string(r[:maxStoredTitle])
	}
	var l GitHubLink
	err := s.db.GetContext(ctx, &l, `
		UPDATE issue_github_links SET
			updated_at = CASE WHEN title <> $3 OR state <> $4 OR state_reason <> $5 THEN NOW() ELSE updated_at END,
			title = $3, state = $4, state_reason = $5, last_synced_at = NOW()
		WHERE tenant_id = $1 AND id = $2::uuid
		RETURNING `+githubLinkColumns, tenantID, id, title, state, reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrGitHubLinkNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}
