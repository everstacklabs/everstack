package appservices

import (
	"context"
	"net"
	"net/url"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/jmoiron/sqlx"
)

func Variable(kind string) string {
	switch kind {
	case Postgres:
		return "DATABASE_URL"
	case Redis:
		return "REDIS_URL"
	}
	return ""
}

func Kind(name string) string {
	switch name {
	case "DATABASE_URL":
		return Postgres
	case "REDIS_URL":
		return Redis
	}
	return ""
}

// Bind checks every reference, including unchanged ones on rollback, source
// changes and scale changes. A row lock serializes with concurrent retirement.
// The foreign keys also assert the tenant, environment version and kind.
func (m *Manager) Bind(ctx context.Context, tx *sqlx.Tx, ref Reference, create bool, policy *projects.Store) error {
	if !m.Can(ctx, ref.Tenant, Use) {
		return ErrForbidden
	}
	if err := policy.CheckDatabaseTx(ctx, tx, ref.Tenant, ref.ID); err != nil {
		return err
	}
	return m.bind(ctx, tx, ref, create)
}

func (m *Manager) CanPushUse(proof *pushauth.PushAuthority, ref Reference) bool {
	return m.Enabled(ref.Tenant) && proof.Database(ref.Tenant, ref.Label, ref.Version, ref.ID)
}

// BindPush may only reuse an existing, ready reference.
func (m *Manager) BindPush(ctx context.Context, tx *sqlx.Tx, ref Reference, policy *projects.Store, proof *pushauth.PushAuthority) error {
	if !m.CanPushUse(proof, ref) {
		return ErrForbidden
	}
	if err := policy.CheckPushDatabaseTx(ctx, tx, ref.Tenant, ref.Label, ref.Version, ref.ID, proof); err != nil {
		return err
	}
	return m.bind(ctx, tx, ref, false)
}

func (m *Manager) bind(ctx context.Context, tx *sqlx.Tx, ref Reference, create bool) error {
	tenant, label, version, kind, id := ref.Tenant, ref.Label, ref.Version, ref.Kind, ref.ID
	var ready bool
	err := tx.GetContext(ctx, &ready, `SELECT true FROM sandbox_app_services WHERE tenant_id=$1 AND id=$2 AND kind=$3
 AND status='ready' AND purge_after IS NULL FOR SHARE`, tenant, id, kind)
	if err != nil || !ready {
		return ErrReference
	}
	if create {
		_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_environment_services(tenant_id,app_label,version,kind,service_id) VALUES ($1,$2,$3,$4,$5)`, tenant, label, version, kind, id)
		return err
	}
	var bound bool
	err = tx.GetContext(ctx, &bound, `SELECT true FROM sandbox_app_environment_services WHERE tenant_id=$1 AND app_label=$2 AND version=$3 AND kind=$4 AND service_id=$5`, tenant, label, version, kind, id)
	if err != nil || !bound {
		return ErrReference
	}
	return nil
}

// Reference contains no password, port or host. Only an immutable binding
// can resolve a service. Caller-specific release/VM checks live in apps.
type Reference struct{ Tenant, Label, Version, Kind, ID string }

func (m *Manager) resolve(ctx context.Context, ref Reference, ready bool, tx *sqlx.Tx) (Resource, error) {
	if !m.Enabled(ref.Tenant) || Variable(ref.Kind) == "" {
		return Resource{}, ErrUnavailable
	}
	var sealed, uid string
	query := `SELECT d.credential,d.volume_uid FROM sandbox_app_environment_services l
 JOIN sandbox_app_services d ON d.tenant_id=l.tenant_id AND d.id=l.service_id AND d.kind=l.kind
 WHERE l.tenant_id=$1 AND l.app_label=$2 AND l.version=$3 AND l.kind=$4 AND l.service_id=$5
 AND (NOT $6 OR (d.status='ready' AND d.purge_after IS NULL))`
	var db sqlx.QueryerContext = m.DB
	if tx != nil {
		db = tx
		query += " FOR SHARE OF d"
	}
	err := db.QueryRowxContext(ctx, query, ref.Tenant, ref.Label, ref.Version, ref.Kind, ref.ID, ready).Scan(&sealed, &uid)
	if err != nil {
		return Resource{}, ErrReference
	}
	r, err := m.open(ref.Tenant, ref.ID, ref.Kind, sealed)
	r.VolumeUID = uid
	return r, err
}

// URL is used only inside the gateway for runtime injection and redaction.
// Redaction must still work when a service has temporarily lost readiness.
func (m *Manager) URL(ctx context.Context, ref Reference, loopback string) (string, error) {
	ip := net.ParseIP(loopback)
	if ip == nil || !ip.IsLoopback() {
		return "", ErrReference
	}
	r, err := m.resolve(ctx, ref, false, nil)
	if err != nil {
		return "", err
	}
	u := &url.URL{Scheme: r.Kind, User: url.UserPassword("app", r.Password)}
	if r.Kind == Postgres {
		u.Scheme = "postgresql"
		u.Host = net.JoinHostPort(loopback, "5432")
		u.Path = "/app"
		// The loopback connection is carried inside the authenticated link.
		u.RawQuery = "sslmode=disable"
	} else {
		u.Host = net.JoinHostPort(loopback, "6379")
		u.Path = "/0"
	}
	return u.String(), nil
}

// Dial never accepts socket addresses from the caller. The driver checks
// the immutable credential and private endpoint before making a connection.
func (m *Manager) Dial(ctx context.Context, ref Reference) (net.Conn, error) {
	r, err := m.resolve(ctx, ref, true, nil)
	if err != nil {
		return nil, err
	}
	return m.Driver.Dial(ctx, r)
}

// Probe again while promoting. HTTP readiness can succeed without the app
// ever opening a connection. Hold the service row through the routing commit.
func (m *Manager) Probe(ctx context.Context, tx *sqlx.Tx, ref Reference) error {
	r, err := m.resolve(ctx, ref, true, tx)
	if err != nil {
		return ErrUnavailable
	}
	conn, err := m.Driver.Dial(ctx, r)
	if err != nil {
		return ErrUnavailable
	}
	return conn.Close()
}
