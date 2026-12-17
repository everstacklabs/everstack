package storage

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/storageauth"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func managedConfig(id, tier string) *tenant.Config {
	return &tenant.Config{InstanceID: id, OrganizationID: "org", Status: "active", PlanTier: &tier}
}

func TestManagedQuotaRegistration(t *testing.T) {
	pool, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	db := sqlx.NewDb(pool, "sqlmock")
	alias := sqlx.NewDb(pool, "other-wrapper")
	ordinary := NewPostgresUploadLifecycle(alias)
	id := uuid.NewString()
	other := uuid.NewString()
	ctx := storageauth.WithSystemPrincipal(t.Context(), id)
	calls := 0
	cfg := ManagedQuotaConfig{
		ManagedGateway: true, Instances: []string{id},
		Lookup: func(ctx context.Context, got string) (*tenant.Config, error) {
			calls++
			require.Equal(t, id, got)
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.LessOrEqual(t, time.Until(deadline), 2*time.Second)
			return managedConfig(got, "free"), nil
		},
	}
	for _, ids := range [][]string{nil, {""}, {"*"}, {id, "*"}, {uuid.Nil.String()}, {" " + id}, {strings.ReplaceAll(id, "-", "")}} {
		bad := cfg
		bad.Instances = ids
		_, err := RegisterManagedQuota(db, bad)
		require.ErrorIs(t, err, ErrQuotaUnavailable)
	}
	_, err = RegisterManagedQuota(nil, cfg)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	selfHosted := cfg
	selfHosted.ManagedGateway = false
	_, err = RegisterManagedQuota(db, selfHosted)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	bad := cfg
	bad.Lookup = nil
	_, err = RegisterManagedQuota(db, bad)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	require.False(t, ordinary.SharedQuotaEnabled(id))
	remove, err := RegisterManagedQuota(db, cfg)
	require.NoError(t, err)
	t.Cleanup(remove)
	_, err = RegisterManagedQuota(alias, cfg)
	require.Error(t, err)
	cfg.Instances[0] = other // altering the caller's slice must not change a running policy
	require.True(t, ordinary.SharedQuotaEnabled(id))
	require.False(t, ordinary.SharedQuotaEnabled(other))
	limit, err := ordinary.QuotaBytes(ctx, other, -1)
	require.NoError(t, err)
	require.EqualValues(t, -1, limit)
	require.Zero(t, calls)
	org := storageauth.WithSystemPrincipal(t.Context(), "org")
	for _, scoped := range []context.Context{
		contextkeys.WithRequestInstanceScope(org, contextkeys.RequestInstanceScope{InstanceID: id, OrganizationID: "org"}),
		contextkeys.WithHostSelectedTenant(org, contextkeys.RequestInstanceScope{InstanceID: id, OrganizationID: "org"}),
		tenant.WithConfig(org, managedConfig(id, "free")),
	} {
		_, err := ordinary.QuotaBytes(scoped, "org", -1)
		require.ErrorIs(t, err, ErrQuotaUnavailable)
		_, _, err = ordinary.Initiate(scoped, InitiateUploadParams{TenantID: "org", ObjectID: "id", Key: "key", Filename: "file", IdempotencyKey: "k", RequestFingerprint: "f", QuotaBytes: -1})
		require.ErrorIs(t, err, ErrQuotaUnavailable)
		require.ErrorIs(t, NewQuotaEnforcer(db).CheckQuota(scoped, "org", 1, -1), ErrQuotaUnavailable)
	}
	require.Zero(t, calls)
	limit, err = ordinary.QuotaBytes(ctx, id, -1)
	require.NoError(t, err)
	require.EqualValues(t, 524288000, limit)
	require.Equal(t, 1, calls)
	enforcer := NewQuotaEnforcer(db)
	require.ErrorIs(t, enforcer.IncrementUsage(ctx, id, 1), ErrInvalidUploadState)
	require.ErrorIs(t, enforcer.DecrementUsage(ctx, id, 1), ErrInvalidUploadState)
	_, err = ordinary.QuotaBytes(storageauth.WithSystemPrincipal(t.Context(), other), id, -1)
	require.ErrorIs(t, err, storageauth.ErrPermissionDenied)
	_, err = ordinary.QuotaBytes(t.Context(), id, -1)
	require.ErrorIs(t, err, storageauth.ErrUnauthenticated)
	require.Equal(t, 1, calls)
	remove()
	require.False(t, ordinary.SharedQuotaEnabled(id))
	removeOther, err := RegisterManagedQuota(db, cfg)
	require.NoError(t, err)
	t.Cleanup(removeOther)
	remove() // stale cleanup cannot remove a later registration
	require.True(t, ordinary.SharedQuotaEnabled(other))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestManagedQuotaEvidence(t *testing.T) {
	id := uuid.NewString()
	ctx := storageauth.WithSystemPrincipal(t.Context(), id)
	for _, test := range []struct {
		name string
		edit func(*tenant.Config)
	}{
		{"instance", func(cfg *tenant.Config) { cfg.InstanceID = uuid.NewString() }},
		{"org", func(cfg *tenant.Config) { cfg.OrganizationID = "" }},
		{"bad org", func(cfg *tenant.Config) { cfg.OrganizationID = "org " }},
		{"inactive", func(cfg *tenant.Config) { cfg.Status = "stopped" }},
		{"paused", func(cfg *tenant.Config) { cfg.PausedAt = new(time.Time) }},
		{"pause reason", func(cfg *tenant.Config) { reason := "over_limit_choice"; cfg.PausedReason = &reason }},
		{"missing", func(cfg *tenant.Config) { cfg.PlanTier = nil }},
		{"empty", func(cfg *tenant.Config) { *cfg.PlanTier = "" }},
		{"unknown", func(cfg *tenant.Config) { *cfg.PlanTier = "enterprise " }},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := &managedQuota{lookup: func(context.Context, string) (*tenant.Config, error) {
				cfg := managedConfig(id, "free")
				test.edit(cfg)
				return cfg, nil
			}}
			_, err := q.limit(ctx, id, storageauth.ActionUsageRead, -1)
			require.ErrorIs(t, err, ErrQuotaUnavailable)
		})
	}
	q := &managedQuota{lookup: func(context.Context, string) (*tenant.Config, error) {
		return managedConfig(id, "enterprise"), nil
	}}
	for _, conflict := range []context.Context{
		tenant.WithConfig(ctx, managedConfig(id, "free")),
		contextkeys.WithHostSelectedTenant(ctx, contextkeys.RequestInstanceScope{InstanceID: id, OrganizationID: "foreign"}),
		tenant.WithConfig(ctx, managedConfig(uuid.NewString(), "enterprise")),
		contextkeys.WithRequestInstanceScope(ctx, contextkeys.RequestInstanceScope{InstanceID: id, OrganizationID: "other"}),
		contextkeys.WithRequestInstanceScope(ctx, contextkeys.RequestInstanceScope{InstanceID: uuid.NewString(), OrganizationID: "org"}),
	} {
		_, err := q.limit(conflict, id, storageauth.ActionUsageRead, -1)
		require.ErrorIs(t, err, ErrQuotaUnavailable)
	}
	for _, existing := range []int64{-1, 0, 123} {
		limit, err := q.limit(ctx, id, storageauth.ActionUsageRead, existing)
		require.NoError(t, err)
		require.Equal(t, existing, limit)
	}
	_, err := q.limit(ctx, id, storageauth.ActionUsageRead, -2)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	q.lookup = func(context.Context, string) (*tenant.Config, error) {
		return managedConfig(id, "enterprise"), errors.New("private diagnosis")
	}
	_, err = q.limit(ctx, id, storageauth.ActionUsageRead, -1)
	require.Equal(t, ErrQuotaUnavailable, err)
	q.lookup = func(context.Context, string) (*tenant.Config, error) { return nil, nil }
	_, err = q.limit(ctx, id, storageauth.ActionUsageRead, -1)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = q.limit(cancelled, id, storageauth.ActionUsageRead, -1)
	require.ErrorIs(t, err, ErrQuotaUnavailable)
}

