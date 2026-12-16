package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/consentdigest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type Runtime interface {
	RequireSandboxBilling(string) error
	ExecBySandboxID(context.Context, string, sandbox.ExecRequest) (*sandbox.ExecResult, error)
	ObserveExec(context.Context, string, string, sandbox.ExecRequest) (*sandbox.ExecResult, error)
	CheckoutAuthenticatedGitHubRelease(ctx context.Context, tenantID, sandboxID, dir, url, ref string, access *github.RepositoryAccess, output func(string)) (string, error)
	ReleaseOutputRedactor(context.Context, string, string) func(string) string
	ConcurrentSandboxLimit(string) int
	ConcurrencyScope(context.Context, string) sandbox.TenantScope
}

// An empty repository starts a process in an existing workspace. Only a
// pinned Git checkout can be rebuilt on machines with different workspaces.
type Source struct {
	InstallationID int64    `json:"installation_id,omitempty"`
	Repo           string   `json:"repo,omitempty"`
	Ref            string   `json:"ref,omitempty"`
	Build          string   `json:"build,omitempty"`
	Start          string   `json:"start"`
	Pool           []string `json:"pool,omitempty"`
	Minimum        int      `json:"minimum"`
	RPM            int      `json:"rpm"`
}

func (c spec) needsEnvironmentFile() bool {
	return c.Worker || c.VariableVersion != ""
}

type machine = consentdigest.Machine
type Target struct {
	ID     string `json:"id"`
	Ready  bool   `json:"ready"`
	Wanted bool   `json:"wanted"`
	Detail string `json:"detail"`
}

var gitRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9./_-]{0,150}$`)
var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (s *Service) rollback(ctx context.Context, tenant, id string, req Request) (Deployment, error) {
	var raw []byte
	var sha string
	if req.Public == req.Worker || req.Source != nil || req.Variables.changed() {
		return Deployment{}, ErrInvalid
	}
	err := s.DB.QueryRowContext(ctx, `SELECT r.spec,r.commit_sha FROM sandbox_app_releases r JOIN sandbox_apps a ON a.label=r.app_label
 JOIN sandbox_instances s ON `+sameApp+` WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND r.id=$3 AND r.state IN ('live','retired')`, tenant, id, req.Rollback).Scan(&raw, &sha)
	if err != nil || !commitPattern.MatchString(sha) {
		return Deployment{}, ErrUnavailable
	}
	var previous spec
	if err = json.Unmarshal(raw, &previous); err != nil {
		return Deployment{}, err
	}
	// Replaying only Source would silently discard required execution steps.
	if !previous.flatSettings() {
		return Deployment{}, ErrSpec
	}
	if previous.Worker != req.Worker {
		return Deployment{}, ErrMode
	}
	previous.Ref = sha
	if req.Port == 0 {
		req.Port = previous.Port
	}
	return s.Deploy(ctx, tenant, id, Request{action: ActionRollback, Worker: previous.Worker, Public: req.Public, Port: req.Port, HealthPath: previous.Health, KeepRunning: true, Source: &previous.Source, CreatedBy: req.CreatedBy, Variables: req.Variables})
}

// Only the current managed source may be replayed by a variables-only edit.
// Pin its resolved commit and re-run all source, plan and replica checks.
func (s *Service) redeploy(ctx context.Context, tenant, id string, req Request) (Deployment, error) {
	if req.Public == req.Worker || req.Source != nil || req.Rollback != "" || req.Domain != nil || (!req.Worker && !req.Variables.changed()) {
		return Deployment{}, ErrInvalid
	}
	var raw []byte
	var sha string
	err := s.DB.QueryRowContext(ctx, `SELECT r.spec,r.commit_sha FROM sandbox_apps a
 JOIN sandbox_instances s ON `+sameApp+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.active_release
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND r.id=$3 AND a.published AND r.state='live'`, tenant, id, req.Redeploy).Scan(&raw, &sha)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrChanged
	}
	if err != nil {
		return Deployment{}, err
	}
	var previous spec
	if err = json.Unmarshal(raw, &previous); err != nil {
		return Deployment{}, err
	}
	// Replaying only Source would silently discard required execution steps.
	if !previous.flatSettings() {
		return Deployment{}, ErrSpec
	}
	if previous.Worker != req.Worker {
		return Deployment{}, ErrMode
	}
	if previous.Repo != "" {
		if !commitPattern.MatchString(sha) {
			return Deployment{}, ErrUnavailable
		}
		previous.Ref = sha
	}
	return s.Deploy(ctx, tenant, id, Request{action: ActionRedeploy, Worker: previous.Worker, Public: req.Public, Port: req.Port, HealthPath: previous.Health, KeepRunning: true, Source: &previous.Source, CreatedBy: req.CreatedBy, Variables: req.Variables, expectedActive: req.Redeploy})
}

