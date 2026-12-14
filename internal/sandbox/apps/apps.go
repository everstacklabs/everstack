// Package apps manages opt-in, public HTTP routes to running sandbox guests.
package apps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
)

var (
	LabelPattern      = regexp.MustCompile(`^app-[a-f0-9]{32}$`)
	ErrUnavailable    = errors.New("a running sandbox with network access is required")
	ErrManagedBackend = errors.New("managed deployments require a Firecracker sandbox with systemd")
	ErrChanged        = errors.New("sandbox or deployment changed during readiness check")
	ErrUnhealthy      = errors.New("application did not return a successful HTTP readiness response")
	ErrInvalid        = errors.New("public must be true, port must be 1024-65535 except 8080, and health_path must be a local path")
)

type Service struct {
	// CanaryTenant limits both public routing and background work to one instance.
	// Empty means the operator explicitly enabled hosting for all tenants.
	CanaryTenant   string
	DB             *sqlx.DB
	Cipher         *encryption.CredentialCipher
	Transport      sandbox.ReleaseTransport
	Databases      *appservices.Manager
	AllowVariables func(context.Context, string) bool
	Dialer         sandbox.PortDialer
	Domain         previewurl.Config
	Runtime        Runtime
	DNS            DNSResolver
	GitHub         interface {
		OpenGitHubRepository(context.Context, string, string, int64) (*github.RepositoryAccess, error)
	}
	// History records running app output to the sandbox log history. Nil leaves app logs off.
	History History
}

type Request struct {
	expectedActive string
	Variables      *VariablePatch `json:"variables,omitempty"`
	Redeploy       string         `json:"redeploy,omitempty"`
	CreatedBy      string         `json:"-"`
	Source         *Source        `json:"source,omitempty"`
	Rollback       string         `json:"rollback,omitempty"`
	Domain         *string        `json:"domain,omitempty"`
	Public         bool           `json:"public"`
	Port           int            `json:"port"`
	HealthPath     string         `json:"health_path"`
	KeepRunning    bool           `json:"keep_running"`
}

type Deployment struct {
	State       ReleaseState `json:"status,omitempty"`
	NextCursor  string       `json:"next_cursor,omitempty"`
	PortRelease string       `db:"port_release" json:"-"`
	Domain      string       `json:"domain,omitempty"`
	Verified    bool         `json:"domain_verified"`
	History     []Release    `json:"history,omitempty"`
	Targets     []Target     `json:"targets,omitempty"`
	Active      string       `json:"active_release,omitempty"`
	Pending     string       `json:"pending_release,omitempty"`
	Label       string       `json:"-"`
	URL         string       `json:"url,omitempty"`
	Port        int          `json:"port,omitempty"`
	HealthPath  string       `db:"health_path" json:"health_path,omitempty"`
	KeepRunning bool         `db:"keep_running" json:"keep_running"`
	Published   bool         `json:"published"`
	Healthy     *bool        `json:"healthy,omitempty"`
	Revision    int64        `json:"revision"`
}

const owner = `COALESCE(NULLIF(s.instance_id,''),s.tenant_id)`
const live = `s.lifecycle_state='running' AND s.desired_state='running'
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')`
const eligibleTarget = `(t.position=0 OR (s.agent_id IS NULL AND NOT s.persistent))`
const sameApp = `a.sandbox_id=s.id AND a.tenant_id=` + owner + ` AND a.incarnation=s.workspace_incarnation`

// Resolve is read-only. A request can never expose a port or wake a guest.
func (s *Service) Resolve(ctx context.Context, label string) (*sandbox.PortMapping, error) {
	if !LabelPattern.MatchString(label) && !s.customHost(label) {
		return nil, sql.ErrNoRows
	}
	var m sandbox.PortMapping
	err := s.DB.GetContext(ctx, &m, `
        SELECT a.tenant_id,s.id AS sandbox_id,a.port,$1::text AS subdomain
        FROM sandbox_apps a
        JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation
             AND COALESCE(NULLIF(origin.instance_id,''),origin.tenant_id)=a.tenant_id
        LEFT JOIN sandbox_app_targets t ON t.release_id=a.active_release AND t.wanted AND t.ready_until>now()
        JOIN sandbox_instances s ON s.id=COALESCE(t.sandbox_id,a.sandbox_id)
        WHERE (a.label=$1 OR (a.custom_domain=$1 AND a.verified_until>now()))
          AND ($2::text='' OR a.tenant_id=$2) AND a.published AND origin.desired_state='running'
          AND COALESCE(origin.config->>'network_mode','') IN ('','allow','whitelist')
          AND a.tenant_id=`+owner+` AND `+live+`
          AND ((a.active_release IS NULL AND a.run_id=s.workspace_run_id)
            OR (t.incarnation=s.workspace_incarnation AND t.run_id=s.workspace_run_id AND `+eligibleTarget+`))
        ORDER BY random() LIMIT 1`, label, s.CanaryTenant)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Service) Status(ctx context.Context, tenant, id string) (Deployment, error) {
	return s.StatusPage(ctx, tenant, id, HistoryPage{})
}

