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
	require.ErrorIs(t, m.Retire(ctx, "one", info.ID, "wrong"), ErrConfirm)
	require.ErrorIs(t, m.Retire(ctx, "two", info.ID, "db"), ErrForbidden)
	require.NoError(t, m.Retire(ctx, "one", info.ID, "db"))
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
	require.NoError(t, m.Retire(ctx, "one", info.ID, "db"))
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
	require.ErrorIs(t, m.Retire(ctx, "one", list[0].ID, list[0].Name), ErrForbidden)
	_, err = m.Create(ctx, "one", "db", Redis)
	require.ErrorIs(t, err, ErrForbidden)
}
