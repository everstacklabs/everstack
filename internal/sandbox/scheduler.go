package sandbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/robfig/cron/v3"
)

// CronNotifier is called when a cron job with channel notification fires.
// Implemented by the channel manager to send messages back to messaging platforms.
type CronNotifier interface {
	// SendCronNotificationForTenant must refuse a channel config that does not
	// belong to tenantID: the ID comes from the stored cron row.
	SendCronNotificationForTenant(ctx context.Context, tenantID, channelConfigID, channelRef, threadRef, message string) error
}

// CronScheduler periodically checks for due cron jobs and executes them.
// Follows the Reaper pattern: cancel func + done channel + ticker.
type CronScheduler struct {
	manager  *SandboxManager
	interval time.Duration
	parser   cron.Parser
	cancel   context.CancelFunc
	done     chan struct{}
	notifier CronNotifier // optional: sends channel notifications when crons fire

	// tenantActiveFn reports whether a tenant's instance may run compute.
	// Nil falls back to the manager's gate (and from there to "active").
	tenantActiveFn atomic.Pointer[func(ctx context.Context, tenantID string) bool]
}

// SandboxCron represents a cron schedule for automated sandbox execution.
type SandboxCron struct {
	ID             int64           `json:"id" db:"id"`
	TenantID       string          `json:"tenant_id" db:"tenant_id"`
	SandboxID      string          `json:"sandbox_id" db:"sandbox_id"`
	SessionID      string          `json:"session_id" db:"session_id"`
	Name           string          `json:"name" db:"name"`
	Schedule       string          `json:"schedule" db:"schedule"`
	Command        string          `json:"command" db:"command"`
	WorkDir        string          `json:"work_dir" db:"work_dir"`
	TimeoutSeconds int             `json:"timeout_seconds" db:"timeout_seconds"`
	Enabled        bool            `json:"enabled" db:"enabled"`
	LastRunAt      *time.Time      `json:"last_run_at,omitempty" db:"last_run_at"`
	NextRunAt      *time.Time      `json:"next_run_at,omitempty" db:"next_run_at"`
	RunCount       int             `json:"run_count" db:"run_count"`
	ErrorCount     int             `json:"error_count" db:"error_count"`
	LastError      sql.NullString  `json:"last_error,omitempty" db:"last_error"`
	AutoRecreate   bool            `json:"auto_recreate" db:"auto_recreate"`
	SandboxConfig  json.RawMessage `json:"sandbox_config" db:"sandbox_config"`
	CreatedAt      time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at" db:"updated_at"`

	// Channel notification — when set, the scheduler sends a message to
	// the originating channel when the cron fires.
	ChannelConfigID sql.NullString `json:"channel_config_id,omitempty" db:"channel_config_id"`
	ChannelRef      sql.NullString `json:"channel_ref,omitempty" db:"channel_ref"`
	ThreadRef       sql.NullString `json:"thread_ref,omitempty" db:"thread_ref"`
	NotifyMessage   sql.NullString `json:"notify_message,omitempty" db:"notify_message"`
}

