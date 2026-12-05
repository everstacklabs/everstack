package serve

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
)

// Staff bans and organisation suspensions are written to the platform
// database by the services process (internal/moderation), which cannot
// reach the gateway database where API keys and SSH keys live. The managed
// gateway sees both, so it closes the gap twice, as it does for deleted
// instances (deleted_instance_keys.go):
//
//   - tenantlive.Moderated refuses a banned user's or a suspended
//     organisation's key at auth time, from a snapshot refreshed every 30
//     seconds (cache hits included);
//   - this sweep revokes those keys and deletes the SSH keys in the gateway
//     database every minute, so they stay dead whatever happens to the
//     platform database later. Unbanning restores nothing.
//
// The statements are docs/runbooks/account-suspension.md 1.4 and 2.2: one per
// schema that has the table and every column the statement uses, so a key in
// an old per-instance schema is caught too and a schema frozen at an older
// migration is skipped (and logged) rather than failing the rest. Unlike
// revokeDeletedInstanceKeys, which updates only the api_keys its search path
// resolves, this walks every schema, as the runbook does.

const moderationSnapshotInterval = 30 * time.Second

// moderationSweepResult counts what one sweep changed.
type moderationSweepResult struct {
	RevokedKeys    int64
	DeletedSSHKeys int64
	// Skipped lists schema.table pairs missing a column a statement needs.
	Skipped []string
}

type schemaTable struct {
	Schema string `db:"table_schema"`
	Table  string `db:"table_name"`
	Cols   int    `db:"cols"`
}

// schemasWithColumns lists every schema with a base table named table,
// split by whether it has every one of columns.
func schemasWithColumns(ctx context.Context, db *sqlx.DB, table string, columns []string) (with, without []string, err error) {
	var rows []schemaTable
	if err := db.SelectContext(ctx, &rows, `
		SELECT t.table_schema, t.table_name,
		       (SELECT count(*) FROM information_schema.columns c
		         WHERE c.table_schema = t.table_schema AND c.table_name = t.table_name
		           AND c.column_name = ANY($2::text[])) AS cols
		  FROM information_schema.tables t
		 WHERE t.table_name = $1 AND t.table_type = 'BASE TABLE'
		 ORDER BY t.table_schema`, table, pq.Array(columns)); err != nil {
		return nil, nil, fmt.Errorf("list %s tables: %w", table, err)
	}
	for _, r := range rows {
		if r.Cols == len(columns) {
			with = append(with, r.Schema)
		} else {
			without = append(without, r.Schema+"."+r.Table)
		}
	}
	return with, without, nil
}

