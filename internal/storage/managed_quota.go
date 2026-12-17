package storage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// ErrQuotaUnavailable is safe to return without disclosing plan or database details.
var ErrQuotaUnavailable = errors.New("storage quota unavailable")

// ManagedQuotaConfig is installed at startup, only on a managed gateway.
// Instances is the final, explicit set of Hosting instance IDs. Lookup must
// resolve that exact active instance on the authoritative platform, honor ctx
// and never substitute an organization, default plan or stale fallback.
type ManagedQuotaConfig struct {
	ManagedGateway bool
	Instances      []string
	Lookup         func(ctx context.Context, instanceID string) (*tenant.Config, error)
}

type managedQuota struct {
	instances map[string]struct{}
	lookup    func(context.Context, string) (*tenant.Config, error)
}

// Writers construct independent lifecycles, including inside agent requests.
// Key by the underlying writer pool so existing and future wrappers share the
// same decision, without changing entitlement behavior on any other pool.
var managedQuotas sync.Map // *sql.DB -> *managedQuota

// RegisterManagedQuota must run once per distinct writer pool, before use.
// Call the returned function only after all users of the pool have stopped.
func RegisterManagedQuota(db *sqlx.DB, cfg ManagedQuotaConfig) (func(), error) {
	if !cfg.ManagedGateway || db == nil || db.DB == nil || cfg.Lookup == nil || len(cfg.Instances) == 0 {
		return nil, ErrQuotaUnavailable
	}
	q := &managedQuota{instances: make(map[string]struct{}, len(cfg.Instances)), lookup: cfg.Lookup}
	for _, id := range cfg.Instances {
		if parsed, err := uuid.Parse(id); err != nil || parsed == uuid.Nil || parsed.String() != id {
			return nil, ErrQuotaUnavailable
		}
		q.instances[id] = struct{}{}
	}
	pool := db.DB
	if _, loaded := managedQuotas.LoadOrStore(pool, q); loaded {
		return nil, errors.New("storage quota already registered on writer pool")
	}
	return func() { managedQuotas.CompareAndDelete(pool, q) }, nil
}

// ManagedQuotaCovers reports whether ordinary Storage writes for this
// instance on this writer pool enforce the shared plan limit. Private
// Hosting buckets add to the same counter, so a bucket must never be
// admitted for an instance whose ordinary Storage path is still uncapped.
func ManagedQuotaCovers(db *sqlx.DB, instanceID string) bool {
	return quotaFor(db, instanceID) != nil
}

// PlanStorageBytes is the one STORAGE_BYTES limit for the shared counter,
// used by ordinary Storage and by Hosting buckets alike. It requires exactly
// one explicit hard limit in the catalog plan; -1 alone means unlimited.
// Managed entitlements treat STORAGE_BYTES as display only, so the
// entitlement path never supplies this limit.
func PlanStorageBytes(tier string) (int64, error) {
	if strings.TrimSpace(tier) == "" {
		return 0, ErrQuotaUnavailable
	}
	catalog, err := plans.Embedded()
	if err != nil || catalog == nil {
		return 0, ErrQuotaUnavailable
	}
	plan, ok := catalog.GetPlan(tier)
	if !ok {
		return 0, ErrQuotaUnavailable
	}
	return storageLimit(plan.UsageLimits, -1)
}

func quotaFor(db *sqlx.DB, tenantID string) *managedQuota {
	if db == nil {
		return nil
	}
	v, ok := managedQuotas.Load(db.DB)
	if !ok {
		return nil
	}
	q := v.(*managedQuota)
	if _, ok := q.instances[tenantID]; !ok {
		return nil
	}
	return q
}

