package v1

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Commit the marker separately, under the slug lock, before any external PUT.
// The transaction committing the matching pointer clears it. If that commit
// never happens, another gateway can restore the last committed manifest.
func (s *Server) markManifestWrite(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sites SET manifest_repair_at=now() WHERE id=$1`, id)
	return err
}

func (s *Server) ReconcileSiteManifests(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	var slugs []string
	if err := s.db.SelectContext(ctx, &slugs, `SELECT slug FROM sites WHERE manifest_repair_at IS NOT NULL ORDER BY manifest_repair_at LIMIT $1`, limit); err != nil {
		return 0, err
	}
	repaired := 0
	var failures error
	for _, slug := range slugs {
		err := s.withModerationProjectionLock(ctx, slug, func(locked context.Context) error {
			var row siteRow
			err := s.db.GetContext(locked, &row, `SELECT `+siteColumns+` FROM sites WHERE slug=$1 AND manifest_repair_at IS NOT NULL`, slug)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if err = s.repairSiteProjection(locked, &row); err != nil {
				return errors.Join(err, s.markManifestWrite(locked, row.ID))
			}
			if _, err = s.db.ExecContext(locked, `UPDATE sites SET manifest_repair_at=NULL WHERE id=$1`, row.ID); err != nil {
				return err
			}
			repaired++
			return nil
		})
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("repair %s: %w", slug, err))
		}
	}
	return repaired, failures
}
