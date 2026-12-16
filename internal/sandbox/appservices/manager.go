package appservices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Exactly one scope must be configured. A missing canary never opts the
// deployment into serving all managed instances.
type Manager struct {
	DB                *sqlx.DB
	Cipher            *encryption.CredentialCipher
	Driver            Driver
	Tenant            string
	AllInstances      bool
	PoolLimit         int
	Limit, StorageGiB int
	// HasStorage checks physical capacity after accounting for outstanding
	// reservations, including any that have not yet received a claim. Static
	// pools cannot reuse released disks until they have been reprovisioned.
	HasStorage func(context.Context, map[string]string) (bool, error)
	Authorize  func(context.Context, string, Action) bool
	// CheckAccess returns false,nil for an authoritative suspension. An
	// error stops traffic but must never destroy or suspend a workload.
	CheckAccess func(context.Context, string) (bool, error)
	// CheckLogin refreshes the CLI user's access during a long-lived connection.
	CheckLogin func(ctx context.Context, tenant, service string) error
	// Zero keeps the original fail-fast client policy without hosting.
	ProductionRecheckInterval time.Duration
	tunnels                   clientLimits
	previews                  clientLimits
}

type Action string

const (
	View      Action = "view"
	Use       Action = "use"
	Connect   Action = "connect"
	Provision Action = "provision"
	Remove    Action = "remove"
)

