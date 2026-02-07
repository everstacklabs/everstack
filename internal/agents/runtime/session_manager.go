package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/redis/go-redis/v9"
)

// approvalGate tracks an in-memory approval wait for a single review.
type approvalGate struct {
	sessionID  string
	reviewID   string
	decisionCh chan ApprovalDecision // buffered(1), bridges SubmitReview → loop
}

// SessionManager is a process-level registry of active session runners.
// It handles lookup, steering, cancellation, graceful shutdown, and
// HITL approval gate coordination.
type SessionManager struct {
	runners   map[string]*SessionRunner
	approvals map[string]*approvalGate // keyed by reviewID
	mu        sync.RWMutex
	engine    *Engine
	toolLoop  *toolloop.LoopManager
	sys       *cqrs.System
	db        *sqlx.DB // for direct approval operations (startup sweep, reaper, submit)

	reaperCancel context.CancelFunc
	reaperDone   chan struct{}

	// Runtime durability fields
	instanceID    string
	heartbeat     *HeartbeatWriter
	staleDetector *StaleDetector
	router        SessionRouter
	bridge        ApprovalBridge
	bridgeCh      <-chan ApprovalDecision
	bridgeCancel  context.CancelFunc
	bridgeDone    chan struct{}

	// Sandbox cleanup callback (set by server if sandbox is enabled)
	sandboxCleanup func(ctx context.Context, sessionID string) error
}

// NewSessionManager creates a new session manager.
// db may be nil for environments without Postgres (tests, memory mode).
// redisClient may be nil; when provided it enables cross-instance session
// routing and approval delivery via Redis.
func NewSessionManager(engine *Engine, toolLoop *toolloop.LoopManager, sys *cqrs.System, db *sqlx.DB, redisClient ...*redis.Client) *SessionManager {
	instID := InstanceID()

	m := &SessionManager{
		runners:    make(map[string]*SessionRunner),
		approvals:  make(map[string]*approvalGate),
		engine:     engine,
		toolLoop:   toolLoop,
		sys:        sys,
		db:         db,
		instanceID: instID,
	}

	// Choose router and bridge implementations based on Redis availability.
	var rc *redis.Client
	if len(redisClient) > 0 && redisClient[0] != nil {
		rc = redisClient[0]
	}

	if rc != nil {
		m.router = NewRedisRouter(rc)
		m.bridge = NewRedisBridge(rc)
		logger.WithFields("instance_id", instID).Info("session_manager: Redis router and bridge enabled")
	} else {
		m.router = NewLocalRouter(instID)
		m.bridge = NewLocalBridge()
	}

	// Expire any stale reviews left by a previous crash
	if db != nil {
		m.startupSweep()

		// Fail sessions that were running on this instance before the crash.
		FailOrphanedSessions(db, instID)

		m.startReaper()
		m.heartbeat = NewHeartbeatWriter(db, instID)
		m.staleDetector = NewStaleDetector(db, instID)
	}

	// Start bridge subscriber so cross-instance approvals can be delivered.
	m.startBridgeSubscriber()

	logger.WithFields("instance_id", instID).Info("session_manager: started")

	return m
}

// startupSweep expires stale pending reviews and fails orphaned sessions
// left by a previous process crash. Called once at startup.
func (m *SessionManager) startupSweep() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Expire any reviews still marked pending (previous process died)
	res, err := m.db.ExecContext(ctx,
		`UPDATE everstack.agent_approval_reviews
		 SET status = 'expired', resolution_reason = 'process_restart', resolved_at = NOW()
		 WHERE status = 'pending'`)
	if err != nil {
		logger.WithError(err).Warn("session_manager: startup sweep failed to expire stale reviews")
	} else if n, _ := res.RowsAffected(); n > 0 {
		logger.WithFields("expired_reviews", n).Info("session_manager: startup sweep expired stale reviews")
	}

	// Fail any sessions stuck in waiting_for_approval
	res, err = m.db.ExecContext(ctx,
		`UPDATE everstack.agent_sessions
		 SET status = 'failed'
		 WHERE status = 'waiting_for_approval'`)
	if err != nil {
		logger.WithError(err).Warn("session_manager: startup sweep failed to expire stale sessions")
	} else if n, _ := res.RowsAffected(); n > 0 {
		logger.WithFields("failed_sessions", n).Info("session_manager: startup sweep failed orphaned sessions")
	}
}

