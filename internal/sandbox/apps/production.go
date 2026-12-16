package apps

import (
	"context"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

func (s *Service) beginWrite(ctx context.Context, tenant, id string, publish *projects.Publish, unpublish bool) (*sqlx.Tx, error) {
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err = s.Projects.CheckWrite(ctx, tx, tenant, id, publish, unpublish); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// Keep the DNS and HTTP probes outside transactions. A placement can land
// during either probe, so authorize again when recording the result.
func (s *Service) writeOrigin(ctx context.Context, tenant, id string, publish *projects.Publish, write func(sqlx.ExtContext) error) error {
	if s.Projects.For(tenant) == nil {
		return write(s.DB)
	}
	tx, err := s.beginWrite(ctx, tenant, id, publish, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = write(tx); err != nil {
		return err
	}
	return tx.Commit()
}