// NewCronScheduler creates and starts a new cron scheduler.
func NewCronScheduler(manager *SandboxManager, interval time.Duration) *CronScheduler {
	ctx, cancel := context.WithCancel(context.Background())
	s := &CronScheduler{
		manager:  manager,
		interval: interval,
		parser:   cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	go s.run(ctx)
	return s
}

func (s *CronScheduler) run(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

func (s *CronScheduler) tick() {
	db := s.manager.DB()
	if db == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Query due crons using advisory lock to prevent double execution
	var crons []SandboxCron
	const q = `
		SELECT * FROM sandbox_crons
		WHERE enabled = true AND next_run_at <= NOW()
		ORDER BY next_run_at ASC
		LIMIT 20`

	if err := db.SelectContext(ctx, &crons, q); err != nil {
		logger.WithFields("error", err.Error()).Debug("cron_scheduler: failed to query due crons")
		return
	}

	for _, c := range crons {
		s.executeCron(ctx, c)
	}
}

func (s *CronScheduler) executeCron(ctx context.Context, c SandboxCron) {
	db := s.manager.DB()
	start := time.Now()

	// Try advisory lock to prevent double execution
	var locked bool
	lockKey := fmt.Sprintf("cron_%d", c.ID)
	_ = db.GetContext(ctx, &locked, `SELECT pg_try_advisory_lock(hashtext($1))`, lockKey)
	if !locked {
		return
	}
	defer db.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, lockKey)

	// A paused instance runs no compute. Still advance next_run_at exactly as
	// a run would: the due query is LIMIT 20 ordered by next_run_at, so rows
	// left in the past would starve every other tenant's crons.
	if !s.tenantActive(ctx, c.TenantID) {
		logger.WithFields("cron_id", c.ID, "tenant_id", c.TenantID, "sandbox_id", c.SandboxID).
			Info("cron_scheduler: skipping cron; instance is paused")
		db.ExecContext(ctx, `
			UPDATE sandbox_crons SET
				next_run_at = $1,
				updated_at = NOW()
			WHERE id = $2 AND tenant_id = $3`, s.calculateNextRun(c.Schedule), c.ID, c.TenantID)
		go s.manager.recordCronSkipped(c, "instance is paused")
		return
	}

	jobCtx, policyErr := s.manager.storedJob(ctx, c.TenantID, c.SandboxID, c.SessionID)
	if policyErr != nil {
		s.skipStoredCron(ctx, c, policyErr)
		return
	}
	ctx = jobCtx
	logger.WithFields("cron_id", c.ID).
		Info("cron_scheduler: executing cron job")

	// Get or recreate sandbox
	var inst *Instance
	var err error
	skipReason := ""
	if c.AutoRecreate && len(c.SandboxConfig) > 0 {
		inst, err = s.manager.GetOrRecreate(ctx, c.SessionID, c.TenantID, c.SandboxConfig)
		if errors.Is(err, errJobMoved) || errors.Is(err, ErrProductionUnavailable) {
			s.skipStoredCron(ctx, c, err)
			return
		}
		if err != nil {
			skipReason = "sandbox could not be started"
		}
	} else {
		inst, _ = s.manager.GetInstance(c.SessionID)
		if inst == nil || !processWatchRunning(inst) {
			err = ErrSandboxNotRunning
			skipReason = "sandbox is not running"
		}
	}

	// The job runs by session id. Refuse when that session leads to a
	// sandbox of a different tenant than the job's, whatever was stored on
	// the job when it was created.
	// The in-memory check alone trusts an instance with no tenant; the
	// manager's check asks the database in that case.
	if err == nil && (!instanceBelongsToTenant(inst, c.TenantID) ||
		s.manager.SessionUsableByTenant(ctx, c.SessionID, c.TenantID) != nil) {
		logger.WithFields("cron_id", c.ID, "tenant_id", c.TenantID).
			Warn("cron_scheduler: session belongs to another tenant's sandbox; refusing")
		err = ErrSandboxNotRunning
		skipReason = "sandbox session is unavailable"
	}

	var execErr string
	var execOutput string
	var durationMs int64
	if err != nil {
		execErr = err.Error()
	} else {
		result, execError := s.execCronCommand(ctx, c)
		durationMs = time.Since(start).Milliseconds()
		if execError != nil {
			execErr = execError.Error()
			if errors.Is(execError, errJobMoved) || errors.Is(execError, ErrProductionUnavailable) {
				s.skipStoredCron(ctx, c, execError)
				return
			}
			if errors.Is(execError, ErrSandboxNotRunning) {
				skipReason = "sandbox stopped before execution"
			} else if errors.Is(execError, ErrSessionOwnedElsewhere) {
				skipReason = "sandbox session is unavailable"
			}
		} else if result == nil {
			execErr = "cron execution returned no result"
		} else if result.ExitCode != 0 {
			execErr = formatCronExitError(result)
		}
		if result != nil {
			execOutput = strings.TrimSpace(strings.TrimSpace(result.Stdout) + "\n" + strings.TrimSpace(result.Stderr))
		}
	}

	if inst != nil {
		redact := loghistory.EnvironmentRedactor(inst.Config.EnvVars)
		execErr = loghistory.RedactString(redact(execErr))
		execOutput = loghistory.RedactString(redact(execOutput))
	}

	// Send channel notification if configured
	if s.notifier != nil && c.ChannelConfigID.Valid && c.ChannelRef.Valid {
		notifyMsg := c.NotifyMessage.String
		if notifyMsg == "" {
			// Use command output as the notification, or fall back to cron name
			notifyMsg = execOutput
			if notifyMsg == "" {
				notifyMsg = fmt.Sprintf("Cron job \"%s\" completed.", c.Name)
			}
		}
		if execErr != "" {
			notifyMsg = fmt.Sprintf("Cron job \"%s\" failed: %s", c.Name, execErr)
		}
		if notifyErr := s.notifier.SendCronNotificationForTenant(ctx, c.TenantID, c.ChannelConfigID.String, c.ChannelRef.String, c.ThreadRef.String, notifyMsg); notifyErr != nil {
			logger.WithFields("cron_id", c.ID, "error", notifyErr.Error()).
				Warn("cron_scheduler: failed to send channel notification")
		}
	}

	// Reset keep-warm clock to end-of-execution.
	s.manager.touchLastUsed(c.SessionID)

	// Record trigger
	const triggerQ = `
		INSERT INTO sandbox_triggers
			(trigger_type, trigger_id, sandbox_id, status, error, duration_ms)
		VALUES ('cron', $1, $2, $3, NULLIF($4, ''), $5)`
	status := "completed"
	if execErr != "" {
		status = "failed"
	}
	db.ExecContext(ctx, triggerQ, c.ID, c.SandboxID, status, execErr, durationMs)

	// Record sandbox event. The run went to inst.ID, which can differ from
	// the stored c.SandboxID after a recreate; the event follows the exec.
	switch {
	case skipReason != "":
		go s.manager.recordCronSkipped(c, skipReason)
	case err == nil && inst != nil:
		go s.manager.recordEvent(inst.ID, c.SessionID, c.TenantID, EventCronTrigger, fmt.Sprintf("Cron '%s' executed", loghistory.EnvironmentRedactor(inst.Config.EnvVars)(c.Name)), map[string]interface{}{
			"cron_id":  c.ID,
			"schedule": c.Schedule,
			"status":   status,
		}, &durationMs, execErr)
	}

	// Update cron: next_run_at, run_count, error_count
	nextRun := s.calculateNextRun(c.Schedule)
	updateQ := `
		UPDATE sandbox_crons SET
			last_run_at = NOW(),
			next_run_at = $1,
			run_count = run_count + 1,
			error_count = CASE WHEN $2 = '' THEN error_count ELSE error_count + 1 END,
			last_error = NULLIF($2, ''),
			updated_at = NOW()
		WHERE id = $3 AND tenant_id = $4`
	db.ExecContext(ctx, updateQ, nextRun, execErr, c.ID, c.TenantID)
}

// The trigger history is visible to the job owner. Advance the schedule
// without counting a refused invocation as a run.
func (s *CronScheduler) skipStoredCron(ctx context.Context, c SandboxCron, reason error) {
	const q = `WITH skipped AS (
		UPDATE sandbox_crons SET next_run_at=$1,last_error=$2,updated_at=NOW()
		WHERE id=$3 AND tenant_id=$4 AND sandbox_id=$5 AND session_id=$6
		RETURNING id, sandbox_id
	)
	INSERT INTO sandbox_triggers (trigger_type,trigger_id,sandbox_id,status,error)
	SELECT 'cron',id,sandbox_id,'skipped',$2 FROM skipped`
	if _, err := s.manager.DB().ExecContext(ctx, q, s.calculateNextRun(c.Schedule), reason.Error(), c.ID, c.TenantID, c.SandboxID, c.SessionID); err != nil {
		logger.WithFields("cron_id", c.ID).Warn("cron_scheduler: could not record skipped job")
	}
	go s.manager.recordCronSkipped(c, reason.Error())
}

func (s *CronScheduler) execCronCommand(ctx context.Context, c SandboxCron) (*ExecResult, error) {
	baseReq := automationRequest(ExecRequest{
		Command: cronCommandArgs(c.Command),
		WorkDir: c.WorkDir,
		Timeout: time.Duration(c.TimeoutSeconds) * time.Second,
	}, c.TenantID, "cron", c.Name)
	result, err := s.manager.Exec(ctx, c.SessionID, baseReq)
	if err != nil {
		return result, err
	}
	if result == nil || result.ExitCode != 126 {
		return result, nil
	}

	fallbackCmd := cronInterpreterFallback(c.Command)
	if len(fallbackCmd) == 0 {
		return result, nil
	}

	logger.WithFields("cron_id", c.ID).
		Info("cron_scheduler: retrying cron with interpreter fallback")

	fallbackReq := automationRequest(ExecRequest{
		Command: fallbackCmd,
		WorkDir: c.WorkDir,
		Timeout: time.Duration(c.TimeoutSeconds) * time.Second,
	}, c.TenantID, "cron", c.Name)
	return s.manager.Exec(ctx, c.SessionID, fallbackReq)
}

func cronCommandArgs(command string) []string {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return []string{"sh", "-c", command}
	}
	// Always wrap cron commands in a shell — they are inherently shell
	// commands and may contain env var prefixes (TZ=...), pipes, redirects,
	// or other constructs that require shell interpretation.
	return []string{"sh", "-c", trimmed}
}