// startReaper spawns a background goroutine that periodically expires timed-out
// pending reviews. It delivers the configured default_action to in-memory gates
// if still present (the loop's timer is the primary timeout, but the reaper
// catches edge cases like clock skew or missed in-memory delivery).
func (m *SessionManager) startReaper() {
	ctx, cancel := context.WithCancel(context.Background())
	m.reaperCancel = cancel
	m.reaperDone = make(chan struct{})

	go func() {
		defer close(m.reaperDone)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.reapExpiredReviews()
			}
		}
	}()
}

// reapExpiredReviews expires timed-out pending reviews in the DB and delivers
// the default action to any in-memory gates still waiting.
func (m *SessionManager) reapExpiredReviews() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	type expiredRow struct {
		ID            string `db:"id"`
		SessionID     string `db:"session_id"`
		DefaultAction string `db:"default_action"`
	}

	rows, err := m.db.QueryxContext(ctx,
		`UPDATE everstack.agent_approval_reviews
		 SET status = 'expired', resolution_reason = 'timeout', resolved_at = NOW()
		 WHERE status = 'pending' AND expires_at < NOW()
		 RETURNING id, session_id, default_action`)
	if err != nil {
		logger.WithError(err).Warn("session_manager: reaper query failed")
		return
	}
	defer rows.Close()

	var expired []expiredRow
	for rows.Next() {
		var r expiredRow
		if err := rows.StructScan(&r); err != nil {
			logger.WithError(err).Warn("session_manager: reaper scan failed")
			continue
		}
		expired = append(expired, r)
	}

	if len(expired) == 0 {
		return
	}

	logger.WithFields("count", len(expired)).Info("session_manager: reaper expired reviews")

	// Deliver default action to in-memory gates
	m.mu.Lock()
	for _, r := range expired {
		if gate, ok := m.approvals[r.ID]; ok {
			select {
			case gate.decisionCh <- ApprovalDecision{
				ReviewID: r.ID,
				Action:   r.DefaultAction,
				Reason:   "reaper_timeout",
			}:
			default:
				// Channel already has a decision or is full (shouldn't happen)
			}
			delete(m.approvals, r.ID)
		}
	}
	m.mu.Unlock()
}

// PrepareSession creates a session runner and returns the emitter so the caller
// can wire event sinks BEFORE the goroutine starts emitting events.
// After adding sinks, the caller MUST call LaunchSession to start execution.
func (m *SessionManager) PrepareSession(
	sessionID, agentID, tenantID string,
	input *LoopInput,
	config SessionRunnerConfig,
) (*Emitter, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check for existing running session
	if existing, ok := m.runners[sessionID]; ok && existing.IsRunning() {
		return nil, fmt.Errorf("session %s is already running", sessionID)
	}

	// Create emitter
	emitter := NewEmitter()

	// Create loop
	loop := NewLoop(m.engine, m.toolLoop, emitter, config.LoopConfig)

	// Wire checkpoint if CQRS system is available and no custom checkpoint provided
	if config.CheckpointFunc == nil && m.sys != nil {
		cb := NewCheckpointBuilder(m.sys)
		config.CheckpointFunc = cb.BuildFunc(sessionID, input.UserInput)
	}

	// Create runner but do NOT start it yet
	runner := NewSessionRunner(sessionID, agentID, tenantID, loop, emitter, config.InitialState, config)

	// Wire HITL approval channels if configured
	if input.HITLConfig != nil {
		approvalCh := make(chan ApprovalRequest, 1)
		decisionCh := make(chan ApprovalDecision, 1)
		input.ApprovalCh = approvalCh  // loop writes here (send-only view)
		input.DecisionCh = decisionCh  // loop reads here (receive-only view)
		runner.approvalRecvCh = approvalCh // approval handler reads requests
		runner.loopDecisionCh = decisionCh // approval handler forwards decisions
	}

	m.runners[sessionID] = runner

	// Tag the session row with this instance and register in the router.
	if m.db != nil {
		if _, err := m.db.ExecContext(context.Background(),
			`UPDATE everstack.agent_sessions SET instance_id = $1, heartbeat_at = NOW() WHERE id = $2`,
			m.instanceID, sessionID); err != nil {
			logger.WithFields("session_id", sessionID, "error", err.Error()).
				Warn("session_manager: failed to set instance_id on session")
		}
	}
	if err := m.router.Register(context.Background(), sessionID, m.instanceID); err != nil {
		logger.WithFields("session_id", sessionID, "error", err.Error()).
			Warn("session_manager: failed to register session in router")
	}

	return emitter, nil
}

