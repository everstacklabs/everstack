// Package apps manages public HTTP apps and private background workers in sandbox guests.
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
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/consentdigest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
)

const publicLabel = `^app-[a-f0-9]{32}$`

var (
	LabelPattern      = regexp.MustCompile(publicLabel)
	ErrUnavailable    = errors.New("a running sandbox with network access is required")
	ErrManagedBackend = errors.New("managed deployments require a Firecracker sandbox with systemd")
	ErrChanged        = errors.New("sandbox or deployment changed during readiness check")
	ErrUnhealthy      = errors.New("application did not return a successful HTTP readiness response")
	ErrInvalid        = errors.New("public must be true, port must be 1024-65535 except 8080, and health_path must be a local path")
	ErrWorker         = errors.New("workers require worker=true, public=false, keep_running=true and a managed source without a port, health path, domain or autoscaling")
	ErrMode           = errors.New("the deployment type must match this sandbox's existing app or worker")
	ErrWorkerRunner   = errors.New("workers are not enabled on this gateway")
)

type Service struct {
	// CanaryTenant limits both public routing and background work to one instance.
	// Empty means the operator explicitly enabled hosting for all tenants.
	CanaryTenant   string
	Push           *PushDeploys
	LivePush       *PushDeploys // Only for recovering an already promoted, pinned release after rollback.
	Previews       PreviewBrowser
	DB             *sqlx.DB
	Cipher         *encryption.CredentialCipher
	Transport      sandbox.ReleaseTransport
	Databases      *appservices.Manager
	Projects       *projects.Store
	AllowVariables func(context.Context, string) bool
	// Workers accepts new worker deployments. Enable it only once every
	// gateway sharing the database understands them. An older one claims a
	// worker's release as a web app and probes it over HTTP.
	Workers bool
	Dialer  sandbox.PortDialer
	Domain  previewurl.Config
	Runtime Runtime
	DNS     DNSResolver
	GitHub  interface {
		OpenGitHubRepository(context.Context, string, string, int64) (*github.RepositoryAccess, error)
	}
	// History records running app output to the sandbox log history. Nil leaves app logs off.
	History History

	// Configure these instance-local extensions before Run.
	SpecKeys           SpecKeys
	ConsentParts       consentdigest.Parts
	ReleaseGuards      ReleaseGuards
	VariableReferences VariableReferences
	Observers          []ReleaseObserver
	ScaleOverrides     ScaleOverrides
}

type Request struct {
	action         ReleaseAction
	expectedActive string
	Variables      *VariablePatch `json:"variables,omitempty"`
	Redeploy       string         `json:"redeploy,omitempty"`
	CreatedBy      string         `json:"-"`
	Source         *Source        `json:"source,omitempty"`
	Rollback       string         `json:"rollback,omitempty"`
	Domain         *string        `json:"domain,omitempty"`
	Worker         bool           `json:"worker,omitempty"`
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
	Worker      bool         `json:"worker,omitempty"`
	Port        int          `json:"port,omitempty"`
	HealthPath  string       `db:"health_path" json:"health_path,omitempty"`
	KeepRunning bool         `db:"keep_running" json:"keep_running"`
	Published   bool         `json:"published"`
	Healthy     *bool        `json:"healthy,omitempty"`
	Preview     *Preview     `json:"preview,omitempty"`
	Revision    int64        `json:"revision"`
}

const owner = `COALESCE(NULLIF(s.instance_id,''),s.tenant_id)`
const live = `s.lifecycle_state='running' AND s.desired_state='running'
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')`
const eligibleTarget = `(t.position=0 OR (s.agent_id IS NULL AND NOT s.persistent))`
const sameApp = `a.sandbox_id=s.id AND a.tenant_id=` + owner + ` AND a.incarnation=s.workspace_incarnation`

// The immutable app label also identifies its type before the first release
// exists and after unpublish. Worker labels cannot match the ingress gateway's
// public label pattern, including on gateways predating workers.
const workerPrefix = "worker-"

// sandbox_apps predates workers and requires a valid HTTP port. Only that
// table gets this compatibility value. It is never a listener or a probe.
func storedPort(worker bool, port int) int {
	if worker {
		return 1024
	}
	return port
}

