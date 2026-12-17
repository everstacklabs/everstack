package projects

import (
	"context"
	"encoding/json"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/moderation"
	"github.com/jmoiron/sqlx"
)

// SiteProduct is the entire public projection. In particular there are no
// file paths, manifest keys, access settings, owners or claim data.
type SiteProduct struct {
	Slug            string     `json:"slug"`
	Status          string     `json:"status"`
	CurrentVersion  *int32     `json:"current_version,omitempty"`
	FileCount       int32      `json:"file_count"`
	TotalBytes      int64      `json:"total_bytes"`
	LastPublishedAt *time.Time `json:"last_published_at,omitempty"`
	URL             string     `json:"url,omitempty"`
}

// Compare the indexed typed tenant column with the instance UUID. There is
// deliberately no organization fallback and no claim-in-progress visibility.
const eligibleSite = `s.tenant_id=$1::text::uuid AND s.status IN ('active','disabled')
 AND s.claim_token_hash IS NULL AND (s.expires_at IS NULL OR s.expires_at>statement_timestamp())
 AND s.slug ~ '^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$'
 AND s.id<>'00000000-0000-0000-0000-000000000000'::uuid`

const siteState = `CASE WHEN s.kill_switch OR s.status='disabled' THEN 'disabled' ELSE 'active' END`

const siteRows = `SELECT s.id,s.created_at,s.slug AS name,` + siteState + ` AS status,
 jsonb_build_object('slug',s.slug,'status',` + siteState + `,'current_version',s.current_version,
  'file_count',s.file_count,'total_bytes',s.total_bytes,'last_published_at',s.last_published_at,
  'servable',s.status='active' AND NOT s.kill_switch AND s.access='public'
   AND s.manifest_repair_at IS NULL AND s.last_published_at IS NOT NULL
   AND s.manifest_key='sites/'||s.slug||'/manifest.json'
   AND EXISTS (SELECT 1 FROM site_versions v WHERE v.site_id=s.id AND v.version=s.current_version
    AND v.status='finalized' AND v.retire_requested_at IS NULL AND v.manifest_key=s.manifest_key)
   AND (s.moderation_generation=0 OR EXISTS (SELECT 1 FROM site_moderation_actions m
    WHERE m.site_id=s.id AND m.generation=s.moderation_generation AND m.action='restore' AND m.status='applied'))
 ) AS summary FROM sites s WHERE ` + eligibleSite

// RegisterSites is called by the native Sites server when installing its
// Production checks. The server owns address construction and delivery state.
func (p *Products) RegisterSites(db *sqlx.DB, instances Instances, publicURL func(string) string) error {
	return p.register(db, productSource{
		kind: "site", instances: instances, rows: siteRows, lock: lockSite,
		decode: func(raw []byte) (any, error) {
			var v struct {
				SiteProduct
				Servable bool `json:"servable"`
			}
			if err := json.Unmarshal(raw, &v); err != nil {
				return nil, errAccessUnavailable
			}
			if v.LastPublishedAt != nil {
				at := v.LastPublishedAt.UTC()
				v.LastPublishedAt = &at
			}
			if v.Servable && publicURL != nil {
				v.URL = publicURL(v.Slug)
			}
			return v.SiteProduct, nil
		},
	})
}

func lockSite(ctx context.Context, tx *sqlx.Tx, instance, id string) (time.Time, error) {
	var slug string
	var created time.Time
	err := tx.QueryRowContext(ctx, `SELECT s.slug,s.created_at FROM sites s WHERE `+eligibleSite+` AND s.id=$2 FOR SHARE NOWAIT`,
		instance, id).Scan(&slug, &created)
	if err != nil {
		return time.Time{}, storeError(err)
	}
	// The row lock stabilizes slug and incarnation. Refuse a writer already
	// projecting this slug without queuing behind object or edge I/O.
	locked, err := moderation.TryProjectionLockTx(ctx, tx, slug)
	if err != nil {
		return time.Time{}, storeError(err)
	}
	if !locked {
		return time.Time{}, ErrBusy
	}
	return created, nil
}