// LaunchSession starts the goroutine for a previously prepared session.
// This must be called after sinks have been wired to the emitter.
func (m *SessionManager) LaunchSession(ctx context.Context, sessionID string, input *LoopInput) error {
	m.mu.RLock()
	runner, ok := m.runners[sessionID]
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("session %s not found, call PrepareSession first", sessionID)
	}
	if runner.IsRunning() {
		return fmt.Errorf("session %s is already running", sessionID)
	}

	// Spawn approval handler goroutine if HITL is configured
	if input.HITLConfig != nil && input.ApprovalCh != nil {
		go m.approvalHandler(ctx, sessionID, input)
	}

	runner.Start(ctx, input)

	// Clean up when done
	emitter := runner.emitter
	go func() {
		<-runner.Done()
		m.mu.Lock()
		if existing, ok := m.runners[sessionID]; ok && existing == runner {
			delete(m.runners, sessionID)
		}
		m.mu.Unlock()
		emitter.Close()
		if err := m.router.Unregister(context.Background(), sessionID); err != nil {
			logger.WithFields("session_id", sessionID, "error", err.Error()).
				Debug("session_manager: failed to unregister session from router")
		}

		state := runner.State()

		// Update session status based on finish reason
		if m.db != nil {
			var newStatus string
			if isTerminalFinishReason(state.FinishReason) {
				// Terminal states: error, max_iterations, max_tool_calls, timeout, cancelled, etc.
				if state.FinishReason == "error" {
					newStatus = "failed"
				} else {
					newStatus = "completed"
				}
			} else {
				// Normal turn completion (stop, end_turn) — session can continue
				newStatus = "waiting_for_input"
			}
			dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if _, err := m.db.ExecContext(dbCtx,
				`UPDATE everstack.agent_sessions SET status = $1, updated_at = NOW() WHERE id = $2`,
				newStatus, sessionID); err != nil {
				logger.WithFields("session_id", sessionID, "status", newStatus, "error", err.Error()).
					Warn("session_manager: failed to update session status after turn")
			} else {
				logger.WithFields("session_id", sessionID, "status", newStatus, "finish_reason", state.FinishReason).
					Debug("session_manager: updated session status after turn")
			}
			dbCancel()
		}

		// Only destroy sandbox if session reached a terminal state.
		// Sessions with finish_reason="stop" or "end_turn" remain in waiting_for_input
		// and may continue with more turns — keep the sandbox alive for reuse.
		// The sandbox reaper will clean up abandoned sandboxes via ExpiresAt.
		if m.sandboxCleanup != nil {
			if isTerminalFinishReason(state.FinishReason) {
				if err := m.sandboxCleanup(context.Background(), sessionID); err != nil {
					logger.WithFields("session_id", sessionID, "error", err.Error()).
						Debug("session_manager: failed to cleanup sandbox")
				}
			} else {
				logger.WithFields("session_id", sessionID, "finish_reason", state.FinishReason).
					Debug("session_manager: keeping sandbox alive for session continuation")
			}
		}
	}()

	return nil
}

// StartSession creates, wires, and starts a session runner in one call.
// This is a convenience wrapper for callers that don't need to add sinks
// before the session starts. For streaming callers that need to wire sinks
// first, use PrepareSession + LaunchSession instead.
func (m *SessionManager) StartSession(
	ctx context.Context,
	sessionID, agentID, tenantID string,
	input *LoopInput,
	config SessionRunnerConfig,
) (*Emitter, error) {
	emitter, err := m.PrepareSession(sessionID, agentID, tenantID, input, config)
	if err != nil {
		return nil, err
	}
	if err := m.LaunchSession(ctx, sessionID, input); err != nil {
		return nil, err
	}
	return emitter, nil
}

// GetRunner returns the session runner for the given session ID, or nil.
func (m *SessionManager) GetRunner(sessionID string) *SessionRunner {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runners[sessionID]
}

