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

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

var (
	LabelPattern   = regexp.MustCompile(`^app-[a-f0-9]{32}$`)
	ErrUnavailable = errors.New("a running sandbox with network access is required")
	ErrChanged     = errors.New("sandbox or deployment changed during readiness check")
	ErrUnhealthy   = errors.New("application did not return a successful HTTP readiness response")
	ErrInvalid     = errors.New("public must be true, port must be 1024-65535 except 8080, and health_path must be a local path")
)

type Service struct {
	// CanaryTenant limits both public routing and background work to one instance.
	// Empty means the operator explicitly enabled hosting for all tenants.
	CanaryTenant string
	DB           *sqlx.DB
	Dialer       sandbox.PortDialer
	Domain       previewurl.Config
	Runtime      Runtime
	DNS          DNSResolver
	// History records running app output to the sandbox log history. Nil leaves app logs off.
	History History
}

type Request struct {
	Source      *Source `json:"source,omitempty"`
	Rollback    string  `json:"rollback,omitempty"`
	Domain      *string `json:"domain,omitempty"`
	Public      bool    `json:"public"`
	Port        int     `json:"port"`
	HealthPath  string  `json:"health_path"`
	KeepRunning bool    `json:"keep_running"`
}

type Deployment struct {
	Domain      string    `json:"domain,omitempty"`
	Verified    bool      `json:"domain_verified"`
	History     []Release `json:"history,omitempty"`
	Targets     []Target  `json:"targets,omitempty"`
	Active      string    `json:"active_release,omitempty"`
	Pending     string    `json:"pending_release,omitempty"`
	Label       string    `json:"-"`
	URL         string    `json:"url,omitempty"`
	Port        int       `json:"port,omitempty"`
	HealthPath  string    `db:"health_path" json:"health_path,omitempty"`
	KeepRunning bool      `db:"keep_running" json:"keep_running"`
	Published   bool      `json:"published"`
	Healthy     *bool     `json:"healthy,omitempty"`
	Revision    int64     `json:"revision"`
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
	var d Deployment
	err := s.DB.GetContext(ctx, &d, `SELECT a.label,a.port,a.health_path,a.revision,a.keep_running,
 COALESCE(a.custom_domain,'') AS domain,COALESCE(a.verified_until>now(),false) AS verified,
 COALESCE(a.active_release,'') AS active,COALESCE(a.pending_release,'') AS pending,
 (a.published AND ((a.active_release IS NOT NULL AND s.desired_state='running')
  OR (a.run_id=s.workspace_run_id AND `+live+`))) AS published
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.sandbox_id=$1 AND a.tenant_id=$2`, id, tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, nil
	}
	if err != nil {
		return Deployment{}, err
	}
	d.URL = previewurl.SubdomainURL(s.Domain, d.Label)
	d.KeepRunning = d.KeepRunning && d.Published
	err = s.details(ctx, &d)
	return d, err
}

func (s *Service) Unpublish(ctx context.Context, tenant, id string) error {
	_, err := s.DB.ExecContext(ctx, `WITH cleared AS (
 UPDATE sandbox_apps a SET published=false,keep_running=false,active_release=NULL,pending_release=NULL,lease=NULL,lease_until=NULL,
 custom_domain=NULL, verified_until=NULL,
 revision=revision+1,updated_at=now() FROM sandbox_instances s
 WHERE `+sameApp+` AND a.sandbox_id=$1 AND a.tenant_id=$2 RETURNING a.label), retired AS (
 UPDATE sandbox_app_releases SET state='retired' WHERE app_label IN (SELECT label FROM cleared)
 AND state IN ('live','queued','building') RETURNING id)
 DELETE FROM sandbox_app_targets WHERE release_id IN (SELECT id FROM retired)`, id, tenant)
	return err
}

func (s *Service) Deploy(ctx context.Context, tenant, id string, req Request) (Deployment, error) {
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
	var run, incarnation string
	d := Deployment{Port: req.Port, HealthPath: req.HealthPath, Published: true, KeepRunning: req.KeepRunning}
	err = s.DB.QueryRowContext(ctx, `SELECT s.workspace_run_id,s.workspace_incarnation,COALESCE(a.label,''),COALESCE(a.revision,0)
 FROM sandbox_instances s LEFT JOIN sandbox_apps a ON `+sameApp+`
 WHERE s.id=$1 AND `+owner+`=$2 AND `+live, id, tenant).Scan(&run, &incarnation, &d.Label, &d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrUnavailable
	}
	if err != nil {
		return Deployment{}, err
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
		return s.queue(ctx, tenant, id, incarnation, d, *req.Source)
	}
	if err := s.probe(ctx, id, d); err != nil {
		return Deployment{}, err
	}

	// Check the original run and revision again after the network round trip.
	// Locking the instance orders this promotion against stops and idle decisions.
	err = s.DB.QueryRowContext(ctx, `
        WITH running AS (
            SELECT s.id FROM sandbox_instances s
            WHERE s.id=$1 AND `+owner+`=$2 AND s.workspace_incarnation=$3 AND s.workspace_run_id=$4 AND `+live+`
            FOR UPDATE OF s
        )
        UPDATE sandbox_apps a SET run_id=$4,port=$6,health_path=$7,keep_running=$8,
            published=true,active_release=NULL,pending_release=NULL,lease=NULL,lease_until=NULL,revision=revision+1,updated_at=now()
        FROM running WHERE a.sandbox_id=running.id AND a.tenant_id=$2 AND a.incarnation=$3
            AND a.label=$5 AND a.revision=$9 AND a.active_release IS NULL AND a.pending_release IS NULL
            AND NOT EXISTS(SELECT 1 FROM sandbox_app_targets t WHERE t.sandbox_id=running.id)
        RETURNING revision`, id, tenant, incarnation, run, d.Label, d.Port, d.HealthPath, d.KeepRunning, d.Revision).Scan(&d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrChanged
	}
	return d, err
}

// CheckHealth checks the current process without changing the routing decision.
func (s *Service) CheckHealth(ctx context.Context, id string, d *Deployment) {
	if d.Published {
		if d.Active != "" {
			_, err := s.Resolve(ctx, d.Label)
			healthy := err == nil
			d.Healthy = &healthy
			return
		}
		healthy := s.probe(ctx, id, *d) == nil
		d.Healthy = &healthy
	}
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
