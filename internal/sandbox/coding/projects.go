package coding

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
)

// Store is bound once to the authenticated instance. The wire contract has
// no tenant, instance, backend, or credential fields.
type Store struct {
	db    *sql.DB
	owner string
}

func New(db *sql.DB, owner string) *Store {
	return &Store{db: db, owner: owner}
}

// Serialize the short admission, edit and review transactions for an instance.
// Provider calls, execution and polling never hold an advisory lock.
func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	if s.owner == "" || s.db == nil {
		return ErrMissing
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sandbox-projects:' || $1,0))`, s.owner); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type scanner interface{ Scan(...any) error }

const projectCols = `p.id,p.name,p.head,v.version,v.digest,v.runner,v.test_path,v.saved_at`
const projects = ` FROM sandbox_coding_projects p JOIN sandbox_coding_versions v ON v.tenant_id=p.tenant_id AND v.project_id=p.id WHERE p.tenant_id=$1 `

func scanProject(row scanner, full bool) (Project, error) {
	var p Project
	var body []byte
	dest := []any{&p.ID, &p.Name, &p.Head, &p.Version, &p.Digest, &p.Runner, &p.TestPath, &p.SavedAt}
	if full {
		dest = append(dest, &body)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, ErrMissing
		}
		return p, err
	}
	if full {
		if err := json.Unmarshal(body, &p.Files); err != nil {
			return Project{}, err
		}
		src, err := p.Source.Canonical()
		if err != nil || digest(src) != p.Digest {
			return Project{}, ErrConflict
		}
		p.Source = src
	}
	return p, nil
}

func (s *Store) get(ctx context.Context, q queryer, id string, version int) (Project, error) {
	if !requestID.MatchString(id) || version < 0 || s.owner == "" {
		return Project{}, ErrMissing
	}
	return scanProject(q.QueryRowContext(ctx, `SELECT `+projectCols+`,v.files`+projects+`AND p.id=$2 AND v.version=COALESCE(NULLIF($3::integer,0),p.head)`, s.owner, id, version), true)
}

func (s *Store) Project(ctx context.Context, id string, version int) (Project, error) {
	return s.get(ctx, s.db, id, version)
}

func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	if s.owner == "" {
		return nil, ErrMissing
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectCols+projects+`AND v.version=p.head ORDER BY v.saved_at DESC,p.id`, s.owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Project
	for rows.Next() {
		p, err := scanProject(rows, false)
		if err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

type Save struct {
	RequestID, ProjectID, Name string
	BaseVersion                int
	Source
}

func (s *Store) Save(ctx context.Context, in Save) (Project, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !requestID.MatchString(in.RequestID) || (in.ProjectID == "") != (in.BaseVersion == 0) || in.BaseVersion < 0 ||
		in.Name == "" || !validText(in.Name, 80) || strings.ContainsAny(in.Name, "\r\n\t") {
		return Project{}, invalid("supply a name, request ID and current base version")
	}
	source, err := in.Source.Canonical()
	if err != nil {
		return Project{}, err
	}
	in.Source = source
	var p Project
	err = s.write(ctx, func(tx *sql.Tx) error {
		var id, fp string
		var v int
		fingerprint := digest(in)
		err := tx.QueryRowContext(ctx, `SELECT project_id,version,fingerprint FROM sandbox_coding_versions WHERE tenant_id=$1 AND request_id=$2`, s.owner, in.RequestID).Scan(&id, &v, &fp)
		if err == nil {
			if fp != fingerprint {
				return ErrConflict
			}
			p, err = s.get(ctx, tx, id, v)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id = in.ProjectID
		if id == "" {
			var count int
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sandbox_coding_projects WHERE tenant_id=$1`, s.owner).Scan(&count); err != nil {
				return err
			}
			if count >= 100 {
				return ErrQuota
			}
			id = uuid.NewString()
			if _, err = tx.ExecContext(ctx, `INSERT INTO sandbox_coding_projects(tenant_id,id,name,head) VALUES($1,$2,$3,1)`, s.owner, id, in.Name); err != nil {
				return err
			}
		} else {
			current, err := s.get(ctx, tx, id, 0)
			if err != nil {
				return err
			}
			if current.Name != in.Name || current.Head != in.BaseVersion {
				return ErrConflict
			}
		}
		p, err = s.appendVersion(ctx, tx, id, in.BaseVersion, source, in.RequestID, fingerprint)
		return err
	})
	return p, err
}

func (s *Store) appendVersion(ctx context.Context, tx *sql.Tx, id string, base int, src Source, request, fp string) (Project, error) {
	if base >= 500 {
		return Project{}, ErrQuota
	}
	if base != 0 {
		var next int
		err := tx.QueryRowContext(ctx, `UPDATE sandbox_coding_projects SET head=head+1 WHERE tenant_id=$1 AND id=$2 AND head=$3 RETURNING head`, s.owner, id, base).Scan(&next)
		if errors.Is(err, sql.ErrNoRows) {
			return Project{}, ErrConflict
		}
		if err != nil {
			return Project{}, err
		}
	}
	files, err := json.Marshal(src.Files)
	if err != nil {
		return Project{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_coding_versions(tenant_id,project_id,version,digest,runner,test_path,files,request_id,fingerprint)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, s.owner, id, base+1, digest(src), src.Runner, src.TestPath, string(files), request, fp)
	if err != nil {
		return Project{}, err
	}
	return s.get(ctx, tx, id, base+1)
}

func (s *Store) Delete(ctx context.Context, id string, head int) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		p, err := s.get(ctx, tx, id, 0)
		if err != nil {
			return err
		}
		if p.Head != head {
			return ErrConflict
		}
		if err = s.expire(ctx, tx); err != nil {
			return err
		}
		var active bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sandbox_coding_tasks WHERE tenant_id=$1 AND project_id=$2 AND status IN ('running','cancelling'))`, s.owner, id).Scan(&active); err != nil {
			return err
		}
		if active {
			return ErrBusy
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_coding_projects WHERE tenant_id=$1 AND id=$2 AND head=$3`, s.owner, id, head)
		return err
	})
}