// SubscribeToSession attaches a new event sink to an already-running session,
// replaying all buffered events so the subscriber catches up on events emitted
// before it connected. Returns a channel that receives events and the runner's
// done channel. Returns nil channels and false if the session is not running.
func (m *SessionManager) SubscribeToSession(sessionID string, bufSize int) (<-chan Event, <-chan struct{}, bool) {
	runner := m.GetRunner(sessionID)
	if runner == nil || !runner.IsRunning() {
		return nil, nil, false
	}

	if bufSize <= 0 {
		bufSize = 128
	}

	eventCh := make(chan Event, bufSize)
	runner.emitter.AddSinkWithReplay(EventSinkFunc(func(e Event) error {
		select {
		case eventCh <- e:
			return nil
		default:
			return fmt.Errorf("subscribe channel full")
		}
	}))

	return eventCh, runner.Done(), true
}

// SteerSession injects a message into a running session.
func (m *SessionManager) SteerSession(sessionID string, msg SteerMessage) error {
	m.mu.RLock()
	runner, ok := m.runners[sessionID]
	m.mu.RUnlock()

	if !ok || !runner.IsRunning() {
		return fmt.Errorf("session %s is not running", sessionID)
	}

	if !runner.Steer(msg) {
		return fmt.Errorf("session %s steer buffer full or session ended", sessionID)
	}
	return nil
}

// CancelSession cancels a running session.
func (m *SessionManager) CancelSession(sessionID string) error {
	m.mu.RLock()
	runner, ok := m.runners[sessionID]
	m.mu.RUnlock()

	if !ok {
		return fmt.Errorf("session %s not found", sessionID)
	}

	runner.Cancel()
	return nil
}

// ActiveCount returns the number of active session runners.
func (m *SessionManager) ActiveCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	for _, r := range m.runners {
		if r.IsRunning() {
			count++
		}
	}
	return count
}

// GracefulShutdown cancels all runners, expires pending reviews, stops the
// reaper, heartbeat, stale detector, and bridge, and waits for runners to finish.
func (m *SessionManager) GracefulShutdown(ctx context.Context) error {
	// Stop the reaper goroutine
	if m.reaperCancel != nil {
		m.reaperCancel()
		<-m.reaperDone
	}

	// Stop heartbeat and stale detector
	if m.heartbeat != nil {
		m.heartbeat.Stop()
	}
	if m.staleDetector != nil {
		m.staleDetector.Stop()
	}

	// Stop bridge subscriber
	if m.bridgeCancel != nil {
		m.bridgeCancel()
		<-m.bridgeDone
	}
	if m.bridge != nil {
		if err := m.bridge.Close(); err != nil {
			logger.WithError(err).Warn("session_manager: failed to close bridge")
		}
	}

	m.mu.RLock()
	runners := make([]*SessionRunner, 0, len(m.runners))
	for _, r := range m.runners {
		runners = append(runners, r)
	}
	m.mu.RUnlock()

	// Cancel pending reviews in DB
	if m.db != nil {
		expCtx, expCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer expCancel()
		if _, err := m.db.ExecContext(expCtx,
			`UPDATE everstack.agent_approval_reviews
			 SET status = 'cancelled', resolution_reason = 'shutdown', resolved_at = NOW()
			 WHERE status = 'pending'`); err != nil {
			logger.WithError(err).Warn("session_manager: failed to cancel pending reviews on shutdown")
		}
	}

	// Destroy all sandbox environments
	if m.sandboxCleanup != nil {
		// The sandbox manager's DestroyAll handles this at the manager level;
		// per-session cleanup happens via the runner Done() goroutine.
	}

	if len(runners) == 0 {
		return nil
	}

	logger.WithFields("active_sessions", len(runners)).Info("session_manager: graceful shutdown starting")

	// Cancel all runners
	for _, r := range runners {
		r.Cancel()
	}

	// Wait for all to finish or context deadline
	done := make(chan struct{})
	go func() {
		for _, r := range runners {
			r.Wait()
		}
		close(done)
	}()

	select {
	case <-done:
		logger.Info("session_manager: all sessions terminated gracefully")
		return nil
	case <-ctx.Done():
		logger.Warn("session_manager: shutdown deadline exceeded, some sessions may not have checkpointed")
		return ctx.Err()
	}
}

// approvalHandler runs in a goroutine for each HITL-enabled session.
// It receives ApprovalRequest from the loop via runner.approvalRecvCh
// (the receive side of the channel the loop sends on), persists via CQRS,
// and registers an in-memory gate to bridge SubmitReview decisions back.
func (m *SessionManager) approvalHandler(ctx context.Context, sessionID string, input *LoopInput) {
	runner := m.GetRunner(sessionID)
	if runner == nil || runner.approvalRecvCh == nil {
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case req, ok := <-runner.approvalRecvCh:
			if !ok {
				return
			}
			m.handleApprovalRequest(ctx, req)
		case <-runner.Done():
			return
		}
	}
}