func TestManagedQuotaCatalogLimits(t *testing.T) {
	storage := plans.UsageLimit{Type: "STORAGE_BYTES", Value: 10}
	for _, limits := range [][]plans.UsageLimit{
		nil, {{Type: "HOSTING_STORAGE_BYTES", Value: -1}},
		{{Type: "STORAGE_BYTES", Value: -2}}, {storage, storage},
		{{Type: "STORAGE_BYTES", Value: -1, Billing: "allowance"}},
	} {
		_, err := storageLimit(limits, -1)
		require.ErrorIs(t, err, ErrQuotaUnavailable)
	}
	for _, test := range []struct{ catalog, existing, want int64 }{
		{-1, -1, -1}, {-1, 1, 1}, {1, -1, 1}, {0, -1, 0}, {123, 0, 0}, {1, 2, 1}, {2, 1, 1},
	} {
		storage.Value = test.catalog
		got, err := storageLimit([]plans.UsageLimit{storage}, test.existing)
		require.NoError(t, err)
		require.Equal(t, test.want, got)
	}
	q := new(managedQuota)
	var quota *QuotaExceededError
	require.ErrorAs(t, q.check(Usage{}, 0, 0), &quota)
	require.NoError(t, q.check(Usage{}, 0, 1))
	require.NoError(t, q.check(Usage{TotalBytes: math.MaxInt64 - 2, ReservedBytes: 1}, 1, -1))
	require.ErrorIs(t, q.check(Usage{TotalBytes: math.MaxInt64 - 2, ReservedBytes: 1}, 2, -1), ErrQuotaUnavailable)
	require.ErrorIs(t, q.check(Usage{ObjectCount: math.MaxInt64}, 0, -1), ErrQuotaUnavailable)
	require.ErrorIs(t, q.check(Usage{ReservedBytes: -1}, 1, -1), ErrQuotaUnavailable)
}
