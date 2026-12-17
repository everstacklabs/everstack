package projects

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"go.opentelemetry.io/otel/trace"

	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

type Store struct {
	Instances       Instances
	IssueTracer     trace.Tracer
	Accounts        *sqlx.DB
	DB              *sqlx.DB
	Domain          previewurl.Config
	LiveControlPort func(tenant, id string, port int) (bool, error)
	PushEnabled     func(tenant string) bool
	Guards          Guards
	Products        *Products
	Membership      []MembershipHook
}

var (
	ErrNotFound = errors.New("resource not found")
	ErrInvalid  = errors.New("invalid hosting request")
	ErrConflict = errors.New("name or resource already in use")
	ErrChanged  = errors.New("project changed, reload before editing")
	ErrLimit    = errors.New("project or component limit reached")
	ErrBusy     = errors.New("a deployment or replica is using this machine")
	validSlug   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,46}[a-z0-9]$`)
)

type Project struct {
	ID           string `json:"id" db:"project_id"`
	Slug         string `json:"slug" db:"project_slug"`
	Name         string `json:"name" db:"project_name"`
	Revision     int64  `json:"revision"`
	ProductionID string `json:"production_id" db:"production_id"`
	write        *projectWrite
}

// Only CreateTx and EditTx authorize child edits against this transaction's
// locked IDs. A project from a read or a different tenant must not suffice.
type projectWrite struct {
	tx                          *sqlx.Tx
	tenant, project, production string
}

func (p *Project) writable(tx *sqlx.Tx, tenant, environment string) bool {
	return p != nil && p.write != nil && p.ProductionID == environment &&
		*p.write == (projectWrite{tx, tenant, p.ID, environment})
}

type Page struct {
	Projects []Project `json:"projects"`
	Next     string    `json:"next,omitempty"`
}

const (
	pageSize     = 200
	projectLimit = 100
)

func validName(name string) bool {
	return len(name) > 0 && len(name) <= 96 && strings.TrimSpace(name) == name &&
		utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func validID(id string) bool {
	return id != "" && len(id) <= 255 && utf8.ValidString(id) && strings.IndexFunc(id, unicode.IsControl) < 0
}

func storeError(err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case errors.As(err, &pg) && pg.Code == "55P03":
		return ErrBusy
	case errors.As(err, &pg) && pg.Code == "23505":
		return ErrConflict
	}
	return err
}

func (s *Store) groupingTx(ctx context.Context, tenant string) (*sqlx.Tx, error) {
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err := LockGroupingTx(ctx, tx, tenant); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// BeginReservationTx opens a transaction for combined project, machine and
// database writes. Counts after an advisory lock wait must see the previous
// holder's commit, even if the caller already read a receipt or project.
func BeginReservationTx(ctx context.Context, db *sqlx.DB) (*sqlx.Tx, error) {
	return db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

// LockGroupingTx takes the exclusive tenant grouping lock before any project,
// capacity or machine locks. The timeout applies until the caller ends tx.
func LockGroupingTx(ctx context.Context, tx *sqlx.Tx, tenant string) error {
	if tx == nil || !validID(tenant) {
		return ErrInvalid
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return storeError(err)
	}
	_, err := tx.ExecContext(ctx, lockGrouping, tenant)
	return storeError(err)
}

func (s *Store) checkCreate(tenant, actor, slug, name string) error {
	if s.For(tenant) == nil {
		return ErrNotFound
	}
	if !validID(tenant) || !validID(actor) || (slug != "" && !validProjectSlug(slug)) || !validName(name) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) Create(ctx context.Context, tenant, actor, slug, name string) (Project, error) {
	if err := s.checkCreate(tenant, actor, slug, name); err != nil {
		return Project{}, err
	}
	tx, err := s.groupingTx(ctx, tenant)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	p, err := s.CreateTx(ctx, tx, tenant, actor, slug, name)
	if err != nil {
		return Project{}, err
	}
	p.write = nil
	return p, tx.Commit()
}

// CreateTx requires LockGroupingTx and an authorized caller. Place initial
// resources with the returned project in this transaction at revision 1.
func (s *Store) CreateTx(ctx context.Context, tx *sqlx.Tx, tenant, actor, slug, name string) (Project, error) {
	if err := s.checkCreate(tenant, actor, slug, name); err != nil {
		return Project{}, err
	}
	if tx == nil {
		return Project{}, ErrInvalid
	}
	slugs, err := projectSlugs(ctx, tx, tenant)
	if err != nil {
		return Project{}, err
	}
	if len(slugs) >= projectLimit {
		return Project{}, ErrLimit
	}
	if slug == "" {
		slug = availableProjectSlug(name, slugs)
	}
	p := Project{ID: uuid.NewString(), ProductionID: uuid.NewString(), Slug: slug, Name: name, Revision: 1}
	_, err = tx.ExecContext(ctx, `WITH project AS (
 INSERT INTO hosting_projects(tenant_id,id,slug,name,created_by) VALUES($1,$2,$3,$4,$5)
 RETURNING tenant_id,id)
 INSERT INTO hosting_environments(tenant_id,project_id,id,slug,name,kind)
 SELECT tenant_id,id,$6,'production','Production','production' FROM project`,
		tenant, p.ID, slug, name, actor, p.ProductionID)
	if err != nil {
		return Project{}, storeError(err)
	}
	p.write = &projectWrite{tx, tenant, p.ID, p.ProductionID}
	return p, nil
}

const projectSQL = `SELECT p.id AS project_id,p.name AS project_name,p.slug AS project_slug,p.revision,e.id AS production_id
 FROM hosting_projects p JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.id AND e.kind='production'
 WHERE p.tenant_id=$1`

func (s *Store) List(ctx context.Context, tenant, after string) (Page, error) {
	if s.For(tenant) == nil {
		return Page{}, ErrNotFound
	}
	if !validID(tenant) || (after != "" && !validSlug.MatchString(after)) {
		return Page{}, ErrInvalid
	}
	page := Page{Projects: []Project{}}
	if err := s.DB.SelectContext(ctx, &page.Projects, projectSQL+` AND p.slug>$2 ORDER BY p.slug LIMIT $3`, tenant, after, pageSize+1); err != nil {
		return Page{}, err
	}
	if len(page.Projects) > pageSize {
		page.Projects = page.Projects[:pageSize]
		page.Next = page.Projects[pageSize-1].Slug
	}
	return page, nil
}

// Locking the parent serializes the revision check with every child edit.
// A rejected edit rolls back the increment along with the grouping change.
func (s *Store) edit(ctx context.Context, tenant, id string, revision int64, change func(*sqlx.Tx, *Project) error) (Project, error) {
	if !validID(tenant) || !validID(id) || revision < 1 {
		return Project{}, ErrInvalid
	}
	tx, err := s.groupingTx(ctx, tenant)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	p, err := s.EditTx(ctx, tx, tenant, id, revision)
	if err != nil {
		return Project{}, err
	}
	if err = change(tx, &p); err != nil {
		return Project{}, storeError(err)
	}
	p.write = nil
	return p, tx.Commit()
}

// EditTx requires LockGroupingTx and an authorized caller. Lock and advance
// the project once for all child edits. Roll back tx if any edit fails.
func (s *Store) EditTx(ctx context.Context, tx *sqlx.Tx, tenant, id string, revision int64) (Project, error) {
	if s.For(tenant) == nil {
		return Project{}, ErrNotFound
	}
	if tx == nil || !validID(tenant) || !validID(id) || revision < 1 {
		return Project{}, ErrInvalid
	}
	var p Project
	if err := tx.GetContext(ctx, &p, projectSQL+` AND p.id=$2 FOR UPDATE OF p`, tenant, id); err != nil {
		return Project{}, storeError(err)
	}
	if p.Revision != revision {
		return Project{}, ErrChanged
	}
	if err := tx.GetContext(ctx, &p.Revision, `UPDATE hosting_projects SET revision=revision+1
 WHERE tenant_id=$1 AND id=$2 RETURNING revision`, tenant, id); err != nil {
		return Project{}, storeError(err)
	}
	p.write = &projectWrite{tx, tenant, p.ID, p.ProductionID}
	return p, nil
}

func (s *Store) Rename(ctx context.Context, tenant, id string, revision int64, slug, name string) (Project, error) {
	if s.For(tenant) == nil {
		return Project{}, ErrNotFound
	}
	if !validName(name) || (slug != "" && !validProjectSlug(slug)) {
		return Project{}, ErrInvalid
	}
	return s.edit(ctx, tenant, id, revision, func(tx *sqlx.Tx, p *Project) error {
		if slug != "" {
			p.Slug = slug
		} else if reservedProjectSlug(p.Slug) {
			slugs, err := projectSlugs(ctx, tx, tenant)
			if err != nil {
				return err
			}
			p.Slug = availableProjectSlug(name, slugs)
		}
		p.Name = name
		_, err := tx.ExecContext(ctx, `UPDATE hosting_projects SET name=$3,slug=$4 WHERE tenant_id=$1 AND id=$2`, tenant, id, p.Name, p.Slug)
		return err
	})
}

func (s *Store) Delete(ctx context.Context, tenant, id string, in Removal) error {
	if s.For(tenant) == nil {
		return ErrNotFound
	}
	_, err := s.edit(ctx, tenant, id, in.Revision, func(tx *sqlx.Tx, _ *Project) error {
		if err := s.checkRemoval(ctx, tx, in, RemovalCheck{Tenant: tenant, Project: id, WholeProject: true}); err != nil {
			return err
		}
		s.MembershipTx(ctx, tx, MembershipChange{Kind: MembershipProjectDeleted, Tenant: tenant, Project: id})
		_, err := tx.ExecContext(ctx, `DELETE FROM hosting_projects WHERE tenant_id=$1 AND id=$2`, tenant, id)
		return err
	})
	return err
}