// handleApprovalRequest persists a review via CQRS and registers an in-memory gate.
func (m *SessionManager) handleApprovalRequest(ctx context.Context, req ApprovalRequest) {
	// Serialize tool calls to JSON for CQRS command
	toolCallsJSON, err := json.Marshal(req.ToolCalls)
	if err != nil {
		logger.WithError(err).Error("session_manager: failed to marshal tool calls for approval")
		toolCallsJSON = []byte("[]")
	}

	// Persist via CQRS command
	if m.sys != nil {
		cmd := agents.NewRequestApprovalCommand(
			req.ReviewID,
			req.SessionID,
			req.TenantID,
			req.AgentID,
			req.TurnNumber,
			req.Iteration,
			toolCallsJSON,
			req.Config.DefaultAction,
			req.ExpiresAt,
		)
		if err := m.sys.CommandBus.Dispatch(ctx, cmd); err != nil {
			logger.WithFields(
				"review_id", req.ReviewID,
				"session_id", req.SessionID,
				"error", err.Error(),
			).Error("session_manager: failed to persist approval request via CQRS")
		}
	}

	// Update session status to waiting_for_approval
	if m.db != nil {
		if _, err := m.db.ExecContext(ctx,
			`UPDATE everstack.agent_sessions SET status = 'waiting_for_approval' WHERE id = $1`,
			req.SessionID); err != nil {
			logger.WithFields(
				"session_id", req.SessionID,
				"error", err.Error(),
			).Warn("session_manager: failed to update session status to waiting_for_approval")
		}
	}

	// Register in-memory gate so SubmitReview can deliver the decision
	decisionCh := make(chan ApprovalDecision, 1)
	m.mu.Lock()
	m.approvals[req.ReviewID] = &approvalGate{
		sessionID:  req.SessionID,
		reviewID:   req.ReviewID,
		decisionCh: decisionCh,
	}
	m.mu.Unlock()

	// Bridge: wait for decision on gate.decisionCh, then forward to the loop's DecisionCh
	runner := m.GetRunner(req.SessionID)
	if runner == nil || runner.loopDecisionCh == nil {
		return
	}

	go func() {
		select {
		case decision := <-decisionCh:
			// Forward to the loop
			select {
			case runner.loopDecisionCh <- decision:
			default:
			}
			// Clean up gate
			m.mu.Lock()
			delete(m.approvals, req.ReviewID)
			m.mu.Unlock()

			// Update session status back to running
			if m.db != nil {
				dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer dbCancel()
				if _, err := m.db.ExecContext(dbCtx,
					`UPDATE everstack.agent_sessions SET status = 'running' WHERE id = $1 AND status = 'waiting_for_approval'`,
					req.SessionID); err != nil {
					logger.WithFields("session_id", req.SessionID, "error", err.Error()).
						Warn("session_manager: failed to update session status back to running")
				}
			}
		case <-runner.Done():
			// Session ended while waiting; clean up gate
			m.mu.Lock()
			delete(m.approvals, req.ReviewID)
			m.mu.Unlock()
		}
	}()
}