func (s *Service) validateSource(ctx context.Context, tenant string, d Deployment, source Source) (Source, error) {
	if source.Ref == "" {
		source.Ref = "HEAD"
	}
	if source.Minimum == 0 {
		source.Minimum = 1
	}
	if d.Worker && (len(source.Pool) != 0 || source.Minimum != 1 || source.RPM != 0) {
		return Source{}, ErrWorker
	}
	if !d.Worker && source.RPM == 0 {
		source.RPM = 600
	}
	if !d.KeepRunning || strings.TrimSpace(source.Start) == "" || len(source.Start) > 512 || len(source.Build) > 1024 || len(source.Repo) > 512 ||
		strings.ContainsAny(source.Start+source.Build, "\x00\r\n") || len(source.Pool) > 7 || source.Minimum < 1 || source.Minimum > len(source.Pool)+1 ||
		(!d.Worker && (source.RPM < 1 || source.RPM > 1000000)) || !gitRef.MatchString(source.Ref) || strings.Contains(source.Ref, "..") ||
		source.InstallationID < 0 || (source.Repo == "" && (len(source.Pool) > 0 || source.InstallationID != 0)) {
		return Source{}, fmt.Errorf("%w: use a start command, keep-running and a valid GitHub source for replicas", ErrSpec)
	}
	if source.Repo != "" {
		if _, err := sandbox.GitHubCloneURL(source.Repo); err != nil {
			return Source{}, fmt.Errorf("%w: %w", ErrSpec, err)
		}
	}
	access, err := s.openGitHubRepository(ctx, tenant, source)
	access.Close(ctx)
	return source, err
}

func (s *Service) queue(ctx context.Context, tenant, id, inc, run string, d Deployment, req Request) (Deployment, error) {
	publish := &projects.Publish{Pool: req.Source.Pool, Port: d.Port}
	tx, err := s.beginWrite(ctx, tenant, id, publish, false)
	if err != nil {
		return Deployment{}, err
	}
	defer tx.Rollback()
	q := releaseSubmission{tenant: tenant, origin: id, incarnation: inc, boot: run, key: uuid.NewString(), actor: publish.ActivityActor, deployment: &d, request: req}
	if err = s.queueRelease(ctx, tx, &q, nil); err != nil {
		return Deployment{}, err
	}
	if err = tx.Commit(); err != nil {
		return Deployment{}, err
	}
	s.observeQueued(ctx, q.event)
	return s.Status(ctx, tenant, id)
}

type releaseSubmission struct {
	event                                         ReleaseEvent
	tenant, origin, incarnation, boot, key, actor string
	deployment                                    *Deployment
	request                                       Request
	push                                          *pushMarker
	linked                                        bool
}

