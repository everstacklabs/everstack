package appservices

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/stretchr/testify/require"
)

type driver struct {
	last    Resource
	request string
	err     error
}

func (d *driver) Prepare(_ context.Context, r Resource) (string, error) {
	d.request = "prepare"
	d.last = r
	return "volume-" + r.ID, d.err
}

func (d *driver) Ensure(_ context.Context, r Resource) (bool, error) {
	d.request = "ensure"
	d.last = r
	return true, d.err
}
func (d *driver) Suspend(_ context.Context, r Resource) (bool, error) {
	d.request = "suspend"
	d.last = r
	return true, d.err
}
func (d *driver) Delete(_ context.Context, r Resource) (bool, error) {
	d.request = "delete"
	d.last = r
	return true, d.err
}
func (d *driver) Dial(context.Context, Resource) (net.Conn, error) {
	return nil, errors.New("no connection")
}

func fixture(t *testing.T) (*Manager, *driver) {
	t.Helper()
	db := pgscratch.New(t, "appservices")
	read := func(name string) string {
		b, err := os.ReadFile("../../" + name)
		require.NoError(t, err)
		return string(b)
	}
	pgscratch.MustExec(t, db, read("orchestrator/sandbox/testdata/sandbox_instances.sql"))
	dirs := []string{"sandbox_apps_20261212000200", "sandbox_app_releases_20261212000300", "sandbox_app_environments_20261213180000", "sandbox_app_services_20261213182000"}
	for _, dir := range dirs {
		pgscratch.MustExec(t, db, read("database/migrations/sql/postgres/"+dir+"/up.sql"))
	}
	t.Cleanup(func() {
		for i := len(dirs) - 1; i >= 2; i-- {
			pgscratch.MustExec(t, db, read("database/migrations/sql/postgres/"+dirs[i]+"/down.sql"))
		}
	})
	c, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("k", 32)}, "", false)
	require.NoError(t, err)
	d := &driver{}
	return &Manager{DB: db, Cipher: c, Driver: d, Tenant: "one", Limit: 2, StorageGiB: 1, Authorize: func(context.Context, string, Action) bool { return true }, CheckAccess: func(context.Context, string) (bool, error) { return true, nil }}, d
}