// SubmitReview resolves a pending approval review. Returns an error if the
// review is not pending or not on this instance.
// The DB update (WHERE status='pending') is the linearization point, preventing
// TOCTOU races and ensuring idempotency.
func (m *SessionManager) SubmitReview(ctx context.Context, reviewID string, decision ApprovalDecision) error {
	if m.db == nil {
		return fmt.Errorf("approval reviews require a database connection")
	}

	// Step 1: DB gate — atomic update acts as linearization point
	statusVal := "approved"
	if decision.Action == "deny" {
		statusVal = "denied"
	}

	var decisionsJSON []byte
	if len(decision.Decisions) > 0 {
		decisionsJSON = MarshalDecisions(decision.Decisions)
	}

	res, err := m.db.ExecContext(ctx,
		`UPDATE everstack.agent_approval_reviews
		 SET status = $2, decisions = $3, resolved_at = NOW(),
		     resolved_by = $4, resolution_reason = $5
		 WHERE id = $1 AND status = 'pending'`,
		reviewID, statusVal, sql.NullString{String: string(decisionsJSON), Valid: len(decisionsJSON) > 0},
		decision.ResolvedBy, decision.Reason)
	if err != nil {
		return fmt.Errorf("failed to update review: %w", err)
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("review %s is not pending (already resolved, expired, or not found)", reviewID)
	}

	// Step 2: Deliver to in-memory gate (fast path — same instance)
	m.mu.RLock()
	gate, ok := m.approvals[reviewID]
	m.mu.RUnlock()

	if ok {
		select {
		case gate.decisionCh <- decision:
			logger.WithFields(
				"review_id", reviewID,
				"action", decision.Action,
			).Info("session_manager: approval decision delivered locally")
		default:
			logger.WithFields("review_id", reviewID).Warn("session_manager: decision channel full (defensive)")
		}
		return nil
	}

	// Step 3: Cross-instance delivery via bridge.
	// Look up which instance owns this session and publish to it.
	var sessionID string
	if err := m.db.QueryRowContext(ctx,
		`SELECT session_id FROM everstack.agent_approval_reviews WHERE id = $1`, reviewID).Scan(&sessionID); err != nil {
		return fmt.Errorf("review %s: failed to look up session: %w", reviewID, err)
	}

	ownerInstance, err := m.router.Lookup(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("review %s: session %s not found in router: %w", reviewID, sessionID, err)
	}

	decision.TargetInstanceID = ownerInstance
	if err := m.bridge.Publish(ctx, decision); err != nil {
		return fmt.Errorf("review %s: failed to publish to instance %s: %w", reviewID, ownerInstance, err)
	}

	logger.WithFields(
		"review_id", reviewID,
		"target_instance", ownerInstance,
		"action", decision.Action,
	).Info("session_manager: approval decision published to remote instance")

	return nil
}

// SetSandboxCleanup registers a callback to destroy sandbox environments on session end.
func (m *SessionManager) SetSandboxCleanup(fn func(ctx context.Context, sessionID string) error) {
	m.sandboxCleanup = fn
}

// GetToolLoop returns the session manager's tool loop manager.
func (m *SessionManager) GetToolLoop() *toolloop.LoopManager {
	return m.toolLoop
}

// GetInstanceID returns this server instance's identity.
func (m *SessionManager) GetInstanceID() string {
	return m.instanceID
}

// startBridgeSubscriber runs a goroutine that listens for approval decisions
// published from other instances and delivers them to the local in-memory gate.
func (m *SessionManager) startBridgeSubscriber() {
	ctx, cancel := context.WithCancel(context.Background())
	m.bridgeCancel = cancel
	m.bridgeDone = make(chan struct{})

	ch, err := m.bridge.Subscribe(ctx, m.instanceID)
	if err != nil {
		logger.WithError(err).Warn("session_manager: bridge subscribe failed, cross-instance approvals disabled")
		close(m.bridgeDone)
		return
	}
	m.bridgeCh = ch

	go func() {
		defer close(m.bridgeDone)
		for {
			select {
			case <-ctx.Done():
				return
			case decision, ok := <-ch:
				if !ok {
					return
				}
				m.deliverBridgeDecision(decision)
			}
		}
	}()
}

// deliverBridgeDecision forwards a decision received via the bridge to the
// local in-memory approval gate.
func (m *SessionManager) deliverBridgeDecision(decision ApprovalDecision) {
	m.mu.RLock()
	gate, ok := m.approvals[decision.ReviewID]
	m.mu.RUnlock()

	if !ok {
		logger.WithFields("review_id", decision.ReviewID).
			Debug("session_manager: bridge decision for unknown review (may have expired)")
		return
	}

	select {
	case gate.decisionCh <- decision:
		logger.WithFields(
			"review_id", decision.ReviewID,
			"action", decision.Action,
		).Info("session_manager: bridge decision delivered to local gate")
	default:
		logger.WithFields("review_id", decision.ReviewID).
			Warn("session_manager: bridge decision channel full")
	}
}

// isTerminalFinishReason returns true if the given finish reason indicates
// the session has reached a terminal state and should not continue.
// Sessions ending with "stop" or "end_turn" remain in waiting_for_input
// and can accept more user input.
func isTerminalFinishReason(reason string) bool {
	switch reason {
	case "error", "max_iterations", "max_tool_calls", "timeout",
		"cancelled", "explicit_complete", "token_budget_exhausted":
		return true
	default:
		// "stop", "end_turn", "" (empty) = session may continue
		return false
	}
}