// CheckManagedQuotaScope fences an authorized writer that stores objects
// under an organization instead of the selected instance. Changing those
// objects' ownership would require an explicit migration. Existing reads
// and cleanup keep using the original owner.
func CheckManagedQuotaScope(db *sqlx.DB, storageTenant, instanceID string) error {
	if storageTenant != instanceID && (quotaFor(db, instanceID) != nil || quotaFor(db, storageTenant) != nil) {
		return ErrQuotaUnavailable
	}
	return nil
}

// A verified request can be carrying the owning organization as the
// Storage tenant. Do not silently send an opted-in instance to the legacy
// path. These hints can only deny admission, never select or grant a plan.
func admissionQuota(ctx context.Context, db *sqlx.DB, id string) (*managedQuota, error) {
	if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok && scope.OrganizationID == id {
		if err := CheckManagedQuotaScope(db, id, scope.InstanceID); err != nil {
			return nil, err
		}
	}
	if host, ok := contextkeys.HostSelectedTenantFromContext(ctx); ok && host.OrganizationID == id {
		if err := CheckManagedQuotaScope(db, id, host.InstanceID); err != nil {
			return nil, err
		}
	}
	if tc := tenant.ConfigFromContext(ctx); tc != nil && tc.OrganizationID == id {
		if err := CheckManagedQuotaScope(db, id, tc.InstanceID); err != nil {
			return nil, err
		}
	}
	return quotaFor(db, id), nil
}

// SharedQuotaEnabled checks the authorized Storage tenant, never a request
// parameter, hostname, organization ID or user role.
func (r *PostgresUploadLifecycle) SharedQuotaEnabled(tenantID string) bool {
	return r != nil && quotaFor(r.db, tenantID) != nil
}

// QuotaBytes resolves the same effective limit for the usage response as
// admission. Keep any stricter limit supplied by the original caller.
func (r *PostgresUploadLifecycle) QuotaBytes(ctx context.Context, tenantID string, current int64) (int64, error) {
	if r == nil {
		return current, nil
	}
	q, err := admissionQuota(ctx, r.db, tenantID)
	if err != nil {
		return 0, err
	}
	return q.limit(ctx, tenantID, storageauth.ActionUsageRead, current)
}

