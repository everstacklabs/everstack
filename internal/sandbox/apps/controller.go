package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	lifecycle "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

func logError(op string, err error) { slog.Warn("sandbox apps", "operation", op, "error", err) }
func (s *Service) process(parent context.Context, j job) {
	if j.Pending && j.Config.Push != nil {
		s.processPush(parent, j)
		return
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Minute)
	defer cancel()
	detail := ""
	defer func() {
		if parent.Err() != nil {
			return
		}
		if err := s.finish(parent, j, detail); err != nil {
			logError("finish", err)
		}
	}()
	if j.Config.Worker && strings.HasPrefix(j.Label, workerPrefix) && !s.Projects.EnabledFor(j.Tenant) {
		return
	}
	if err := s.Runtime.RequireSandboxBilling(j.Tenant); err != nil {
		detail = "Compute is paused or unavailable."
		return
	}
	// Recheck the persisted spec before adopting, recovering or starting a
	// unit. A worker cannot inherit an HTTP origin or a replica assignment.
	if len(j.Config.Machines) == 0 || j.Config.Machines[0].ID != j.ID || j.Config.Machines[0].Incarnation == "" ||
		j.Config.Minimum < 1 || j.Config.Minimum > len(j.Config.Machines) || strings.TrimSpace(j.Config.Start) == "" ||
		(!j.Config.Worker && (j.Config.RPM < 1 || !validPushPort(j.Config.Port))) {
		detail = "Invalid release settings."
		return
	}
	if j.Config.Worker != strings.HasPrefix(j.Label, workerPrefix) ||
		(j.Config.Worker && (j.Config.Port != 0 || j.Config.Health != "" || len(j.Config.Machines) != 1 ||
			j.Config.Minimum != 1 || j.Config.RPM != 0 || len(j.Config.Pool) != 0)) {
		detail = "Invalid deployment type or worker settings."
		return
	}
	if !j.Pending {
		s.reconcile(ctx, j)
		return
	}
	if err := s.recordPhase(ctx, j, "start"); err != nil {
		detail = "Cannot claim this release."
		return
	}
	run, err := s.currentRun(ctx, j, j.Config.Machines[0])
	if err != nil {
		detail = "The primary sandbox is unavailable."
		return
	}
	if detail = s.launch(ctx, &j, j.ID); detail != "" {
		return
	}
	if err = s.promote(ctx, j, run); err != nil {
		detail = "The sandbox or release changed during deployment."
		logError("promote", err)
		if j.Config.needsEnvironmentFile() {
			s.cancelUnit(parent, j, j.ID)
			return
		}
		// A transaction can fail after the unit bound its port. Only stop
		// an unpromoted candidate on the very same primary and lease. A
		// commit with an ambiguous result must never stop a live service.
		var pending bool
		if err := s.DB.GetContext(ctx, &pending, `SELECT EXISTS(
 SELECT 1 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.lease=$1 AND a.pending_release=$2 AND s.workspace_run_id=$3
 AND a.tenant_id=$4 AND `+live+`)`, j.Lease, j.Key, run, j.Tenant); err == nil && pending {
			s.stopUnit(ctx, j.ID, j.Key)
		}
	}
}

func (s *Service) currentRun(ctx context.Context, j job, m machine) (string, error) {
	var run string
	err := s.DB.GetContext(ctx, &run, `SELECT s.workspace_run_id FROM sandbox_instances s
 WHERE s.id=$1 AND s.workspace_incarnation=$2 AND `+owner+`=$3 AND `+live+`
 AND EXISTS(SELECT 1 FROM sandbox_apps WHERE tenant_id=$3 AND label=$4 AND lease=$5 AND (active_release=$6 OR pending_release=$6)
 AND (sandbox_id=s.id OR (s.agent_id IS NULL AND NOT s.persistent)))`, m.ID, m.Incarnation, j.Tenant, j.Label, j.Lease, j.Key)
	if err == nil && j.Pending && j.Config.Push != nil && (run == "" || run != j.push.boot) {
		return "", ErrChanged
	}
	return run, err
}

func (s *Service) guest(ctx context.Context, id string, timeout time.Duration, args ...string) (string, error) {
	result, err := s.Runtime.ExecBySandboxID(ctx, id, sandbox.ExecRequest{Command: args, WorkDir: "/workspace", Timeout: timeout, SilentLog: true, MaxOutputBytes: 8192})
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
		if r := commandReason(err, ""); r != "" {
			return "", r
		}
		return "", errors.New("guest command failed")
	}
	return strings.TrimSpace(result.Stdout), nil
}