func cronInterpreterFallback(command string) []string {
	parts := strings.Fields(strings.TrimSpace(command))
	if len(parts) != 1 {
		return nil
	}

	script := parts[0]
	switch strings.ToLower(filepath.Ext(script)) {
	case ".py":
		return []string{"python3", script}
	case ".sh":
		return []string{"sh", script}
	case ".js":
		return []string{"node", script}
	case ".ts":
		return []string{"bun", script}
	default:
		return nil
	}
}

func formatCronExitError(result *ExecResult) string {
	if result == nil {
		return "execution failed"
	}
	stderr := strings.TrimSpace(result.Stderr)
	stdout := strings.TrimSpace(result.Stdout)
	if stderr != "" {
		return fmt.Sprintf("exit code %d: %s", result.ExitCode, stderr)
	}
	if stdout != "" {
		return fmt.Sprintf("exit code %d: %s", result.ExitCode, stdout)
	}
	return fmt.Sprintf("exit code %d", result.ExitCode)
}

func (s *CronScheduler) calculateNextRun(schedule string) *time.Time {
	sched, err := s.parser.Parse(schedule)
	if err != nil {
		return nil
	}
	next := sched.Next(time.Now())
	return &next
}

// RunCronNow executes a tenant-owned persisted cron immediately.
func (m *SandboxManager) RunCronNow(ctx context.Context, cronID int64, tenantID string) error {
	if m == nil || m.DB() == nil {
		return fmt.Errorf("database not available")
	}

	var c SandboxCron
	if err := m.DB().GetContext(ctx, &c, `SELECT * FROM sandbox_crons WHERE id = $1 AND tenant_id = $2`, cronID, tenantID); err != nil {
		return fmt.Errorf("load cron %d: %w", cronID, err)
	}

	if err := m.CheckMachineWrite(ctx, c.TenantID, c.SandboxID, c.SessionID); err != nil {
		return err
	}
	scheduler := &CronScheduler{
		manager: m,
		parser:  cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
	}
	scheduler.executeCron(ctx, c)
	return nil
}

