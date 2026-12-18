package v1

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/everstacklabs/everstack/internal/hosting"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
)

const versionPageSize = 25

func (s *Server) ListSiteVersions(ctx context.Context, req *connect.Request[pb.ListSiteVersionsRequest]) (*connect.Response[pb.ListSiteVersionsResponse], error) {
	if err := s.readyFor(ctx, "sites.read"); err != nil {
		return nil, err
	}
	site, err := s.requireOwnedSite(ctx, req.Msg.Slug)
	if err != nil {
		return nil, err
	}
	if req.Msg.BeforeVersion < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid version cursor"))
	}
	rows, err := s.db.QueryContext(ctx, `SELECT v.version,v.total_bytes,v.file_count,v.finalized_at,v.retire_requested_at IS NOT NULL
 FROM site_versions v WHERE v.site_id=$1 AND v.status='finalized' AND ($2=0 OR v.version<$2)
 ORDER BY v.version DESC LIMIT $3`, site.ID, req.Msg.BeforeVersion, versionPageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &pb.ListSiteVersionsResponse{}
	if site.CurrentVersion != nil {
		out.CurrentVersion = *site.CurrentVersion
	}
	for rows.Next() {
		if len(out.Versions) == versionPageSize {
			out.NextBeforeVersion = out.Versions[versionPageSize-1].Version
			break
		}
		v := &pb.SiteVersion{}
		var at sql.NullTime
		if err := rows.Scan(&v.Version, &v.TotalBytes, &v.FileCount, &at, &v.DeletionPending); err != nil {
			return nil, err
		}
		if at.Valid {
			v.FinalizedAt = timestamppb.New(at.Time)
		}
		out.Versions = append(out.Versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

func versionConflict() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("the site or version is no longer eligible, refresh deployment history"))
}

func (s *Server) RollbackSite(ctx context.Context, req *connect.Request[pb.RollbackSiteRequest]) (*connect.Response[pb.RollbackSiteResponse], error) {
	if err := s.readyFor(ctx, "sites.write"); err != nil {
		return nil, err
	}
	r := req.Msg
	site, err := s.requireOwnedSite(ctx, r.Slug)
	if err != nil {
		return nil, err
	}
	if r.Version <= 0 || r.ExpectedCurrentVersion <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("version and expected_current_version are required"))
	}
	eligible := func(row *siteRow) bool {
		return row.ID == site.ID && row.Status == "active" && !row.KillSwitch && row.CurrentVersion != nil && *row.CurrentVersion == r.ExpectedCurrentVersion && r.Version != r.ExpectedCurrentVersion && (row.ExpiresAt == nil || row.ExpiresAt.After(time.Now()))
	}
	if !eligible(site) {
		return nil, versionConflict()
	}

	// Verify immutable objects outside the projection lock. Re-check ownership,
	// the current pointer and the candidate under that lock before switching.
	var versionID string
	var count int
	var total int64
	err = s.db.QueryRowContext(ctx, `SELECT id,file_count,total_bytes FROM site_versions
 WHERE site_id=$1 AND version=$2 AND status='finalized' AND retire_requested_at IS NULL`, site.ID, r.Version).Scan(&versionID, &count, &total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, versionConflict()
	}
	if err != nil {
		return nil, err
	}
	var files []siteFileRow
	if err = s.db.SelectContext(ctx, &files, `SELECT path,r2_key,content_type,size_bytes,sha256 FROM site_files WHERE version_id=$1 ORDER BY path`, versionID); err != nil {
		return nil, err
	}
	var size int64
	for _, f := range files {
		if f.R2Key != hosting.ObjectKey(site.Slug, r.Version, f.Path) {
			return nil, versionConflict()
		}
		size += f.SizeBytes
	}
	if count != len(files) || total != size {
		return nil, versionConflict()
	}
	if err = s.verifyFiles(ctx, files); err != nil {
		return nil, err
	}
	var updated *siteRow
	attempted := false
	err = s.withModerationProjectionLock(ctx, site.Slug, func(locked context.Context) error {
		current, err := s.requireOwnedSite(locked, site.Slug)
		if err != nil {
			return err
		}
		if !eligible(current) {
			return versionConflict()
		}
		if err := s.checkPlacement(locked, current, "write"); err != nil {
			return err
		}
		if err = s.markManifestWrite(locked, current.ID); err != nil {
			return err
		}
		tx, err := s.db.BeginTxx(locked, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var published time.Time
		err = tx.QueryRowContext(locked, `UPDATE sites SET current_version=$2, total_bytes=$3, file_count=$4,
    last_published_at=NOW(),updated_at=NOW(),manifest_repair_at=NULL
    WHERE id=$1 AND current_version=$5 AND status='active' AND NOT kill_switch
    AND EXISTS (SELECT 1 FROM site_versions WHERE id=$6 AND site_id=$1 AND version=$2 AND status='finalized' AND retire_requested_at IS NULL)
    RETURNING last_published_at`, site.ID, r.Version, total, count, r.ExpectedCurrentVersion, versionID).Scan(&published)
		if errors.Is(err, sql.ErrNoRows) {
			return versionConflict()
		}
		if err != nil {
			return err
		}
		// Superseded uploads stay charged until their signed PUTs have expired.
		if _, err = tx.ExecContext(locked, `UPDATE site_versions SET retire_requested_at=NOW() WHERE site_id=$1 AND status='pending'`, site.ID); err != nil {
			return err
		}
		current.CurrentVersion = &r.Version
		current.FileCount = int32(count)
		current.TotalBytes = total
		current.LastPublishedAt = &published
		attempted = true
		if err = s.rewriteManifestWith(locked, tx, current); err != nil {
			return connect.NewError(connect.CodeUnavailable, errors.New("could not switch the site manifest"))
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		updated = current
		return nil
	})
	if err != nil {
		if attempted {
			if repairErr := s.repairFailedActivation(ctx, site.Slug); repairErr != nil {
				slog.Warn("hosting: rollback repair queued", "slug", site.Slug, "error", repairErr)
			}
		}
		return nil, err
	}
	if err := s.purger.PurgeSlug(ctx, site.Slug); err != nil {
		slog.Warn("hosting: rollback purge failed", "slug", site.Slug, "error", err)
	}
	return connect.NewResponse(&pb.RollbackSiteResponse{Site: s.toProto(updated)}), nil
}

// Deletion is explicit and durable. The cleanup worker waits out signed
// uploads and keeps counting storage until every object is removed.
func (s *Server) DeleteSiteVersion(ctx context.Context, req *connect.Request[pb.DeleteSiteVersionRequest]) (*connect.Response[pb.DeleteSiteVersionResponse], error) {
	if err := s.readyFor(ctx, "sites.delete"); err != nil {
		return nil, err
	}
	site, err := s.requireOwnedSite(ctx, req.Msg.Slug)
	if err != nil {
		return nil, err
	}
	if req.Msg.Version <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("version is required"))
	}
	err = s.withModerationProjectionLock(ctx, site.Slug, func(locked context.Context) error {
		if err := s.checkPlacement(locked, site, "delete"); err != nil {
			return err
		}
		result, err := s.db.ExecContext(locked, `UPDATE site_versions v SET retire_requested_at=COALESCE(v.retire_requested_at,now())
  FROM sites s WHERE v.site_id=s.id AND s.id=$1 AND s.tenant_id=$2 AND v.version=$3 AND v.status='finalized'
  AND s.current_version<>v.version AND s.status='active' AND NOT s.kill_switch`, site.ID, *site.TenantID, req.Msg.Version)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return versionConflict()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.DeleteSiteVersionResponse{}), nil
}