// sweepStatement runs stmt (with %s for the quoted schema) in every schema
// that has table with columns; args are bound as given.
func sweepStatement(ctx context.Context, db *sqlx.DB, table string, columns []string, stmt string, args ...interface{}) (int64, []string, error) {
	schemas, skipped, err := schemasWithColumns(ctx, db, table, columns)
	if err != nil {
		return 0, nil, err
	}
	var (
		total int64
		errs  error
	)
	for _, schema := range schemas {
		res, err := db.ExecContext(ctx, fmt.Sprintf(stmt, pq.QuoteIdentifier(schema)), args...)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s.%s: %w", schema, table, err))
			continue
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, skipped, errs
}

// revokeModeratedKeys revokes the API keys and deletes the SSH keys of
// banned users and suspended organisations. Idempotent.
func revokeModeratedKeys(ctx context.Context, platformDB, gatewayDB *sqlx.DB) (moderationSweepResult, error) {
	var r moderationSweepResult
	targets, err := tenantlive.LoadModerationTargets(ctx, platformDB)
	if err != nil {
		return r, err
	}
	var errs error
	add := func(n int64, skipped []string, err error, dst *int64) {
		*dst += n
		r.Skipped = append(r.Skipped, skipped...)
		errs = errors.Join(errs, err)
	}

	// Bans (runbook 1.4): the user's keys in every organisation, and their
	// SSH keys.
	if principals := targets.BannedPrincipals; len(principals) > 0 {
		n, skipped, err := sweepStatement(ctx, gatewayDB, "api_keys",
			[]string{"user_id", "revoked", "revoked_at", "updated_at"},
			`UPDATE %s.api_keys SET revoked = TRUE, revoked_at = NOW(), updated_at = NOW()
			  WHERE NOT COALESCE(revoked, FALSE) AND user_id::text = ANY($1::text[])`,
			pq.Array(principals))
		add(n, skipped, err, &r.RevokedKeys)
		n, skipped, err = sweepStatement(ctx, gatewayDB, "user_ssh_keys", []string{"user_id"},
			`DELETE FROM %s.user_ssh_keys WHERE user_id::text = ANY($1::text[])`, pq.Array(principals))
		add(n, skipped, err, &r.DeletedSSHKeys)
	}

	// Suspensions (runbook 2.2): managed keys carry the instance id in
	// instance_id or org_id, others carry the organisation id. SSH keys are
	// per instance (tenant_id is the instance id).
	if len(targets.SuspendedOrganizations) > 0 || len(targets.SuspendedInstances) > 0 {
		tenants := append(append([]string{}, targets.SuspendedOrganizations...), targets.SuspendedInstances...)
		n, skipped, err := sweepStatement(ctx, gatewayDB, "api_keys",
			[]string{"org_id", "instance_id", "revoked", "revoked_at", "updated_at"},
			`UPDATE %s.api_keys SET revoked = TRUE, revoked_at = NOW(), updated_at = NOW()
			  WHERE NOT COALESCE(revoked, FALSE)
			    AND (org_id::text = ANY($1::text[]) OR instance_id::text = ANY($2::text[]))`,
			pq.Array(tenants), pq.Array(targets.SuspendedInstances))
		add(n, skipped, err, &r.RevokedKeys)
		if len(targets.SuspendedInstances) > 0 {
			n, skipped, err = sweepStatement(ctx, gatewayDB, "user_ssh_keys", []string{"tenant_id"},
				`DELETE FROM %s.user_ssh_keys WHERE tenant_id::text = ANY($1::text[])`,
				pq.Array(targets.SuspendedInstances))
			add(n, skipped, err, &r.DeletedSSHKeys)
		}
	}
	return r, errs
}

// startModerationKeyGuard installs the auth-time check, refreshes its
// snapshot every 30 seconds and runs the revoke sweep every interval until
// ctx ends. Managed gateways only: self-hosted gateways have no platform
// database and refuse nothing.
func startModerationKeyGuard(ctx context.Context, platformDB, gatewayDB *sqlx.DB, interval time.Duration) {
	if platformDB == nil || gatewayDB == nil {
		return
	}
	snapshot := tenantlive.NewModerationSnapshot(platformDB, gatewayDB)
	refresh := func() {
		refreshCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := snapshot.Refresh(refreshCtx); err != nil {
			logger.WithError(err).Warn("tenantlive: moderation snapshot refresh failed; keeping the last one")
		}
	}
	refresh()
	tenantlive.SetModerationCheck(snapshot.Refused)

	lastSkipped := ""
	sweep := func() {
		sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		r, err := revokeModeratedKeys(sweepCtx, platformDB, gatewayDB)
		if err != nil {
			logger.WithError(err).Warn("api keys: moderation revoke sweep failed; retrying next sweep")
		}
		// Logged when the set changes, not every minute.
		if skipped := fmt.Sprint(r.Skipped); len(r.Skipped) > 0 && skipped != lastSkipped {
			logger.WithFields("tables", skipped).Warn("api keys: moderation sweep skipped tables missing a column; check them by hand")
			lastSkipped = skipped
		}
		if r.RevokedKeys > 0 || r.DeletedSSHKeys > 0 {
			logger.WithFields("revoked_keys", r.RevokedKeys, "deleted_ssh_keys", r.DeletedSSHKeys).
				Info("api keys: revoked keys of banned users and suspended organizations")
		}
	}

	go func() {
		snapshotTicker := time.NewTicker(moderationSnapshotInterval)
		sweepTicker := time.NewTicker(interval)
		defer snapshotTicker.Stop()
		defer sweepTicker.Stop()
		sweep()
		for {
			select {
			case <-ctx.Done():
				return
			case <-snapshotTicker.C:
				refresh()
			case <-sweepTicker.C:
				sweep()
			}
		}
	}()
}