func TestPGServiceLifecycle(t *testing.T) {
	m, d := fixture(t)
	ctx := t.Context()
	cycle := func(want string) {
		t.Helper()
		d.request = ""
		pgscratch.MustExec(t, m.DB, `UPDATE sandbox_app_services SET next_check=now()`)
		ok, err := m.reconcile(ctx)
		require.NoError(t, err)
		require.True(t, ok)
		all, err := m.List(ctx, "one")
		require.NoError(t, err)
		if want == "" {
			require.Empty(t, all)
			return
		}
		require.Len(t, all, 1)
		require.Equal(t, want, all[0].Status)
	}
	for _, name := range []string{"-db", "db-", "db.temp", "db/test", "", strings.Repeat("b", 49)} {
		_, err := m.Create(ctx, "one", name, Postgres)
		require.ErrorIs(t, err, ErrInvalid)
	}
	_, err := m.Create(ctx, "other", "db", Postgres)
	require.ErrorIs(t, err, ErrForbidden)
	info, err := m.Create(ctx, "one", "db", Postgres)
	require.NoError(t, err)
	same, err := m.Create(ctx, "one", "db", Postgres)
	require.NoError(t, err)
	require.Equal(t, info.ID, same.ID)
	_, err = m.Create(ctx, "one", "db", Redis)
	require.ErrorIs(t, err, ErrConflict)
	cycle("provisioning")
	require.Equal(t, "prepare", d.request)
	require.Empty(t, d.last.VolumeUID)
	var pinned string
	require.NoError(t, m.DB.Get(&pinned, "SELECT volume_uid FROM sandbox_app_services"))
	require.Equal(t, "volume-"+info.ID, pinned)
	cycle("ready")
	require.Equal(t, pinned, d.last.VolumeUID)
	require.Equal(t, "ensure", d.request)
	pass := d.last.Password
	require.Len(t, pass, 64)
	var sealed string
	require.NoError(t, m.DB.GetContext(ctx, &sealed, `SELECT credential FROM sandbox_app_services`))
	out, err := json.Marshal([]any{info, d.last})
	require.NoError(t, err)
	require.NotContains(t, sealed+string(out), pass)
	for _, ref := range [][3]string{{"one", info.ID, Redis}, {"two", info.ID, Postgres}, {"one", "wrong", Postgres}} {
		_, err = m.open(ref[0], ref[1], ref[2], sealed)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	check := m.CheckAccess
	m.CheckAccess = func(context.Context, string) (bool, error) { return false, errors.New("timeout") }
	cycle("error")
	require.Empty(t, d.request)
	m.CheckAccess = func(context.Context, string) (bool, error) { return false, nil }
	cycle("suspended")
	require.Equal(t, "suspend", d.request)
	m.CheckAccess = check
	cycle("ready")
	require.Equal(t, pass, d.last.Password)
	require.ErrorIs(t, m.Retire(ctx, "one", info.ID, "wrong", nil), ErrConfirm)
	require.ErrorIs(t, m.Retire(ctx, "two", info.ID, "db", nil), ErrForbidden)
	require.NoError(t, m.Retire(ctx, "one", info.ID, "db", nil))
	cycle("retained")
	require.Equal(t, "suspend", d.request)
	require.NoError(t, m.Restore(ctx, "one", info.ID))
	d.err = ErrVolumeLost
	cycle("storage_error")
	require.Equal(t, "ensure", d.request)
	require.Equal(t, pinned, d.last.VolumeUID)
	d.err = nil
	cycle("ready")
	require.Equal(t, pinned, d.last.VolumeUID)
	require.Equal(t, pass, d.last.Password)
	require.NoError(t, m.Retire(ctx, "one", info.ID, "db", nil))
	pgscratch.MustExec(t, m.DB, `UPDATE sandbox_app_services SET purge_after=now()-interval '1 second'`)
	require.ErrorIs(t, m.Restore(ctx, "one", info.ID), ErrExpired)
	d.err = errors.New("private driver failure")
	cycle("error")
	d.err = nil
	cycle("")
	require.Equal(t, "delete", d.request)
}

func TestPGServiceCapacityAndCredentials(t *testing.T) {
	m, d := fixture(t)
	ctx := t.Context()
	m.Limit = 1
	results := make(chan error, 8)
	for i := range 8 {
		go func() { _, err := m.Create(ctx, "one", "db-"+string(rune('a'+i)), Redis); results <- err }()
	}
	ok := 0
	for range 8 {
		err := <-results
		if err == nil {
			ok++
		} else {
			require.ErrorIs(t, err, ErrCapacity)
		}
	}
	require.Equal(t, 1, ok)
	pgscratch.MustExec(t, m.DB, `UPDATE sandbox_app_services SET credential='corrupt'`)
	_, err := m.reconcile(ctx)
	require.NoError(t, err)
	require.Empty(t, d.request)
	m.Authorize = func(_ context.Context, _ string, a Action) bool { return a == View }
	list, err := m.List(ctx, "one")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "error", list[0].Status)
	require.ErrorIs(t, m.Retire(ctx, "one", list[0].ID, list[0].Name, nil), ErrForbidden)
	_, err = m.Create(ctx, "one", "db", Redis)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestPGSharedPoolIsolatesLifecycle(t *testing.T) {
	m, driver := fixture(t)
	ctx := t.Context()
	require.True(t, m.Configured())
	m.Tenant = ""
	require.False(t, m.Configured())
	m.AllInstances = true
	require.False(t, m.Configured())
	m.PoolLimit = 3
	require.True(t, m.Configured())
	m.Tenant = "one"
	require.False(t, m.Configured())
	m.Tenant = ""
	require.False(t, m.Enabled(""))
	require.Equal(t, "unavailable", m.PoolStatus(ctx, "one"))
	_, err := m.Create(ctx, "one", "orders", Postgres)
	require.ErrorIs(t, err, ErrUnavailable)
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	blocked := ""
	m.CheckAccess = func(_ context.Context, tenant string) (bool, error) { return tenant != blocked, nil }
	first, err := m.Create(ctx, "one", "orders", Postgres)
	require.NoError(t, err)
	second, err := m.Create(ctx, "two", "orders", Redis)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
	only := func(tenant string, id string) Info {
		t.Helper()
		rows, err := m.List(ctx, tenant)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, id, rows[0].ID)
		return rows[0]
	}
	only("one", first.ID)
	only("two", second.ID)
	require.ErrorIs(t, m.Retire(ctx, "two", first.ID, "orders", nil), ErrNotFound)
	require.ErrorIs(t, m.Restore(ctx, "one", second.ID), ErrExpired)
	cycle := func(tenant, id, op string) {
		t.Helper()
		_, err := m.DB.ExecContext(ctx, "UPDATE sandbox_app_services SET next_check=CASE WHEN id=$1 THEN now() ELSE now()+interval '1 hour' END", id)
		require.NoError(t, err)
		driver.request = ""
		did, err := m.reconcile(ctx)
		require.NoError(t, err)
		require.True(t, did)
		require.Equal(t, op, driver.request)
		require.Equal(t, tenant, driver.last.Tenant)
		require.Equal(t, id, driver.last.ID)
	}
	cycle("one", first.ID, "prepare")
	cycle("two", second.ID, "prepare")
	cycle("one", first.ID, "ensure")
	cycle("two", second.ID, "ensure")
	blocked = "two"
	cycle("two", second.ID, "suspend")
	cycle("one", first.ID, "ensure")
	require.Equal(t, "suspended", only("two", second.ID).Status)
	require.Equal(t, "ready", only("one", first.ID).Status)
	_, err = m.Create(ctx, "two", "db", Postgres)
	require.ErrorIs(t, err, ErrUnavailable)
	require.NoError(t, m.Retire(ctx, "two", second.ID, "orders", nil))
	cycle("two", second.ID, "suspend")
	require.Equal(t, "retained", only("two", second.ID).Status)
	require.ErrorIs(t, m.Restore(ctx, "one", second.ID), ErrExpired)
	_, err = m.DB.ExecContext(ctx, "UPDATE sandbox_app_services SET purge_after=now()-interval '1 minute' WHERE id=$1", second.ID)
	require.NoError(t, err)
	cycle("two", second.ID, "delete")
	require.Equal(t, "ready", only("one", first.ID).Status)
	rows, err := m.List(ctx, "two")
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestPGSharedPoolAtomicLastSlot(t *testing.T) {
	m, _ := fixture(t)
	m.AllInstances, m.Tenant, m.PoolLimit = true, "", 3
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	ctx := t.Context()
	type result struct {
		tenant string
		info   Info
		err    error
	}
	output := make(chan result, 12)
	for i := range cap(output) {
		go func(tenant string) {
			row, err := m.Create(ctx, tenant, "cache", Redis)
			output <- result{tenant, row, err}
		}(string(rune('a' + i)))
	}
	var created []result
	for range cap(output) {
		got := <-output
		if got.err != nil {
			require.ErrorIs(t, got.err, ErrPoolFull)
			continue
		}
		created = append(created, got)
	}
	require.Len(t, created, m.PoolLimit)
	first := created[0]
	retry, err := m.Create(ctx, first.tenant, "cache", Redis)
	require.NoError(t, err)
	require.Equal(t, first.info.ID, retry.ID)
	require.NoError(t, m.Retire(ctx, first.tenant, first.info.ID, "cache", nil))
	require.Equal(t, "full", m.PoolStatus(ctx, "another"))
	_, err = m.Create(ctx, "another", "cache", Redis)
	require.ErrorIs(t, err, ErrPoolFull)
	require.NoError(t, m.Restore(ctx, first.tenant, first.info.ID))
	m.PoolLimit++
	m.HasStorage = func(_ context.Context, reserved map[string]string) (bool, error) {
		require.Len(t, reserved, len(created))
		for _, r := range created {
			require.Contains(t, reserved, r.info.ID)
		}
		return false, nil
	}
	require.Equal(t, "full", m.PoolStatus(ctx, "another"))
	_, err = m.Create(ctx, "another", "cache", Redis)
	require.ErrorIs(t, err, ErrPoolFull)
	m.HasStorage = func(context.Context, map[string]string) (bool, error) {
		return false, errors.New("kubernetes unavailable")
	}
	require.Equal(t, "unavailable", m.PoolStatus(ctx, "another"))
	_, err = m.Create(ctx, "another", "cache", Redis)
	require.ErrorIs(t, err, ErrUnavailable)
	m.HasStorage = func(context.Context, map[string]string) (bool, error) { return true, nil }
	require.Empty(t, m.PoolStatus(ctx, "another"))
	_, err = m.Create(ctx, "another", "cache", Redis)
	require.NoError(t, err)
}