var (
	ErrUnavailable = errors.New("database services are unavailable")
	ErrForbidden   = errors.New("database access is not permitted")
	ErrInvalid     = errors.New("choose postgres or redis and a lowercase name of 2–48 letters, digits or hyphens starting with a letter and ending with a letter or digit")
	ErrConflict    = errors.New("a service with this name already exists")
	ErrCapacity    = errors.New("database capacity reached, including services in the restore window")
	ErrPoolFull    = errors.New("no database storage is currently available in this region")
	ErrNotFound    = errors.New("database service not found")
	ErrLinked      = errors.New("detach this service from all saved and live deployments first")
	ErrConfirm     = errors.New("type the service name to confirm deletion")
	ErrExpired     = errors.New("the service cannot be restored")
	ErrReference   = errors.New("select a ready database of the matching kind in this instance")
	validName      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,46}[a-z0-9]$`)
)

// Info deliberately has no address, role, credential or provider fields.
type Info struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	Status     string         `json:"status"`
	LinkedApps pq.StringArray `db:"linked_apps" json:"linked_apps"`
	CreatedAt  time.Time      `db:"created_at" json:"created_at"`
	PurgeAfter *time.Time     `db:"purge_after" json:"purge_after,omitempty"`
}

func (m *Manager) Configured() bool {
	if m == nil || m.Limit < 1 || m.Limit > 16 || m.DB == nil || m.Cipher == nil ||
		m.Driver == nil || m.CheckAccess == nil || m.Authorize == nil {
		return false
	}
	if m.AllInstances {
		return m.Tenant == "" && m.PoolLimit >= m.Limit && m.PoolLimit <= 16
	}
	return m.Tenant != "" && m.PoolLimit == 0
}

func (m *Manager) Enabled(tenant string) bool {
	return m.Configured() && tenant != "" && (m.AllInstances || tenant == m.Tenant)
}

func (m *Manager) Can(ctx context.Context, tenant string, action Action) bool {
	return m.Enabled(tenant) && m.Authorize(ctx, tenant, action)
}

func (m *Manager) Active(ctx context.Context, tenant string) bool {
	if !m.Enabled(tenant) {
		return false
	}
	ok, err := m.CheckAccess(ctx, tenant)
	return ok && err == nil && ctx.Err() == nil
}

const projection = `SELECT d.id,d.name,d.kind,d.status,d.created_at,d.purge_after,
 ARRAY(SELECT DISTINCT a.sandbox_id FROM sandbox_app_environment_services l
 JOIN sandbox_apps a ON a.tenant_id=l.tenant_id AND a.label=l.app_label
 WHERE l.tenant_id=d.tenant_id AND l.service_id=d.id ORDER BY a.sandbox_id) AS linked_apps
 FROM sandbox_app_services d WHERE d.tenant_id=$1`

func (m *Manager) List(ctx context.Context, tenant string) ([]Info, error) {
	if !m.Can(ctx, tenant, View) {
		return nil, ErrForbidden
	}
	out := []Info{}
	err := m.DB.SelectContext(ctx, &out, projection+` ORDER BY d.created_at,d.id`, tenant)
	return out, err
}

// PoolStatus is advisory. A storage lookup failure must not disable linking,
// restore or retirement. Create always checks again under the pool lock.
func (m *Manager) PoolStatus(ctx context.Context, tenant string) string {
	if !m.Can(ctx, tenant, Provision) || !m.AllInstances {
		return ""
	}
	full, err := m.poolFull(ctx, m.DB)
	if err != nil {
		return "unavailable"
	}
	if full {
		return "full"
	}
	return ""
}

// A regional limit caps the whole pool, independent of per-instance quotas.
// The catalog exposes only a full indicator, never a list of other tenants.
func (m *Manager) poolFull(ctx context.Context, db sqlx.QueryerContext) (bool, error) {
	if !m.AllInstances {
		return false, nil
	}
	var claims []struct {
		ID  string
		UID string `db:"volume_uid"`
	}
	if err := sqlx.SelectContext(ctx, db, &claims, `SELECT id, volume_uid FROM sandbox_app_services`); err != nil {
		return false, err
	}
	if len(claims) >= m.PoolLimit {
		return true, nil
	}
	if m.HasStorage == nil {
		return false, ErrUnavailable
	}
	reserved := make(map[string]string, len(claims))
	for _, c := range claims {
		reserved[c.ID] = c.UID
	}
	ok, err := m.HasStorage(ctx, reserved)
	return !ok, err
}

type credential struct{ Binding, Password string }

func reference(tenant, id, kind string) string {
	return encryption.Reference("sandbox-app-service", tenant, id, kind)
}

func (m *Manager) seal(tenant, id, kind string) (string, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", ErrUnavailable
	}
	ref := reference(tenant, id, kind)
	raw, err := json.Marshal(credential{Binding: ref, Password: hex.EncodeToString(key[:])})
	if err != nil {
		return "", ErrUnavailable
	}
	return m.Cipher.EncryptNewFor(tenant, ref, string(raw))
}

func (m *Manager) open(tenant, id, kind, sealed string) (Resource, error) {
	ref := reference(tenant, id, kind)
	raw, err := m.Cipher.DecryptFor(tenant, ref, sealed)
	var c credential
	if err != nil || json.Unmarshal([]byte(raw), &c) != nil || c.Binding != ref || len(c.Password) != 64 {
		return Resource{}, ErrUnavailable
	}
	if _, err = hex.DecodeString(c.Password); err != nil {
		return Resource{}, ErrUnavailable
	}
	return Resource{ID: id, Tenant: tenant, Kind: kind, Password: c.Password}, nil
}

// ReserveRequest describes a new service in the caller's instance.
type ReserveRequest struct {
	Name, Kind string
}

func (in ReserveRequest) valid() bool {
	return validName.MatchString(in.Name) && (in.Kind == Postgres || in.Kind == Redis)
}

// CheckReserve runs the external authorization and account checks. Call it
// with the same tenant and request before opening the reservation transaction.
func (m *Manager) CheckReserve(ctx context.Context, tenant string, in ReserveRequest) error {
	if !m.Can(ctx, tenant, Provision) {
		return ErrForbidden
	}
	if !in.valid() {
		return ErrInvalid
	}
	if !m.Active(ctx, tenant) {
		return ErrUnavailable
	}
	return nil
}

func (m *Manager) Create(ctx context.Context, tenant, name, kind string) (Info, error) {
	in := ReserveRequest{Name: name, Kind: kind}
	if err := m.CheckReserve(ctx, tenant, in); err != nil {
		return Info{}, err
	}
	tx, err := m.DB.BeginTxx(ctx, nil)
	if err != nil {
		return Info{}, err
	}
	defer tx.Rollback()
	info, existing, err := m.ReserveTx(ctx, tx, tenant, in)
	if err != nil || existing {
		return info, err
	}
	return info, tx.Commit()
}

// ReserveTx requires a READ COMMITTED transaction and a successful CheckReserve
// before taking locks. Reserve after project locks and before sandbox
// concurrency locks. A matching name
// and kind returns existing=true without writing. Callers that require a new
// service must reject that result. Only committed rows reach the reconciler.
func (m *Manager) ReserveTx(ctx context.Context, tx *sqlx.Tx, tenant string, in ReserveRequest) (Info, bool, error) {
	if !m.Enabled(tenant) {
		return Info{}, false, ErrForbidden
	}
	if !in.valid() {
		return Info{}, false, ErrInvalid
	}
	if tx == nil {
		return Info{}, false, ErrUnavailable
	}
	// Serialize across instances and replicas. Keep the instance lock as
	// well during a rolling upgrade from a single-instance controller.
	if m.AllInstances {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('app-services-pool',0))`); err != nil {
			return Info{}, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('app-services/'||$1,0))`, tenant); err != nil {
		return Info{}, false, err
	}
	var info Info
	err := tx.GetContext(ctx, &info, projection+` AND d.name=$2`, tenant, in.Name)
	if err == nil {
		if info.Kind != in.Kind || info.PurgeAfter != nil {
			return Info{}, false, ErrConflict
		}
		return info, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Info{}, false, err
	}
	var count int
	if err = tx.GetContext(ctx, &count, `SELECT count(*) FROM sandbox_app_services WHERE tenant_id=$1`, tenant); err != nil {
		return Info{}, false, err
	}
	if count >= m.Limit {
		return Info{}, false, ErrCapacity
	}
	full, err := m.poolFull(ctx, tx)
	if err != nil {
		return Info{}, false, ErrUnavailable
	}
	if full {
		return Info{}, false, ErrPoolFull
	}
	id := uuid.NewString()
	sealed, err := m.seal(tenant, id, in.Kind)
	if err != nil {
		return Info{}, false, ErrUnavailable
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_services(id,tenant_id,name,kind,credential)
 VALUES ($1,$2,$3,$4,$5)`, id, tenant, in.Name, in.Kind, sealed); err != nil {
		return Info{}, false, err
	}
	if err = tx.GetContext(ctx, &info, projection+` AND d.id=$2`, tenant, id); err != nil {
		return Info{}, false, err
	}
	return info, false, nil
}