// SetTenantActiveFn installs the paused-instance gate for scheduled runs. fn
// returns false when the tenant's instance is paused. Passing nil falls back
// to the manager's gate. Safe for concurrent use.
func (s *CronScheduler) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	if fn == nil {
		s.tenantActiveFn.Store(nil)
		return
	}
	s.tenantActiveFn.Store(&fn)
}

func (s *CronScheduler) tenantActive(ctx context.Context, tenantID string) bool {
	if strings.TrimSpace(tenantID) == "" {
		return true
	}
	if ptr := s.tenantActiveFn.Load(); ptr != nil {
		return (*ptr)(ctx, tenantID)
	}
	return s.manager.TenantActive(ctx, tenantID)
}

// SetNotifier sets the channel notifier for cron notifications.
func (s *CronScheduler) SetNotifier(n CronNotifier) {
	s.notifier = n
}

// Stop shuts down the cron scheduler and waits for it to finish.
func (s *CronScheduler) Stop() {
	s.cancel()
	<-s.done
}

// instanceBelongsToTenant reports whether inst may be used on behalf of
// tenantID. Scheduled commands and webhook triggers reach a sandbox by a
// session id that was supplied by whoever created them, so the sandbox that
// session id leads to has to be checked at the moment of use. A sandbox with
// no recorded tenant (rehydrated before backfill) is not treated as foreign.
func instanceBelongsToTenant(inst *Instance, tenantID string) bool {
	if inst == nil || tenantID == "" {
		return false
	}
	return inst.Config.TenantID == "" || inst.Config.TenantID == tenantID
}

// recordCronSkipped records the reason on the schedule's own sandbox.
func (m *SandboxManager) recordCronSkipped(c SandboxCron, reason string) {
	if m.logHistory.Load() == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	inst := m.historyInstance(ctx, c.TenantID, c.SandboxID)
	if inst == nil {
		return
	}
	name := loghistory.EnvironmentRedactor(inst.Config.EnvVars)(c.Name)
	m.recordEvent(inst.ID, inst.Config.SessionID, inst.Config.TenantID, EventCronTrigger,
		fmt.Sprintf("Cron '%s' skipped: %s", loghistory.RedactString(name), reason), map[string]interface{}{
			"cron_id": c.ID,
			"status":  "skipped",
		}, nil, "")
}