// Both paths reserve the same slot, ports, bindings and release history.
// The caller owns the transaction so admission and the run link commit together.
func (s *Service) queueRelease(ctx context.Context, tx *sqlx.Tx, q *releaseSubmission, proof *pushauth.PushAuthority) error {
	tenant, id, inc, run, key, d, req := q.tenant, q.origin, q.incarnation, q.boot, q.key, q.deployment, q.request
	if (q.push != nil) != (proof != nil) {
		return projects.ErrForbidden
	}
	if p := q.push; p != nil && (!proof.Matches(tenant, p.Rule, p.Revision, p.Run, pushauth.Admission) || !sandbox.CanAccessPushMachine(proof, tenant, id, inc)) {
		return projects.ErrForbidden
	}
	source := *req.Source
	cfg := spec{Source: source, Worker: d.Worker, Port: d.Port, Health: d.HealthPath, Machines: []machine{{ID: id, Incarnation: inc}}, Push: q.push, Linked: q.linked}
	var err error
	var backend string
	if err := tx.GetContext(ctx, &backend, `SELECT s.backend FROM sandbox_instances s WHERE s.id=$1 AND `+owner+`=$2
 AND s.workspace_incarnation=$3 FOR UPDATE OF s`, id, tenant, inc); err != nil {
		return err
	}
	if !sandbox.SupportsGuestGitCheckout(backend) {
		return ErrManagedBackend
	}
	// A rejected initial release must not permanently assign the sandbox
	// a deployment type. Reserve the label in the queue transaction.
	if err := reserveOrigin(ctx, tx, tenant, id, inc, run, d); err != nil {
		return err
	}
	seen := map[string]bool{id: true}
	for _, peer := range source.Pool {
		if len(peer) > 255 || seen[peer] {
			return ErrSpec
		}
		if proof == nil && !s.CanAccessMachine(ctx, tenant, peer) {
			return ErrUnavailable
		}
		seen[peer] = true
		var identity string
		err = tx.QueryRowContext(ctx, `SELECT s.workspace_incarnation,s.backend FROM sandbox_instances s WHERE s.id=$1 AND `+owner+`=$2 AND s.agent_id IS NULL AND NOT s.persistent
   AND s.lifecycle_state IN ('running','sleeping') AND s.destroyed_at IS NULL
   AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
   AND NOT EXISTS (SELECT 1 FROM sandbox_apps a WHERE a.sandbox_id=s.id AND (a.published OR a.pending_release IS NOT NULL))
   AND NOT EXISTS (SELECT 1 FROM sandbox_app_targets t JOIN sandbox_apps a ON a.active_release=t.release_id WHERE t.sandbox_id=s.id AND a.label<>$3)`, peer, tenant, d.Label).Scan(&identity, &backend)
		if err != nil {
			return ErrUnavailable
		}
		if !sandbox.SupportsGuestGitCheckout(backend) {
			return ErrManagedBackend
		}
		if proof != nil && !sandbox.CanAccessPushMachine(proof, tenant, peer, identity) {
			return ErrUnavailable
		}
		cfg.Machines = append(cfg.Machines, machine{ID: peer, Incarnation: identity})
	}
	// Preserve the live release until the candidate passes readiness. A worker
	// has no listener to collide with. Consumers must tolerate overlap.
	res, err := tx.ExecContext(ctx, `UPDATE sandbox_apps SET pending_release=$1,next_check=now(),revision=revision+1,updated_at=now()
 WHERE label=$2 AND tenant_id=$3 AND revision=$4 AND pending_release IS NULL AND ($8 OR NOT published OR port<>$5)
 AND ($7::text='' OR active_release=$7)
 AND NOT EXISTS (SELECT 1 FROM sandbox_app_targets t JOIN sandbox_apps other ON other.active_release=t.release_id
 WHERE t.sandbox_id=$6 AND other.label<>$2)`, key, d.Label, tenant, d.Revision, d.Port, id, req.expectedActive, d.Worker)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrBusy
	}
	if err = s.stageReleaseEnvironment(ctx, tx, tenant, d.Label, req.Variables, &cfg, false, proof); err != nil {
		return err
	}
	if cfg.Linked {
		if err = reserveLinks(ctx, tx, tenant, len(cfg.Machines)); err != nil {
			return err
		}
	}
	cfg.HostingActor = q.actor
	if err = s.checkRelease(ctx, tx, q, cfg); err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_releases(id,app_label,spec,state,created_by) VALUES($1,$2,$3,'queued',$4)`, key, d.Label, string(raw), req.CreatedBy); err != nil {
		return err
	}
	if err := pruneReleaseHistory(ctx, tx, tenant, id, d.Label); err != nil {
		return err
	}
	return nil
}

const releaseHistoryLimit = 20

// The caller holds the app row lock and has inserted the new release. Older
// active, published-port and pending releases are kept until their pointers
// are cleared. Deleting a release also deletes its logs.
func pruneReleaseHistory(ctx context.Context, tx *sqlx.Tx, tenant, id, label string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sandbox_app_releases r USING sandbox_apps a
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND a.label=$3 AND r.app_label=a.label
 AND r.id IS DISTINCT FROM a.active_release AND r.id IS DISTINCT FROM a.pending_release
 AND r.id IS DISTINCT FROM a.port_release
 AND r.id IN (SELECT id FROM sandbox_app_releases WHERE app_label=$3
              ORDER BY created_at DESC,id DESC OFFSET $4)`, tenant, id, label, releaseHistoryLimit)
	return err
}

var (
	ErrBusy = errors.New("a deployment is pending or that port is live, choose a different port")
	ErrSpec = errors.New("invalid release settings")
)

type job struct {
	redact                                func(string) string
	push                                  pushAttempt
	Label, Tenant, ID, Key, Lease, Commit string
	Pending                               bool
	Config                                spec
}