func (s *Service) ready(ctx context.Context, j job, id string) bool {
	if j.Config.Worker {
		return s.workerReady(ctx, j.Tenant, id, j.Key)
	}
	return s.probe(ctx, id, Deployment{URL: previewurl.SubdomainURL(s.Domain, j.Label), Port: j.Config.Port, HealthPath: j.Config.Health}) == nil
}

// The build and start commands run as the guest sandbox user.
func (s *Service) launch(ctx context.Context, j *job, id string) (failure string) {
	cfg := j.Config
	j.push.reason = pushStartFailed
	if cfg.needsEnvironmentFile() && !(j.Pending && cfg.Push != nil) {
		defer func() {
			if failure != "" {
				s.cancelUnit(ctx, *j, id)
			}
		}()
	}
	unit := "evs-release-" + j.Key + ".service"
	var selected machine
	for _, m := range cfg.Machines {
		if m.ID == id {
			selected = m
			break
		}
	}
	if j.Pending && cfg.Push != nil {
		if !j.validPush() || j.push.attempt == 0 || j.push.head == nil || j.push.head.Ref != cfg.Push.Ref ||
			!s.PushEnabled(j.Tenant) || id != j.ID {
			j.push.reason = pushRunMissing
			return "Could not verify the approved release."
		}
		if _, err := s.currentRun(ctx, *j, selected); err != nil {
			j.push.reason = pushPolicyUnavailable
			return "Deployment canceled."
		}
	}
	env, err := s.releaseEnvironment(ctx, j.Tenant, j.Label, cfg.VariableVersion, j.Key)
	if err != nil {
		return "Could not load release variables."
	}
	j.redact = env.redactor()
	if s.unitActive(ctx, j.Tenant, id, j.Key) {
		if j.Pending && cfg.Push != nil && !j.push.canAdopt {
			j.push.reason = pushSHAMismatch
			return "The candidate checkout has not been verified."
		}
		// A worker may have lost its lease between starting a unit and
		// recording readiness. Reauthorize the exact boot before adoption.
		if cfg.needsEnvironmentFile() {
			run, err := s.currentRun(ctx, *j, selected)
			if err != nil {
				return "Deployment canceled."
			}
			if _, err = s.installEnvironment(ctx, *j, selected, run, env); err != nil {
				return "Could not restore the release environment."
			}
		}
		if s.ready(ctx, *j, id) {
			return ""
		}
		// Give systemd a chance to recover between failed probes. Do not
		// mutate a running checkout while it serves requests.
		j.push.reason = pushUnhealthy
		return "Service is running but not ready."
	}
	dir := "/workspace"
	if cfg.Repo != "" {
		j.push.reason = pushCheckoutFailed
		dir += "/.evs-releases/" + j.Key
		if detail := s.checkout(ctx, j, id, dir); detail != "" {
			return detail
		}
	}
	if cfg.Build != "" {
		j.push.reason = pushBuildFailed
		if err := s.recordPhase(ctx, *j, "build"); err != nil {
			return "Could not record build."
		}
		command := []string{"runuser", "-u", "sandbox", "--", "sh", "-ec", `cd "$1" && exec /bin/sh -ec "$2"`, "build", dir, cfg.Build}
		tag := "evs-build-" + j.Lease
		if j.Pending && releaseLogsAllowed(ctx, j.Tenant) {
			command = append([]string{"systemd-cat", "--identifier=" + tag}, command...)
		}
		err := s.followReleaseOutput(ctx, *j, id, "build", "SYSLOG_IDENTIFIER="+tag, func() error {
			return s.buildGuest(ctx, *j, id, command)
		})
		if err != nil {
			j.push.reason = commandReason(err, pushBuildFailed)
			return "Build failed. Check the build command and dependencies."
		}
	}
	if err := s.Runtime.RequireSandboxBilling(j.Tenant); err != nil {
		j.push.reason = reasonFor(err)
		return "Compute unavailable."
	}
	if j.Pending && cfg.Push != nil && !s.pushRetention(ctx, j.Tenant) {
		j.push.reason = pushPolicyUnavailable
		return "Could not verify deployment access."
	}
	j.push.reason = pushStartFailed
	run, err := s.currentRun(ctx, *j, selected)
	if err != nil {
		return "Deployment canceled."
	}
	// The unit name identifies the release. Never adopt an arbitrary listener
	// that happens to have come up on the requested port.
	if !cfg.Worker {
		if err := s.checkReleasePort(ctx, id, cfg.Port); err != nil {
			j.push.reason = reasonFor(err)
			return "Port unavailable. Choose an unused port."
		}
	}
	if err := s.recordReadiness(ctx, j); err != nil {
		return "Could not record readiness."
	}
	start := []string{"systemd-run", "--unit=" + unit, "--collect", "--uid=sandbox", "--property=Type=exec",
		"--property=Restart=always", "--property=RestartSec=" + releaseRestartDelay.String(), "--property=TimeoutStopSec=8s",
		"--property=StandardOutput=journal", "--property=StandardError=journal", "--working-directory=" + dir}
	if !cfg.Worker {
		start = append(start, "--setenv=PORT="+strconv.Itoa(cfg.Port))
	}
	if cfg.needsEnvironmentFile() {
		path, err := s.installEnvironment(ctx, *j, selected, run, env)
		if err != nil {
			if env.linked() {
				return "Could not establish the private database link."
			}
			if cfg.Worker && len(env) == 0 {
				return "Could not verify the worker's sandbox boot."
			}
			return "Could not install release variables."
		}
		start = append(start, "--property=EnvironmentFile="+path)
	}
	start = append(start, "--", "/bin/sh", "-ec", strings.ReplaceAll(cfg.Start, "$", "$$"))
	result, err := s.Runtime.ExecBySandboxID(ctx, id, sandbox.ExecRequest{
		Command: start, WorkDir: "/workspace", Timeout: 15 * time.Second, SilentLog: true, MaxOutputBytes: 8192,
	})
	if result != nil {
		s.captureReleaseOutput(ctx, *j, id, "start", result.Stdout, result.Stderr)
	}
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
		j.push.reason = commandReason(err, pushStartFailed)
		return "Could not start the guest service."
	}
	j.push.reason = pushUnhealthy
	err = s.followReleaseOutput(ctx, *j, id, "start", "_SYSTEMD_UNIT="+unit, func() error {
		if cfg.Worker {
			if s.workerReady(ctx, j.Tenant, id, j.Key) {
				return nil
			}
			return ErrUnhealthy
		}
		for attempt := 0; attempt < 20; attempt++ {
			if s.releaseHealthy(ctx, *j, id) {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		return ErrUnhealthy
	})
	if err == nil {
		return ""
	}
	if !errors.Is(err, ErrUnhealthy) {
		return "Readiness timed out."
	}
	s.recordUnitTail(ctx, *j, id)
	if cfg.Worker {
		return "Worker did not stay running. Check the start command and logs."
	}
	if !cfg.needsEnvironmentFile() && !(j.Pending && cfg.Push != nil) {
		s.stopUnit(ctx, id, j.Key)
	}
	return "Readiness failed. Check the port and health path."
}

func (s *Service) checkReleasePort(ctx context.Context, id string, port int) error {
	_, err := s.guest(ctx, id, 5*time.Second, "python3", "-c", `import socket,sys
s=socket.socket()
s.bind(("0.0.0.0",int(sys.argv[1])))`, strconv.Itoa(port))
	if err != nil {
		return commandReason(err, pushPortBusy)
	}
	return nil
}

func desired(c spec, requests, previous int, canShrink bool) int {
	n := max(c.Minimum, min(len(c.Machines), (requests+c.RPM-1)/c.RPM))
	if n < previous && !canShrink {
		return previous
	}
	return n
}

func (s *Service) reconcile(ctx context.Context, j job) {
	var previous int
	var shrink bool
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE t.wanted),a.last_scale<now()-interval '5 minutes'
 FROM sandbox_apps a JOIN sandbox_app_targets t ON t.release_id=a.active_release
 WHERE a.lease=$1 GROUP BY a.last_scale`, j.Lease).Scan(&previous, &shrink)
	if err != nil {
		return
	}
	n := previous
	if !j.Config.Worker && len(j.Config.Machines) > 1 {
		var requests int
		err = s.DB.GetContext(ctx, &requests, `SELECT COALESCE(sum(h.count),0) FROM sandbox_network_activity h JOIN sandbox_app_targets t ON h.sandbox_id=t.sandbox_id
   WHERE h.tenant_id=$1 AND t.release_id=$2 AND h.direction='in' AND h.target=$3
   AND h.minute=date_trunc('minute',now())-interval '1 minute'`, j.Tenant, j.Key, strconv.Itoa(j.Config.Port))
		if err == nil {
			n = desired(j.Config, requests, previous, shrink)
		}
	}
	repo := lifecycle.NewRepository(s.DB)
	healthy := 0
	for i, m := range j.Config.Machines {
		if ctx.Err() != nil {
			return
		}
		var state, goal, priorRun string
		// A worker recovering from an unhealthy probe must pass the settling
		// period again, even when systemd restarted it on the same boot.
		err := s.DB.QueryRowContext(ctx, `SELECT s.lifecycle_state,s.desired_state,
   CASE WHEN NOT $5 OR t.ready_until>now() THEN t.run_id ELSE '' END FROM sandbox_app_targets t
   JOIN sandbox_instances s ON s.id=t.sandbox_id AND s.workspace_incarnation=t.incarnation
   JOIN sandbox_apps a ON a.active_release=t.release_id AND a.lease=$1
   WHERE t.sandbox_id=$2 AND t.release_id=$3 AND `+owner+`=$4
   AND `+eligibleTarget+`
   AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')`, j.Lease, m.ID, j.Key, j.Tenant, j.Config.Worker).Scan(&state, &goal, &priorRun)
		if err != nil {
			continue
		}
		peer := lifecycle.AppReplica{ID: m.ID, Incarnation: m.Incarnation, Tenant: j.Tenant, Release: j.Key, Lease: j.Lease}
		need := i < n || healthy < j.Config.Minimum
		if !need {
			if i > 0 && state == "running" && goal == "running" {
				if err = repo.ScaleAppReplica(ctx, peer, lifecycle.DesireSleeping, 0, sandbox.TenantScope{}); err != nil {
					continue
				}
			}
			s.target(ctx, j, m, "", false, "Standby")
			continue
		}
		if i > 0 && state == "sleeping" && goal == "sleeping" {
			err = repo.ScaleAppReplica(ctx, peer, lifecycle.DesireRunning, s.Runtime.ConcurrentSandboxLimit(j.Tenant), s.Runtime.ConcurrencyScope(ctx, j.Tenant))
			detail := "Starting"
			if err != nil {
				detail = "Capacity unavailable"
			}
			s.target(ctx, j, m, "", true, detail)
			continue
		}
		run, err := s.currentRun(ctx, j, m)
		if err != nil {
			s.target(ctx, j, m, "", true, "Waiting for sandbox")
			continue
		}
		if priorRun != "" && priorRun == run && s.releaseHealthy(ctx, j, m.ID) {
			s.target(ctx, j, m, run, true, "Healthy")
			healthy++
			continue
		}
		s.target(ctx, j, m, "", true, "Recovering")
		if detail := s.launch(ctx, &j, m.ID); detail != "" {
			s.target(ctx, j, m, "", true, detail)
			continue
		}
		s.target(ctx, j, m, run, true, "Healthy")
		healthy++
	}
	if previous != n {
		_, _ = s.DB.ExecContext(ctx, `UPDATE sandbox_apps SET last_scale=now() WHERE lease=$1`, j.Lease)
	}
}