func (q *managedQuota) limit(ctx context.Context, id string, action storageauth.Action, current int64) (int64, error) {
	if q == nil {
		return current, nil
	}
	if _, err := storageauth.AuthorizeTenant(ctx, action, id); err != nil {
		return 0, err
	}
	if current < -1 || ctx.Err() != nil {
		return 0, ErrQuotaUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tc, err := q.lookup(ctx, id)
	if err != nil || ctx.Err() != nil || tc == nil || tc.InstanceID != id ||
		tc.OrganizationID == "" || tc.OrganizationID != strings.TrimSpace(tc.OrganizationID) || tc.Status != "active" ||
		tc.PausedAt != nil || tc.PausedReason != nil || tc.PlanTier == nil || *tc.PlanTier == "" {
		return 0, ErrQuotaUnavailable
	}
	if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok &&
		(scope.InstanceID != id || scope.OrganizationID != tc.OrganizationID) {
		return 0, ErrQuotaUnavailable
	}
	if host, ok := contextkeys.HostSelectedTenantFromContext(ctx); ok &&
		(host.InstanceID != id || host.OrganizationID != tc.OrganizationID) {
		return 0, ErrQuotaUnavailable
	}
	if attached := tenant.ConfigFromContext(ctx); attached != nil &&
		(attached.InstanceID != id || attached.OrganizationID != tc.OrganizationID ||
			attached.Status != "active" || attached.PausedAt != nil || attached.PausedReason != nil ||
			attached.PlanTier == nil || *attached.PlanTier != *tc.PlanTier) {
		return 0, ErrQuotaUnavailable
	}
	limit, err := PlanStorageBytes(*tc.PlanTier)
	if err != nil {
		return 0, err
	}
	if current == -1 || (limit >= 0 && limit < current) {
		current = limit
	}
	return current, nil
}

func storageLimit(limits []plans.UsageLimit, current int64) (int64, error) {
	found := false
	for _, limit := range limits {
		if limit.Type != "STORAGE_BYTES" {
			continue
		}
		if found || limit.IsAllowance() || limit.Value < -1 {
			return 0, ErrQuotaUnavailable
		}
		found = true
		if current == -1 || (limit.Value >= 0 && limit.Value < current) {
			current = limit.Value
		}
	}
	if !found {
		return 0, ErrQuotaUnavailable
	}
	return current, nil
}

// The existing quota helper treats every negative limit as unlimited.
// In shared mode zero disables even zero-byte uploads, and an explicit
// unlimited plan still cannot overflow the combined bigint counters.
func (q *managedQuota) check(u Usage, added, limit int64) error {
	if q != nil {
		if u.TotalBytes < 0 || u.ReservedBytes < 0 || u.ObjectCount < 0 || u.ReservedObjectCount < 0 ||
			added < 0 || limit < -1 || quotaExceeded(u.TotalBytes, u.ReservedBytes, added, math.MaxInt64) ||
			quotaExceeded(u.ObjectCount, u.ReservedObjectCount, 1, math.MaxInt64) {
			return ErrQuotaUnavailable
		}
	}
	if (q != nil && limit == 0) || quotaExceeded(u.TotalBytes, u.ReservedBytes, added, limit) {
		return &QuotaExceededError{
			LimitBytes: limit, CommittedBytes: u.TotalBytes, ReservedBytes: u.ReservedBytes, RequestedBytes: added,
		}
	}
	return nil
}

// Shared writers lock the upload and then the shared row. READ COMMITTED
// sees the winner after waiting on either row, including bucket reservations.
// No provider calls or platform lookups take place inside these transactions.
func (r *PostgresUploadLifecycle) begin(ctx context.Context, tenantID string) (context.Context, *sqlx.Tx, func(), error) {
	shared := r.SharedQuotaEnabled(tenantID)
	isolation := sql.LevelSerializable
	var cancel context.CancelFunc
	if shared {
		if _, err := storageauth.AuthorizeTenant(ctx, storageauth.ActionUsageUpdate, tenantID); err != nil {
			return nil, nil, nil, err
		}
		isolation = sql.LevelReadCommitted
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
	}
	tx, err := r.db.BeginTxx(ctx, &sql.TxOptions{Isolation: isolation})
	if err == nil && shared {
		err = database.SetTenantGUC(ctx, tx, tenantID)
	}
	finish := func() {
		if tx != nil {
			_ = tx.Rollback()
		}
		if cancel != nil {
			cancel()
		}
	}
	if err != nil {
		finish()
		return nil, nil, nil, err
	}
	return ctx, tx, finish, nil
}

// Only the first admission or an absent usage read needs this check. The
// newly inserted lifecycle row, if any, is still awaiting its first charge.
func verifyEmptyUsage(ctx context.Context, tx *sqlx.Tx, tenantID, newObjectID string) error {
	var charged bool
	err := tx.GetContext(ctx, &charged, `SELECT
		EXISTS (SELECT 1 FROM object_storage_uploads WHERE tenant_id=$1 AND id<>$2
			AND reservation_state IN ('reserved','committed')) OR
		EXISTS (SELECT 1 FROM object_storage_objects WHERE tenant_id=$1 AND deleted_at IS NULL) OR
		EXISTS (SELECT 1 FROM hosting_bucket_usage WHERE tenant_id=$1
			AND (bytes<>0 OR objects<>0 OR reserved_bytes<>0 OR reserved_objects<>0)) OR
		EXISTS (SELECT 1 FROM hosting_buckets WHERE tenant_id=$1
			AND (bytes<>0 OR objects<>0 OR reserved_bytes<>0 OR reserved_objects<>0))`,
		tenantID, newObjectID)
	if err != nil || charged {
		return ErrQuotaUnavailable
	}
	return nil
}