// Check the origin even for verified custom domains. Neither a stale alias
// nor a malformed route may turn a private deployment into an HTTP target.
const httpOrigin = `a.label ~ '` + publicLabel + `' AND a.health_path<>''
 AND a.port BETWEEN 1024 AND 65535 AND a.port<>8080`

// WorkersEnabled requires the authenticated runner even without secrets. It
// installs and removes the required systemd file on an exact sandbox boot.
func (s *Service) WorkersEnabled() bool {
	return s != nil && s.Transport != nil && s.Transport.ReleaseTransportEnabled()
}

// AcceptsWorkers gates new worker releases only. Workers that already run
// stay supervised, and can be stopped and cleaned up, after it is turned off.
func (s *Service) AcceptsWorkers(tenant string) bool {
	return s.WorkersEnabled() && s.Workers && s.Projects.EnabledFor(tenant)
}

// Background controllers select across tenants. Apply the same instance
// list in the claim, before a hidden job can take a slot or a lease.
func (s *Service) hostingInstances() pq.StringArray {
	if s.Projects == nil {
		return nil
	}
	return s.Projects.Instances.IDs()
}

// Ingress and offline previews must agree about which guest is allowed
// to serve a public address, including healthy replicas and running ports.
const publicTargets = `
        FROM sandbox_apps a
        JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation
             AND COALESCE(NULLIF(origin.instance_id,''),origin.tenant_id)=a.tenant_id
        LEFT JOIN sandbox_app_targets t ON t.release_id=a.active_release AND t.wanted AND t.ready_until>now()
        JOIN sandbox_instances s ON s.id=COALESCE(t.sandbox_id,a.sandbox_id)`
const publicTargetReady = httpOrigin + `
          AND a.published AND origin.desired_state='running'
          AND COALESCE(origin.config->>'network_mode','') IN ('','allow','whitelist')
          AND a.tenant_id=` + owner + ` AND ` + live + `
          AND ((a.active_release IS NULL AND a.run_id=s.workspace_run_id)
            OR (t.incarnation=s.workspace_incarnation AND t.run_id=s.workspace_run_id AND ` + eligibleTarget + `))`

// Resolve is read-only. A request can never expose a port or wake a guest.
func (s *Service) Resolve(ctx context.Context, label string) (*sandbox.PortMapping, error) {
	if !LabelPattern.MatchString(label) && !s.customHost(label) {
		return nil, sql.ErrNoRows
	}
	// Select the origin even when the chosen serving target is a replica.
	// No optional overview table participates in routing a public request.
	started := time.Now()
	var m struct {
		sandbox.PortMapping
		Origin      string `db:"origin"`
		Incarnation string `db:"incarnation"`
	}
	err := s.DB.GetContext(ctx, &m, `
        SELECT a.tenant_id,s.id AS sandbox_id,a.port,$1::text AS subdomain,a.sandbox_id AS origin,a.incarnation
        `+publicTargets+`
        WHERE (a.label=$1 OR (a.custom_domain=$1 AND a.verified_until>now()))
          AND ($2::text='' OR a.tenant_id=$2) AND `+publicTargetReady+`
        ORDER BY random() LIMIT 1`, label, s.CanaryTenant)
	if err != nil {
		return nil, err
	}
	m.HostingPlacementID = s.Projects.TrafficPlacement(ctx, m.TenantID, m.Origin, m.Incarnation, started)
	return &m.PortMapping, nil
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
	d.Worker = strings.HasPrefix(d.Label, workerPrefix)
	if d.Worker {
		if !s.Projects.EnabledFor(tenant) {
			return Deployment{}, sql.ErrNoRows
		}
		d.Port, d.HealthPath, d.Domain, d.Verified = 0, "", "", false
		d.Published = d.Published && d.Active != "" && d.PortRelease == ""
	} else {
		d.URL = previewurl.SubdomainURL(s.Domain, d.Label)
	}
	d.KeepRunning = d.KeepRunning && d.Published
	return d, nil
}