func (m *Manager) Retire(ctx context.Context, tenant, id, confirm string, policy *projects.Store) error {
	if !m.Can(ctx, tenant, Remove) {
		return ErrForbidden
	}
	tx, err := m.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := policy.CheckRetirement(ctx, tx, tenant, id); err != nil {
		if errors.Is(err, projects.ErrForbidden) {
			return ErrForbidden
		}
		return ErrUnavailable
	}
	var name string
	err = tx.GetContext(ctx, &name, `SELECT name FROM sandbox_app_services WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if name != confirm {
		return ErrConfirm
	}
	// The link path holds a shared row lock through commit. Check in a
	// separate statement after locking to observe any just-committed link.
	var used bool
	if err = tx.GetContext(ctx, &used, `SELECT EXISTS(SELECT 1 FROM sandbox_app_environment_services WHERE tenant_id=$1 AND service_id=$2)`, tenant, id); err != nil {
		return err
	}
	if used {
		return ErrLinked
	}
	_, err = tx.ExecContext(ctx, `UPDATE sandbox_app_services SET status='retiring',purge_after=now()+interval '7 days',
 updated_at=now(),next_check=now() WHERE tenant_id=$1 AND id=$2 AND purge_after IS NULL`, tenant, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) Restore(ctx context.Context, tenant, id string) error {
	if !m.Can(ctx, tenant, Provision) {
		return ErrForbidden
	}
	if !m.Active(ctx, tenant) {
		return ErrUnavailable
	}
	res, err := m.DB.ExecContext(ctx, `UPDATE sandbox_app_services SET status='provisioning',purge_after=NULL,
 updated_at=now(),next_check=now() WHERE tenant_id=$1 AND id=$2 AND purge_after>clock_timestamp() AND status<>'purging'`, tenant, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrExpired
	}
	return nil
}