// Claims are persisted, so a crashed gateway can lose its lease without
// preventing another replica from completing the rollout.
func (s *Service) claim(ctx context.Context, busyTenants ...string) (job, error) {
	var j job
	var raw []byte
	j.Lease = uuid.NewString()
	var marked bool
	// Prefer a compatible candidate. An older gateway can still recover the
	// serving release on a new boot and reconcile its pool every ten seconds.
	// Leave that interval open for a gateway that can handle the candidate.
	err := s.DB.QueryRowContext(ctx, `WITH candidate AS (
 SELECT a.label,r.id,r.id IS NOT DISTINCT FROM a.pending_release AS pending
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id IN (a.pending_release,a.active_release)
 WHERE jsonb_typeof(r.spec)='object'
 AND ((r.id=a.pending_release AND (NOT (r.spec ? 'requires') OR
       (jsonb_typeof(r.spec->'requires')='array'
        AND r.spec->'requires' <@ to_jsonb(COALESCE($5::text[], '{}')))))
   OR (r.id=a.active_release AND r.id IS DISTINCT FROM a.pending_release AND r.state='live'
       AND (a.pending_release IS NULL OR a.next_check<=now()-interval '10 seconds' OR EXISTS (
         SELECT 1 FROM sandbox_app_targets t WHERE t.release_id=r.id AND t.sandbox_id=s.id
           AND t.incarnation=s.workspace_incarnation AND t.run_id<>'' AND t.run_id<>s.workspace_run_id))))
 AND ($2::text='' OR a.tenant_id=$2) AND a.tenant_id <> ALL(COALESCE($3::text[], '{}'))
 AND (a.label NOT LIKE 'worker-%' OR a.tenant_id=ANY($4::text[]))
 AND a.next_check<=now() AND (a.lease_until IS NULL OR a.lease_until<now()) AND s.desired_state='running'
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
 ORDER BY a.next_check,pending DESC,a.label LIMIT 1 FOR UPDATE OF a SKIP LOCKED)
 UPDATE sandbox_apps a SET lease=$1,lease_until=now()+interval '7 minutes'
 FROM candidate c,sandbox_app_releases r WHERE a.label=c.label AND r.app_label=a.label AND r.id=c.id
 RETURNING a.label,a.tenant_id,a.sandbox_id,r.id,
 CASE WHEN c.pending THEN r.spec ELSE r.spec - 'requires' END,
 r.commit_sha,c.pending,r.spec ? 'push'`,
		j.Lease, s.CanaryTenant, pq.Array(busyTenants), s.hostingInstances(), pq.Array(s.SpecKeys.names())).Scan(&j.Label, &j.Tenant, &j.ID, &j.Key, &raw, &j.Commit, &j.Pending, &marked)
	if err == nil {
		err = json.Unmarshal(raw, &j.Config)
		if j.Pending && (err != nil || marked != (j.Config.Push != nil) || s.SpecKeys.validatePending(j.Config) != nil) {
			// Unknown reader requirements were excluded before taking the lease.
			// A known but corrupt candidate cannot win every subsequent claim
			// over the serving release. Preserve the push run's cleanup path.
			if marked {
				j.Config = spec{Push: &pushMarker{}}
				return j, nil
			}
			j.Config = spec{}
			if err := s.finish(ctx, j, "Invalid release settings."); err != nil {
				return job{}, err
			}
			return job{}, ErrSpec
		}
		if err != nil {
			// Leave a corrupt serving release untouched. Never expose decoder
			// errors, which may include private settings.
			_, err = s.DB.ExecContext(ctx, `UPDATE sandbox_apps SET lease=NULL,lease_until=NULL,next_check=now()+interval '30 seconds'
 WHERE tenant_id=$1 AND label=$2 AND $3 IN (pending_release,active_release) AND lease=$4`, j.Tenant, j.Label, j.Key, j.Lease)
			if err != nil {
				return job{}, err
			}
			return job{}, ErrSpec
		}
	}
	return j, err
}