func (s *Service) Unpublish(ctx context.Context, tenant, id string) error {
	tx, err := s.beginWrite(ctx, tenant, id, nil, true)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var label, pending string
	var draining bool
	err = tx.QueryRowxContext(ctx, `SELECT a.label,COALESCE(a.pending_release,''),EXISTS(SELECT 1 FROM sandbox_app_releases r
 WHERE r.app_label=a.label AND r.id=a.pending_release AND r.spec ? 'push')
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.sandbox_id=$1 AND a.tenant_id=$2 FOR UPDATE OF a`, id, tenant).Scan(&label, &pending, &draining)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = s.manualPushChange(ctx, tx, tenant, id, label, "", true); err != nil {
		return err
	}
	// Remove the public route immediately. Only the owning worker can fail
	// a marked candidate and relinquish its pending pointer.
	_, err = tx.ExecContext(ctx, `WITH cleared AS (
 UPDATE sandbox_apps a SET published=false,keep_running=false,active_release=NULL,port_release=NULL,
 pending_release=CASE WHEN $3 THEN a.pending_release END,
 lease=CASE WHEN $3 THEN a.lease END,lease_until=CASE WHEN $3 THEN a.lease_until END,
 custom_domain=NULL, verified_until=NULL,
 revision=revision+1,updated_at=now() FROM sandbox_instances s
 WHERE `+sameApp+` AND a.sandbox_id=$1 AND a.tenant_id=$2 RETURNING a.label,a.pending_release), retired AS (
 UPDATE sandbox_app_releases SET state='retired',
 finished_at=CASE WHEN state IN ('queued','building') THEN now() ELSE finished_at END
 WHERE app_label IN (SELECT label FROM cleared)
 AND id IS DISTINCT FROM (SELECT pending_release FROM cleared)
 AND state IN ('live','queued','building') RETURNING id)
 DELETE FROM sandbox_app_targets WHERE release_id IN (SELECT id FROM retired)`, id, tenant, draining)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_link_targets WHERE tenant_id=$1 AND app_label=$2`, tenant, label); err != nil {
		return err
	}
	if err = pruneEnvironments(ctx, tx, tenant, label); err != nil {
		return err
	}
	s.Projects.AppMembershipTx(ctx, tx, tenant, label, projects.MembershipUnpublished)
	if err = tx.Commit(); err != nil {
		return err
	}
	if pending != "" && !draining {
		s.observeFinished(ctx, ReleaseEvent{Tenant: tenant, Label: label, Origin: id, ReleaseID: pending, Action: ActionDeploy}, "canceled")
	}
	// Route and database grants are gone even when a guest is unreachable.
	// Workers also have a required environment file when no variables are set.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer stop()
	s.reapUnits(cleanup, label, "")
	return nil
}

func (s *Service) Deploy(ctx context.Context, tenant, id string, req Request) (Deployment, error) {
	var publish *projects.Publish
	if req.Domain == nil && req.Rollback == "" && req.Redeploy == "" && req.Port > 0 {
		publish = &projects.Publish{Port: req.Port}
	}
	if err := s.Projects.CheckWrite(ctx, nil, tenant, id, publish, false); err != nil {
		return Deployment{}, err
	}
	if req.Worker {
		if !s.Projects.EnabledFor(tenant) {
			return Deployment{}, ErrInvalid
		}
		repeat := req.Redeploy != "" || req.Rollback != ""
		if req.Public || req.Port != 0 || req.HealthPath != "" || req.Domain != nil ||
			(!repeat && (req.Source == nil || !req.KeepRunning)) ||
			(repeat && req.Source != nil) || (req.Redeploy != "" && req.Rollback != "") {
			return Deployment{}, ErrWorker
		}
	}
	if req.Redeploy != "" {
		return s.redeploy(ctx, tenant, id, req)
	}
	if req.Variables != nil {
		if req.Domain != nil || (req.Source == nil && req.Rollback == "") {
			return Deployment{}, ErrVariables
		}
		if err := req.Variables.validateWith(&s.VariableReferences); err != nil {
			return Deployment{}, err
		}
	}
	if req.Domain != nil {
		return s.setDomain(ctx, tenant, id, *req.Domain)
	}
	if req.Rollback != "" {
		return s.rollback(ctx, tenant, id, req)
	}
	if tenant == "" || id == "" {
		return Deployment{}, ErrInvalid
	}
	if req.Worker {
		if !s.AcceptsWorkers(tenant) {
			return Deployment{}, ErrWorkerRunner
		}
	} else {
		if req.HealthPath == "" {
			req.HealthPath = "/"
		}
		u, err := url.ParseRequestURI(req.HealthPath)
		if !req.Public || req.Port < 1024 || req.Port > 65535 || req.Port == 8080 ||
			len(req.HealthPath) > 512 || err != nil || !strings.HasPrefix(req.HealthPath, "/") ||
			strings.HasPrefix(req.HealthPath, "//") || u.RawQuery != "" || strings.ContainsAny(req.HealthPath, "#?\\") {
			return Deployment{}, ErrInvalid
		}
	}
	var run, incarnation, backend string
	d := Deployment{Worker: req.Worker, Port: req.Port, HealthPath: req.HealthPath, Published: true, KeepRunning: req.KeepRunning}
	err := s.DB.QueryRowContext(ctx, `SELECT s.workspace_run_id,s.workspace_incarnation,s.backend,COALESCE(a.label,''),COALESCE(a.revision,0)
 FROM sandbox_instances s LEFT JOIN sandbox_apps a ON `+sameApp+`
 WHERE s.id=$1 AND `+owner+`=$2 AND `+live, id, tenant).Scan(&run, &incarnation, &backend, &d.Label, &d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrUnavailable
	}
	if err != nil {
		return Deployment{}, err
	}
	if d.Label != "" && strings.HasPrefix(d.Label, workerPrefix) != req.Worker {
		return Deployment{}, ErrMode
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
		return s.queue(ctx, tenant, id, incarnation, run, d, req)
	}
	// A DELETE during the first running-port probe must invalidate that probe.
	if d.Label == "" {
		err = s.writeOrigin(ctx, tenant, id, &projects.Publish{Port: d.Port}, func(db sqlx.ExtContext) error {
			return reserveOrigin(ctx, db, tenant, id, incarnation, run, &d)
		})
		if err != nil {
			return Deployment{}, err
		}
	}
	d.URL = previewurl.SubdomainURL(s.Domain, d.Label)
	return s.publishRunningPort(ctx, tenant, id, incarnation, run, d, req.CreatedBy)
}

func reserveOrigin(ctx context.Context, db sqlx.ExtContext, tenant, id, incarnation, run string, d *Deployment) error {
	if d.Label != "" {
		return nil
	}
	// The old origin and its dependent releases must never follow an ID reuse.
	if _, err := db.ExecContext(ctx, `DELETE FROM sandbox_apps a USING sandbox_instances s
        WHERE a.sandbox_id=s.id AND s.id=$1 AND s.workspace_incarnation=$2 AND a.incarnation<>$2 AND `+owner+`=$3`, id, incarnation, tenant); err != nil {
		return err
	}
	prefix := "app-"
	if d.Worker {
		prefix = workerPrefix
	}
	d.Label = prefix + strings.ReplaceAll(uuid.NewString(), "-", "")
	err := db.QueryRowxContext(ctx, `
            INSERT INTO sandbox_apps AS old
                (sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
            SELECT s.id,$2::text,$3,$4,$5,$6,$7,false,false,0 FROM sandbox_instances s
            WHERE s.id=$1 AND `+owner+`=$2 AND s.workspace_incarnation=$3 AND s.workspace_run_id=$4 AND `+live+`
            FOR UPDATE OF s
            ON CONFLICT (sandbox_id) DO NOTHING
            RETURNING revision`, id, tenant, incarnation, run, d.Label, storedPort(d.Worker, d.Port), d.HealthPath).Scan(&d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChanged
	}
	return err
}

// CheckHealth checks a running-port publish without changing its route.
func (s *Service) CheckHealth(ctx context.Context, id string, d *Deployment) {
	if d.Worker || !d.Published || (d.Active != "" && d.Active != d.PortRelease) {
		return
	}
	d.setActiveHealth(s.probe(ctx, id, *d) == nil)
}

func (s *Service) probe(ctx context.Context, id string, d Deployment) error {
	if d.Worker || d.Port < 1024 || d.Port > 65535 || d.Port == 8080 || d.HealthPath == "" {
		return ErrInvalid
	}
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