func (s *Service) StatusPage(ctx context.Context, tenant, id string, page HistoryPage) (Deployment, error) {
	d, err := s.deploymentStatus(ctx, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		if page.Cursor != "" {
			return Deployment{}, ErrHistoryPage
		}
		return Deployment{}, nil
	}
	if err != nil {
		return Deployment{}, err
	}
	err = s.details(ctx, &d, page)
	return d, err
}

func (s *Service) deploymentStatus(ctx context.Context, tenant, id string) (Deployment, error) {
	var d Deployment
	err := s.DB.GetContext(ctx, &d, `SELECT a.label,a.port,a.health_path,a.revision,a.keep_running,
 COALESCE(a.custom_domain,'') AS domain,COALESCE(a.verified_until>now(),false) AS verified,
 COALESCE(a.active_release,a.port_release,'') AS active,COALESCE(a.pending_release,'') AS pending,
 COALESCE(a.port_release,'') AS port_release,
 (a.published AND ((a.active_release IS NOT NULL AND s.desired_state='running'
  AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist'))
  OR (a.run_id=s.workspace_run_id AND `+live+`))) AS published
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.sandbox_id=$1 AND a.tenant_id=$2`, id, tenant)
	if err != nil {
		return Deployment{}, err
	}
	d.URL = previewurl.SubdomainURL(s.Domain, d.Label)
	d.KeepRunning = d.KeepRunning && d.Published
	return d, nil
}