func (s *Service) target(ctx context.Context, j job, m machine, run string, wanted bool, detail string) {
	_, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_targets t SET wanted=$1,run_id=$2,detail=$3,
 ready_until=CASE WHEN $2<>'' THEN now()+interval '60 seconds' END FROM sandbox_apps a
 WHERE a.lease=$4 AND a.active_release=t.release_id AND t.sandbox_id=$5 AND t.incarnation=$6`, wanted, run, detail, j.Lease, m.ID, m.Incarnation)
	if err != nil {
		logError(fmt.Sprintf("record target %d", j.Config.Port), err)
	}
}

// Stop only units created by this controller, after the routing transaction
// commits. Never select processes by port or run cleanup on a reused ID.
func (s *Service) stopRetired(parent context.Context, j job, old string, raw []byte) {
	// Cleanup must not depend on recognizing all the old build settings.
	var cfg struct {
		Machines        []machine
		Worker          bool            `json:"worker"`
		VariableVersion string          `json:"variable_version"`
		BuildSettings   json.RawMessage `json:"build_settings"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return
	}
	cleanup := context.WithoutCancel(parent)
	unit := spec{Worker: cfg.Worker, VariableVersion: cfg.VariableVersion, BuildSettings: cfg.BuildSettings}
	if unit.needsEnvironmentFile() {
		ctx, stop := context.WithTimeout(cleanup, 20*time.Second)
		defer stop()
		s.reapUnits(ctx, j.Label, old)
		return
	}
	// A slow stop on one machine cannot exhaust the next ownership check.
	for _, m := range cfg.Machines {
		var owned bool
		ctx, cancel := context.WithTimeout(cleanup, 3*time.Second)
		err := s.DB.GetContext(ctx, &owned, `SELECT EXISTS(SELECT 1 FROM sandbox_instances s WHERE s.id=$1 AND s.workspace_incarnation=$2
        AND `+owner+`=$3 AND `+live+`)`, m.ID, m.Incarnation, j.Tenant)
		cancel()
		if err == nil && owned {
			s.stopUnit(cleanup, m.ID, old)
		}
	}
}