func (s *Service) finish(ctx context.Context, j job, detail string) error {
	if j.Pending && j.Config.Push != nil {
		return ErrChanged
	}
	started := time.Now()
	// Hand off a waiting candidate immediately only after the primary is
	// healthy on its current boot. A stale run can bypass the normal probe
	// interval in claim, so failed or incomplete recovery must back off here.
	result, err := s.DB.ExecContext(ctx, `WITH done AS (
 UPDATE sandbox_apps a SET lease=NULL,lease_until=NULL,
 next_check=CASE WHEN active_release=$2 AND pending_release IS NOT NULL AND $3='' AND EXISTS (
   SELECT 1 FROM sandbox_instances s JOIN sandbox_app_targets t ON t.sandbox_id=s.id AND t.incarnation=s.workspace_incarnation
   WHERE `+sameApp+` AND t.release_id=$2 AND t.run_id<>'' AND t.run_id=s.workspace_run_id AND t.ready_until>now()
 ) THEN now() ELSE now()+interval '10 seconds' END,
 pending_release=CASE WHEN pending_release=$2 AND $3<>'' THEN NULL ELSE pending_release END
 WHERE lease=$1 RETURNING label,active_release), revoked AS (
 DELETE FROM sandbox_app_link_targets WHERE lease=$1 AND release_id=$2 AND $3<>'' AND app_label IN (SELECT label FROM done WHERE active_release IS DISTINCT FROM $2))
 UPDATE sandbox_app_releases SET state='failed',detail=$3,finished_at=now() WHERE id=$2 AND app_label IN (SELECT label FROM done)
 AND $3<>'' AND state IN ('building','queued')`, j.Lease, j.Key, detail)
	if err == nil && detail != "" && s.Projects.For(j.Tenant) != nil {
		if n, _ := result.RowsAffected(); n == 1 {
			s.Projects.ReleaseFailed(ctx, j.Tenant, j.Label, j.Key, started)
			s.observeFinished(ctx, j.releaseEvent(), "failed")
		}
	}
	return err
}

func (s *Service) promote(ctx context.Context, j job, run string) error {
	var head github.PushHead
	if j.Config.Push != nil {
		var err error
		head, err = s.candidateHead(ctx, j)
		if err != nil {
			return err
		}
		head.Access.Close(ctx)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		return s.promoteRelease(ctx, j, run, head)
	}
	return s.promoteRelease(ctx, j, run, head)
}