func (s *Service) Unpublish(ctx context.Context, tenant, id string) error {
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var label string
	err = tx.GetContext(ctx, &label, `SELECT a.label FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.sandbox_id=$1 AND a.tenant_id=$2 FOR UPDATE OF a`, id, tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `WITH cleared AS (
 UPDATE sandbox_apps a SET published=false,keep_running=false,active_release=NULL,pending_release=NULL,port_release=NULL,lease=NULL,lease_until=NULL,
 custom_domain=NULL, verified_until=NULL,
 revision=revision+1,updated_at=now() FROM sandbox_instances s
 WHERE `+sameApp+` AND a.sandbox_id=$1 AND a.tenant_id=$2 RETURNING a.label), retired AS (
 UPDATE sandbox_app_releases SET state='retired',
 finished_at=CASE WHEN state IN ('queued','building') THEN now() ELSE finished_at END
 WHERE app_label IN (SELECT label FROM cleared)
 AND state IN ('live','queued','building') RETURNING id)
 DELETE FROM sandbox_app_targets WHERE release_id IN (SELECT id FROM retired)`, id, tenant)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_link_targets WHERE tenant_id=$1 AND app_label=$2`, tenant, label); err != nil {
		return err
	}
	if err = pruneEnvironments(ctx, tx, tenant, label); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Route and database grants are gone even when a guest is unreachable.
	// Only release units with environment files need additional cleanup.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer stop()
	s.reapUnits(cleanup, label, "")
	return nil
}

func (s *Service) Deploy(ctx context.Context, tenant, id string, req Request) (Deployment, error) {
	if req.Redeploy != "" {
		return s.redeploy(ctx, tenant, id, req)
	}
	if req.Variables != nil {
		if req.Domain != nil || (req.Source == nil && req.Rollback == "") {
			return Deployment{}, ErrVariables
		}
		if err := req.Variables.validate(); err != nil {
			return Deployment{}, err
		}
	}
	if req.Domain != nil {
		return s.setDomain(ctx, tenant, id, *req.Domain)
	}
	if req.Rollback != "" {
		return s.rollback(ctx, tenant, id, req)
	}
	if req.HealthPath == "" {
		req.HealthPath = "/"
	}
	u, err := url.ParseRequestURI(req.HealthPath)
	if tenant == "" || id == "" || !req.Public || req.Port < 1024 || req.Port > 65535 || req.Port == 8080 ||
		len(req.HealthPath) > 512 || err != nil || !strings.HasPrefix(req.HealthPath, "/") ||
		strings.HasPrefix(req.HealthPath, "//") || u.RawQuery != "" || strings.ContainsAny(req.HealthPath, "#?\\") {
		return Deployment{}, ErrInvalid
	}
	var run, incarnation, backend string
	d := Deployment{Port: req.Port, HealthPath: req.HealthPath, Published: true, KeepRunning: req.KeepRunning}
	err = s.DB.QueryRowContext(ctx, `SELECT s.workspace_run_id,s.workspace_incarnation,s.backend,COALESCE(a.label,''),COALESCE(a.revision,0)
 FROM sandbox_instances s LEFT JOIN sandbox_apps a ON `+sameApp+`
 WHERE s.id=$1 AND `+owner+`=$2 AND `+live, id, tenant).Scan(&run, &incarnation, &backend, &d.Label, &d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrUnavailable
	}
	if err != nil {
		return Deployment{}, err
	}
	if req.Source != nil {
		if !sandbox.SupportsGuestGitCheckout(backend) {
			return Deployment{}, ErrManagedBackend
		}
		source, err := s.validateSource(ctx, tenant, d, *req.Source)
		if err != nil {
			return Deployment{}, err
		}
		req.Source = &source
	}
	if d.Label == "" {
		// The old origin and its dependent releases must never follow an ID reuse.
		if _, err = s.DB.ExecContext(ctx, `DELETE FROM sandbox_apps a USING sandbox_instances s
        WHERE a.sandbox_id=s.id AND s.id=$1 AND s.workspace_incarnation=$2 AND a.incarnation<>$2`, id, incarnation); err != nil {
			return Deployment{}, err
		}
		// Reserve an unpublished label before dialing. A DELETE during the
		// first readiness check must be able to invalidate that check too.
		d.Label = "app-" + strings.ReplaceAll(uuid.NewString(), "-", "")
		err = s.DB.QueryRowContext(ctx, `
            INSERT INTO sandbox_apps AS old
                (sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
            SELECT s.id,$2::text,$3,$4,$5,$6,$7,false,false,0 FROM sandbox_instances s
            WHERE s.id=$1 AND `+owner+`=$2 AND s.workspace_incarnation=$3 AND s.workspace_run_id=$4 AND `+live+`
            FOR UPDATE OF s
            ON CONFLICT (sandbox_id) DO NOTHING
            RETURNING revision`, id, tenant, incarnation, run, d.Label, d.Port, d.HealthPath).Scan(&d.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return Deployment{}, ErrChanged
		}
		if err != nil {
			return Deployment{}, err
		}
	}
	d.URL = previewurl.SubdomainURL(s.Domain, d.Label)
	if req.Source != nil {
		return s.queue(ctx, tenant, id, incarnation, d, req)
	}
	return s.publishRunningPort(ctx, tenant, id, incarnation, run, d, req.CreatedBy)
}

// CheckHealth checks a running-port publish without changing its route.
func (s *Service) CheckHealth(ctx context.Context, id string, d *Deployment) {
	if !d.Published || (d.Active != "" && d.Active != d.PortRelease) {
		return
	}
	d.setActiveHealth(s.probe(ctx, id, *d) == nil)
}

func (s *Service) probe(ctx context.Context, id string, d Deployment) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// No proxy, redirects, DNS lookup or host-port fallback. Even the health
	// request travels through the selected guest's port-forward stream.
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
		return s.Dialer.DialPort(ctx, id, d.Port)
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL+d.HealthPath, nil)
	if err != nil {
		return ErrInvalid
	}
	req.Header.Set("X-Forwarded-Proto", req.URL.Scheme)
	req.URL.Scheme = "http"
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return ErrUnhealthy
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w (HTTP %d)", ErrUnhealthy, resp.StatusCode)
	}
	return nil
}