func (s *Service) promoteRelease(ctx context.Context, j job, run string, head github.PushHead) error {
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if m := j.Config.Push; m != nil {
		w, err := s.lockPushPhase(ctx, tx, *m, j.Config, pushauth.Promotion, &j, head.Access != nil)
		if err != nil {
			return err
		}
		if head.Missing || head.SHA != m.SHA {
			return pushSuperseded
		}
		if w.boot != run || j.Config.PushBoot != run || j.Commit != m.SHA || w.run.Attempts != j.push.attempt || j.push.attempt == 0 {
			return pushRunMissing
		}
	}
	var old, backend, checkedOut string
	var marked bool
	if err = tx.QueryRowxContext(ctx, `SELECT COALESCE(a.active_release,a.port_release,''),s.backend,r.spec ? 'push',r.commit_sha
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
 WHERE a.lease=$1 AND a.pending_release=$2 AND s.workspace_run_id=$3 AND a.lease_until>clock_timestamp()
 AND a.tenant_id=$4 AND a.sandbox_id=$5 AND a.label=$6 AND `+live+` FOR UPDATE OF a,s,r`, j.Lease, j.Key, run, j.Tenant, j.ID, j.Label).Scan(&old, &backend, &marked, &checkedOut); err != nil {
		return err
	}
	if marked != (j.Config.Push != nil) {
		return pushRunMissing
	}
	if marked && checkedOut != j.Config.Push.SHA {
		return pushSHAMismatch
	}
	if !sandbox.SupportsGuestGitCheckout(backend) {
		return ErrManagedBackend
	}
	// A subsequent deployment can prune this release after we commit.
	var retiredSpec []byte
	err = tx.GetContext(ctx, &retiredSpec, `UPDATE sandbox_app_releases SET state='retired'
 WHERE id=$1 AND app_label=$2 RETURNING spec`, old, j.Label)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_targets t USING sandbox_app_releases r
 WHERE t.release_id=r.id AND r.app_label=$1`, j.Label); err != nil {
		return err
	}
	for i, m := range j.Config.Machines {
		// A build can outlast an assignment or even the sandbox itself.
		// Lock and recheck every peer before reserving its ID for this app.
		if i > 0 {
			if err = tx.GetContext(ctx, &backend, `SELECT s.backend FROM sandbox_instances s
 WHERE s.id=$1 AND s.workspace_incarnation=$2 AND `+owner+`=$3
 AND s.agent_id IS NULL AND NOT s.persistent AND s.destroyed_at IS NULL
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
 AND NOT EXISTS (SELECT 1 FROM sandbox_apps x WHERE x.sandbox_id=s.id AND (x.published OR x.pending_release IS NOT NULL))
 FOR UPDATE OF s`, m.ID, m.Incarnation, j.Tenant); err != nil {
				return err
			}
			if !sandbox.SupportsGuestGitCheckout(backend) {
				return ErrManagedBackend
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted,ready_until)
 VALUES($1,$2,$3,CASE WHEN $5=0 THEN $4 ELSE '' END,$5,$6,CASE WHEN $5=0 THEN now()+interval '60 seconds' END)`,
			m.ID, j.Key, m.Incarnation, run, i, i < j.Config.Minimum)
		if err != nil {
			return err
		}
	}
	if j.Config.Linked {
		if err = s.checkPromotionLink(ctx, tx, j, run); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE sandbox_app_releases SET state='live',commit_sha=$2,detail='',live_at=now(),finished_at=now() WHERE id=$1 AND app_label=$3`, j.Key, j.Commit, j.Label); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE sandbox_apps SET active_release=$1,pending_release=NULL,port_release=NULL,port=$2,health_path=$3,keep_running=true,
 run_id=$4,published=true,updated_at=now(),last_scale=now(),
 custom_domain=CASE WHEN $6 THEN NULL ELSE custom_domain END,verified_until=CASE WHEN $6 THEN NULL ELSE verified_until END
 WHERE lease=$5 AND tenant_id=$7 AND label=$8 AND pending_release=$1 AND lease_until>clock_timestamp()`,
		j.Key, storedPort(j.Config.Worker, j.Config.Port), j.Config.Health, run, j.Lease, j.Config.Worker, j.Tenant, j.Label)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrChanged
	}
	if marked {
		err = recordPushServed(ctx, tx, j)
	} else {
		if err = s.manualPushChange(ctx, tx, j.Tenant, j.ID, j.Label, j.Config.HostingActor, false); err != nil {
			return err
		}
		err = s.Projects.ReleaseServed(ctx, tx, j.Tenant, j.Label, j.Key, j.Config.HostingActor)
	}
	if err != nil {
		return err
	}
	if err = pruneEnvironments(ctx, tx, j.Tenant, j.Label); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_link_targets WHERE tenant_id=$1 AND app_label=$2 AND release_id<>$3`, j.Tenant, j.Label, j.Key); err != nil {
		return err
	}
	s.Projects.AppMembershipTx(ctx, tx, j.Tenant, j.Label, projects.MembershipPromoted)
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(retiredSpec) > 0 {
		s.stopRetired(ctx, j, old, retiredSpec)
	}
	s.observeFinished(ctx, j.releaseEvent(), "live")
	return nil
}

const (
	gatewayAppJobLimit = 8
	tenantAppJobLimit  = 2
)

func (s *Service) Run(ctx context.Context) {
	s.SpecKeys.wiring.Freeze()
	s.ReleaseGuards.wiring.Freeze()
	s.VariableReferences.wiring.Freeze()
	s.ConsentParts.Freeze()
	if s.Projects != nil {
		s.Projects.Guards.Freeze()
	}
	if s.Push != nil && s.Projects != nil && len(s.Projects.Instances) > 0 {
		go s.runPushReconciler(ctx)
	}
	if s.Previews != nil && s.Projects != nil && len(s.Projects.Instances) > 0 {
		for range 2 {
			go s.runPreviews(ctx)
		}
	}
	if s.VariablesEnabled() || s.WorkersEnabled() {
		go s.runUnitCleanup(ctx)
	}
	if s.Databases != nil {
		go s.Databases.Run(ctx)
		go s.superviseLinks(ctx)
	}
	go s.renew(ctx)
	go s.monitor(ctx)
	go s.follow(ctx)
	s.runJobs(ctx)
}

func (s *Service) runJobs(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	completed := make(chan string, gatewayAppJobLimit)
	active := 0
	byTenant := make(map[string]int)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case tenant := <-completed:
			active--
			byTenant[tenant]--
			if byTenant[tenant] == 0 {
				delete(byTenant, tenant)
			}
		}
		for ctx.Err() == nil && active < gatewayAppJobLimit {
			var busyTenants []string
			for tenant, count := range byTenant {
				if count >= tenantAppJobLimit {
					busyTenants = append(busyTenants, tenant)
				}
			}
			j, err := s.claim(ctx, busyTenants...)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
					logError("claim", err)
				}
				break
			}
			active++
			byTenant[j.Tenant]++
			go func() {
				defer func() { completed <- j.Tenant }()
				s.process(ctx, j)
			}()
		}
	}
}
