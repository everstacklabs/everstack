package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/memory"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
)

// RunnerOpts configures the eval runner with optional dependencies.
type RunnerOpts struct {
	TenantActive TenantActiveFunc
	DB           *sqlx.DB
	CHConn       clickhouse.Conn
	VectorStore  memory.VectorStore       // optional
	Embedder     memory.EmbedderInterface // optional
	SandboxMgr   *sandbox.SandboxManager  // optional
}

// RegressionNotifier is called when a regression is detected after a run completes.
type RegressionNotifier interface {
	NotifyRegression(ctx context.Context, tenantID, runID string, result *RegressionResult)
}

type Runner struct {
	db           *sqlx.DB
	chConn       clickhouse.Conn
	pollInterval time.Duration
	leaseTTL     time.Duration
	claimBatch   int
	workerID     string

	judgeCall     judgeCallFunc
	retriever     *EvalRetriever // nil if no vector store
	sandboxScorer *SandboxScorer // nil if no sandbox manager
	// These dependencies are wired after the worker starts. Readers take
	// a snapshot before invoking them so the lock never spans network I/O.
	depsMu        sync.RWMutex
	regNotifier   RegressionNotifier // nil until set via SetRegressionNotifier
	scoreRecorder *scores.Recorder   // nil until set via SetScoreRecorder (used by sampling runner)

	tenantGate tenantGate
}

const (
	defaultEvalRunLeaseTTL   = 60 * time.Second
	defaultEvalRunClaimBatch = 10
)

var errEvalRunLeaseLost = errors.New("eval run lease lost")

// SetTenantActiveFn installs the check that keeps paused tenants' eval runs
// from executing. A claimed run whose tenant is paused is returned to pending
// (no attempt counted, not failed) and its lease is pushed out by
// pausedTenantRetryDelay so it is retried after resume without hot-looping.
// nil treats every tenant as active. Safe for concurrent use.
func (r *Runner) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	r.tenantGate.set(fn)
}

// SetRegressionNotifier sets the notifier that fires alerts on regressions.
// Called after alert system initialization (which happens after runner start).
func (r *Runner) SetRegressionNotifier(n RegressionNotifier) {
	r.depsMu.Lock()
	defer r.depsMu.Unlock()
	r.regNotifier = n
}

type evalRunRow struct {
	ScorerSnapshot   []byte         `db:"scorer_snapshot"`
	Scorers          []ScoreConfig  `db:"-"`
	ID               string         `db:"id"`
	TenantID         string         `db:"tenant_id"`
	DatasetID        string         `db:"dataset_id"`
	DatasetVersionID string         `db:"dataset_version_id"`
	Status           string         `db:"status"`
	EvalTargetType   string         `db:"eval_target_type"`
	EvalTargetID     string         `db:"eval_target_id"`
	EvalConfig       []byte         `db:"eval_config"`
	ScorerConfigIDs  pq.StringArray `db:"scorer_config_ids"`
}

type pendingItemRow struct {
	ID                  string `db:"id"`
	DatasetItemID       string `db:"dataset_item_id"`
	Input               []byte `db:"input"`
	ExpectedOutput      []byte `db:"expected_output"`
	SourceTraceID       string `db:"source_trace_id"`
	SourceObservationID string `db:"source_observation_id"`
	Metadata            []byte `db:"metadata"`
}

// Start initializes the eval runner and begins polling for pending runs.
func Start(ctx context.Context, opts RunnerOpts) *Runner {
	r := &Runner{
		db:           opts.DB,
		chConn:       opts.CHConn,
		pollInterval: 2 * time.Second,
		leaseTTL:     defaultEvalRunLeaseTTL,
		claimBatch:   defaultEvalRunClaimBatch,
		workerID:     uuid.New().String(),
	}

	// Wire retriever if vector store is available
	if opts.VectorStore != nil || opts.CHConn != nil {
		r.retriever = NewEvalRetriever(opts.CHConn, opts.VectorStore, opts.Embedder)
	}

	// Wire sandbox scorer if sandbox manager is available
	if opts.SandboxMgr != nil {
		r.sandboxScorer = NewSandboxScorer(opts.SandboxMgr)
	}

	r.SetTenantActiveFn(opts.TenantActive)
	go r.loop(ctx)
	return r
}

func (r *Runner) loop(ctx context.Context) {
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.tick(ctx)
		}
	}
}

func (r *Runner) tick(ctx context.Context) {
	if r.db == nil || ctx.Err() != nil {
		return
	}
	claims, err := r.claimRuns(ctx)
	if err != nil {
		logger.WithError(err).Warn("eval_runner: failed to claim runs")
		return
	}

	for _, claim := range claims {
		if err := r.resetStaleRunningItems(ctx, claim); err != nil {
			logger.WithFields("eval_run_id", claim.ID).WithError(err).Warn("eval_runner: failed to reset stale running items")
			r.recordFailure(claim.ID, claim.LeaseEpoch, err)
			continue
		}

		run, err := r.getClaimedRun(ctx, claim.ID, claim.LeaseEpoch)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			logger.WithFields("eval_run_id", claim.ID).WithError(err).Warn("eval_runner: failed to load claimed run")
			r.recordFailure(claim.ID, claim.LeaseEpoch, err)
			continue
		}

		if !r.tenantGate.active(ctx, run.TenantID) {
			r.deferPausedRun(ctx, run, claim.LeaseEpoch)
			continue
		}

		go func(run evalRunRow, leaseEpoch int64) {
			if err := r.processRun(ctx, run, leaseEpoch); err != nil {
				logger.WithFields("eval_run_id", run.ID).WithError(err).Warn("eval_runner: run processing failed")
			}
		}(run, claim.LeaseEpoch)
	}
}

type claimedEvalRun struct {
	TenantID   string `db:"tenant_id"`
	ID         string `db:"id"`
	LeaseEpoch int64  `db:"lease_epoch"`
}

func (r *Runner) claimRuns(ctx context.Context) ([]claimedEvalRun, error) {
	ttlSeconds := int64(r.leaseTTL.Seconds())
	if ttlSeconds < 1 {
		ttlSeconds = int64(defaultEvalRunLeaseTTL.Seconds())
	}
	batch := r.claimBatch
	if batch < 1 {
		batch = defaultEvalRunClaimBatch
	}

	// The process-wide polling context has no organization. Resolving it
	// would fail closed for every tenant. Read identifiers only, then resolve
	// each tenant before claiming a lease or reading any customer content.
	var tenants []string
	if err := r.db.SelectContext(ctx, &tenants, `
		SELECT tenant_id FROM eval_runs
		WHERE status IN ('pending','running')
			AND (lease_owner IS NULL OR lease_expires_at < NOW())
			AND ($1 = '' OR tenant_id = $1)
		GROUP BY tenant_id ORDER BY MIN(created_at), tenant_id`,
		contextkeys.ExtractTenantID(ctx)); err != nil {
		return nil, err
	}
	allowed := make([]string, 0, batch)
	for _, tenant := range tenants {
		if tenant == "" || retention.Enabled(contextkeys.WithTenantID(ctx, tenant)) {
			continue
		}
		allowed = append(allowed, tenant)
		if len(allowed) == batch {
			break
		}
	}
	if len(allowed) == 0 {
		return nil, nil
	}

	var claims []claimedEvalRun
	err := r.db.SelectContext(ctx, &claims, `
		UPDATE eval_runs
		SET lease_owner = $1,
			lease_expires_at = NOW() + ($2 * INTERVAL '1 second'),
			lease_epoch = lease_epoch + 1,
			status = 'running',
			started_at = COALESCE(started_at, NOW()),
			updated_at = NOW()
		WHERE id IN (
			SELECT id
			FROM eval_runs
			WHERE tenant_id = ANY($4) AND status IN ('pending','running')
				AND (lease_owner IS NULL OR lease_expires_at < NOW())
			ORDER BY created_at
			FOR UPDATE SKIP LOCKED
			LIMIT $3
		)
		RETURNING id, tenant_id, lease_epoch
	`, r.workerID, ttlSeconds, batch, pq.Array(allowed))
	return claims, err
}

// deferPausedRun hands a claimed run of a paused tenant back: status returns
// to pending and the lease is parked under pausedLeaseOwner until
// pausedTenantRetryDelay from now, after which any worker may claim it again
// (and re-check the tenant). Nothing is counted as an attempt or a failure.
func (r *Runner) deferPausedRun(ctx context.Context, run evalRunRow, leaseEpoch int64) {
	logger.WithFields("tenant_id", run.TenantID, "eval_run_id", run.ID).
		Info("eval_runner: tenant paused, deferring eval run")
	delaySeconds := int64(pausedTenantRetryDelay.Seconds())
	if _, err := r.db.ExecContext(ctx, `
		UPDATE eval_runs
		SET status = 'pending',
			lease_owner = $4,
			lease_expires_at = NOW() + ($5 * INTERVAL '1 second'),
			updated_at = NOW()
		WHERE id = $1 AND lease_owner = $2 AND lease_epoch = $3 AND status = 'running'
	`, run.ID, r.workerID, leaseEpoch, pausedLeaseOwner, delaySeconds); err != nil {
		logger.WithFields("tenant_id", run.TenantID, "eval_run_id", run.ID).WithError(err).
			Warn("eval_runner: failed to defer paused tenant run")
		r.releaseLeaseOnNonTerminalExit(run.ID, leaseEpoch)
	}
}

func (r *Runner) resetStaleRunningItems(ctx context.Context, claim claimedEvalRun) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE eval_run_items i
		SET status = 'pending', updated_at = NOW()
		FROM eval_runs r
		WHERE i.eval_run_id = $1 AND i.tenant_id = $2 AND i.status = 'running'
		  AND r.id = i.eval_run_id AND r.tenant_id = i.tenant_id
		  AND r.lease_owner = $3 AND r.lease_epoch = $4 AND r.status = 'running'
	`, claim.ID, claim.TenantID, r.workerID, claim.LeaseEpoch)
	return err
}

func (r *Runner) getClaimedRun(ctx context.Context, runID string, leaseEpoch int64) (evalRunRow, error) {
	var run evalRunRow
	err := r.db.GetContext(ctx, &run, `
		SELECT
			id, tenant_id, dataset_id, COALESCE(dataset_version_id, '') AS dataset_version_id,
			status, eval_target_type, eval_target_id, eval_config, scorer_config_ids, scorer_snapshot
		FROM eval_runs
		WHERE id = $1 AND lease_owner = $2 AND lease_epoch = $3 AND status = 'running'
	`, runID, r.workerID, leaseEpoch)
	return run, err
}

func (r *Runner) processRun(ctx context.Context, run evalRunRow, leaseEpoch int64) (runErr error) {
	ctx = agentrt.ContextWithTenantIdentity(ctx, run.TenantID)
	// Do not start a lease heartbeat or register database finalizers under a
	// policy that prohibits persistence.
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopHeartbeat := r.startLeaseHeartbeat(ctx, run.ID, leaseEpoch, cancel)
	defer stopHeartbeat()
	defer func() {
		if errors.Is(runErr, retention.ErrContentPersistence) {
			return
		}
		if runErr != nil && !errors.Is(runErr, context.Canceled) && !errors.Is(runErr, errEvalRunLeaseLost) {
			r.recordFailure(run.ID, leaseEpoch, runErr)
			return
		}
		r.releaseLeaseOnNonTerminalExit(run.ID, leaseEpoch)
	}()
	defer r.CleanupScorers(ctx, evalRunSandboxNamespace(run.ID, leaseEpoch))

	status, err := r.getRunStatus(ctx, run.ID, run.TenantID)
	if err != nil {
		return err
	}
	if status == "cancelled" {
		return nil
	}
	if status == "pending" {
		if err := r.startRun(ctx, run.ID, run.TenantID); err != nil {
			return err
		}
	}

	if run.EvalTargetType == "chat" || run.EvalTargetType == "completion" {
		run.EvalTargetType = "model"
	}
	if run.EvalTargetType != "model" {
		return invalidEvaluation("this target cannot run. Choose a model or prompt")
	}
	if len(run.ScorerSnapshot) > 0 {
		if err := json.Unmarshal(run.ScorerSnapshot, &run.Scorers); err != nil {
			return err
		}
	} else if len(run.ScorerConfigIDs) > 0 {
		run.Scorers, err = r.loadScoreConfigs(ctx, run.TenantID, run.ScorerConfigIDs)
		if err != nil {
			return err
		}
	}
	if len(run.Scorers) != len(run.ScorerConfigIDs) {
		return invalidEvaluation("a selected scorer is unavailable")
	}
	for _, cfg := range run.Scorers {
		if err := ValidateAutomatedScorer(cfg); err != nil {
			return invalidEvaluation(err.Error())
		}
	}
	if err := r.ensureRunItems(ctx, run); err != nil {
		return err
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		status, err = r.getRunStatus(ctx, run.ID, run.TenantID)
		if err != nil {
			return err
		}
		if status == "cancelled" {
			return nil
		}
		// A tenant paused mid-run stops between batches. The deferred lease
		// release makes the run claimable again; the next claim defers it.
		if !r.tenantGate.active(ctx, run.TenantID) {
			logger.WithFields("tenant_id", run.TenantID, "eval_run_id", run.ID).
				Info("eval_runner: tenant paused, stopping eval run between batches")
			return nil
		}

		items, err := r.listPendingItems(ctx, run)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return r.finalizeRun(ctx, run.ID, run.TenantID, leaseEpoch)
		}

		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := r.processItem(ctx, run, item, leaseEpoch); err != nil {
				// Model and scorer failures are persisted per item. A write
				// failure must leave this batch and count toward the retry cap.
				return err
			}
		}

	}
}

func (r *Runner) startLeaseHeartbeat(ctx context.Context, runID string, leaseEpoch int64, cancel context.CancelFunc) func() {
	interval := r.leaseTTL / 3
	if interval < time.Second {
		interval = time.Second
	}
	done := make(chan struct{})
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if err := r.heartbeatLease(ctx, runID, leaseEpoch); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						cancel()
						return
					}
					if !errors.Is(err, context.Canceled) {
						logger.WithFields("eval_run_id", runID, "lease_epoch", leaseEpoch).WithError(err).Warn("eval_runner: lease heartbeat failed")
					}
				}
			}
		}
	}()

	return func() {
		close(done)
		<-stopped
	}
}

func (r *Runner) heartbeatLease(ctx context.Context, runID string, leaseEpoch int64) error {
	ttlSeconds := int64(r.leaseTTL.Seconds())
	if ttlSeconds < 1 {
		ttlSeconds = int64(defaultEvalRunLeaseTTL.Seconds())
	}

	var id string
	return r.db.GetContext(ctx, &id, `
		UPDATE eval_runs
		SET lease_expires_at = NOW() + ($4 * INTERVAL '1 second'),
			updated_at = NOW()
		WHERE id = $1 AND lease_owner = $2 AND lease_epoch = $3
		RETURNING id
	`, runID, r.workerID, leaseEpoch, ttlSeconds)
}

// Record only internal processing failures. A pause or a lost lease is not
// an attempt. Never expose a database or provider error body to the console.
func (r *Runner) recordFailure(id string, epoch int64, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reason := "The worker could not finish this evaluation after three attempts."
	terminal := errors.Is(cause, ErrInvalidEvaluation)
	if terminal {
		reason = cause.Error()
	}
	_, err := r.db.ExecContext(ctx, `UPDATE eval_runs SET
        processing_failures=processing_failures+1,
        status=CASE WHEN $3 OR processing_failures>=2 THEN 'failed' ELSE 'pending' END,
        failure_reason=CASE WHEN $3 OR processing_failures>=2 THEN $4 ELSE '' END,
        completed_at=CASE WHEN $3 OR processing_failures>=2 THEN NOW() END,
        lease_owner=NULL,lease_expires_at=NULL,updated_at=NOW()
        WHERE id=$1 AND lease_epoch=$2 AND status='running' AND lease_owner=$5`,
		id, epoch, terminal, reason, r.workerID)
	if err != nil {
		logger.WithError(err).Warn("could not record evaluation failure")
	}
}

func (r *Runner) releaseLeaseOnNonTerminalExit(runID string, leaseEpoch int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := r.db.ExecContext(ctx, `
		UPDATE eval_runs
		SET lease_owner = NULL,
			lease_expires_at = NULL,
			updated_at = NOW()
		WHERE id = $1
			AND lease_epoch = $2
			AND status NOT IN ('completed','failed','cancelled')
	`, runID, leaseEpoch); err != nil {
		logger.WithFields("eval_run_id", runID, "lease_epoch", leaseEpoch).WithError(err).Warn("eval_runner: failed to release lease")
	}
}

func (r *Runner) getRunStatus(ctx context.Context, runID, tenantID string) (string, error) {
	var status string
	err := r.db.GetContext(ctx, &status, "SELECT status FROM eval_runs WHERE id = $1 AND tenant_id = $2", runID, tenantID)
	return status, err
}

func (r *Runner) startRun(ctx context.Context, runID, tenantID string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE eval_runs
		SET status = 'running', started_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2 AND status = 'pending'
	`, runID, tenantID)
	return err
}

func (r *Runner) ensureRunItems(ctx context.Context, run evalRunRow) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Freeze membership and samples once, including for an unversioned
	// dataset. Reclaims and retries reuse those same inputs and references.
	var owner string
	if err := tx.GetContext(ctx, &owner, `SELECT id FROM eval_runs WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, run.ID, run.TenantID); err != nil {
		return err
	}
	var started bool
	if err := tx.GetContext(ctx, &started, `SELECT EXISTS(SELECT 1 FROM eval_run_items WHERE eval_run_id=$1 AND tenant_id=$2)`, run.ID, run.TenantID); err != nil {
		return err
	}
	if started {
		return tx.Commit()
	}
	if _, ok := parseEvalConfig(run.EvalConfig)["playground"]; ok {
		return invalidEvaluation("the original playground rows are unavailable")
	}
	type sampleRow struct {
		ID     string `db:"id"`
		Input  []byte `db:"input"`
		Sample []byte `db:"sample"`
	}
	var items []sampleRow
	const fields = `input,jsonb_build_object('input',input,'expected_output',expected_output,'metadata',metadata,
        'source_trace_id',source_trace_id,'source_observation_id',source_observation_id) AS sample`
	if run.DatasetVersionID != "" {
		err = tx.SelectContext(ctx, &items, `SELECT COALESCE(source_dataset_item_id,id) AS id,`+fields+`
            FROM dataset_version_items WHERE dataset_version_id=$1 AND tenant_id=$2
            AND EXISTS(SELECT 1 FROM dataset_versions WHERE id=$1 AND tenant_id=$2 AND dataset_id=$3)
            ORDER BY created_at,id`, run.DatasetVersionID, run.TenantID, run.DatasetID)
	} else {
		err = tx.SelectContext(ctx, &items, `SELECT id,`+fields+` FROM dataset_items
            WHERE dataset_id=$1 AND tenant_id=$2 AND status='active' ORDER BY created_at,id`, run.DatasetID, run.TenantID)
	}
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return invalidEvaluation("this dataset has no active examples")
	}
	now := time.Now()
	for _, item := range items {
		var canonicalParam interface{}
		var hashParam interface{}
		canonical, hash, err := CanonicalizeInput(item.Input)
		if err != nil {
			logger.WithFields("eval_run_id", run.ID, "dataset_item_id", item.ID).WithError(err).Warn("eval_runner: failed to canonicalize item input")
		} else {
			canonicalParam = string(canonical)
			hashParam = hash
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO eval_run_items (
				id, eval_run_id, dataset_item_id, tenant_id, status,
				input_canonical, input_hash, created_at, updated_at, sample
			) VALUES ($1, $2, $3, $4, 'pending', $5::jsonb, $6, $7, $8,$9::jsonb)
			ON CONFLICT (eval_run_id, dataset_item_id) DO NOTHING
		`, uuid.New().String(), run.ID, item.ID, run.TenantID, canonicalParam, hashParam, now, now, item.Sample)
		if err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE eval_runs
		SET total_items = $2, updated_at = NOW()
		WHERE id = $1 AND tenant_id = $3
	`, run.ID, len(items), run.TenantID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Runner) listPendingItems(ctx context.Context, run evalRunRow) ([]pendingItemRow, error) {
	var items []pendingItemRow
	// Rows that predate snapshots resolve their original pinned version
	// before falling back to the live dataset.
	err := r.db.SelectContext(ctx, &items, `
        SELECT eri.id,eri.dataset_item_id,
            COALESCE(eri.sample->'input',v.input,di.input) AS input,
            COALESCE(eri.sample->'expected_output',v.expected_output,di.expected_output) AS expected_output,
            COALESCE(eri.sample->'metadata',v.metadata,di.metadata) AS metadata,
            COALESCE(eri.sample->>'source_trace_id',v.source_trace_id,di.source_trace_id,'') AS source_trace_id,
            COALESCE(eri.sample->>'source_observation_id',v.source_observation_id,di.source_observation_id,'') AS source_observation_id
        FROM eval_run_items eri
        LEFT JOIN dataset_items di ON di.id=eri.dataset_item_id AND di.tenant_id=eri.tenant_id AND eri.sample IS NULL
        LEFT JOIN dataset_version_items v ON v.source_dataset_item_id=eri.dataset_item_id AND v.dataset_version_id=$3
            AND v.tenant_id=eri.tenant_id AND eri.sample IS NULL
        WHERE eri.eval_run_id=$1 AND eri.tenant_id=$2 AND eri.status='pending'
        ORDER BY eri.created_at,eri.id LIMIT 25`, run.ID, run.TenantID, run.DatasetVersionID)
	return items, err
}

func (r *Runner) processItem(ctx context.Context, run evalRunRow, item pendingItemRow, leaseEpoch int64) error {
	ctx = contextkeys.WithTenantID(ctx, run.TenantID)
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	// Tenant filter is mandatory even though the (id) match is unique —
	// it's the cheapest defense-in-depth against a hypothetical
	// projection bug or RLS bypass that ever lets two rows share an id
	// across tenants. Pairs with the runner's invariant that every row
	// it processes was selected with run.TenantID known.
	startRes, err := r.db.ExecContext(ctx, `
		UPDATE eval_run_items SET status = 'running', updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2 AND status = 'pending' AND eval_run_id=$3
        AND EXISTS (SELECT 1 FROM eval_runs WHERE id=$3 AND tenant_id=$2 AND lease_epoch=$4 AND status='running')
    `, item.ID, run.TenantID, run.ID, leaseEpoch)
	if err != nil {
		return err
	}
	if rows, err := startRes.RowsAffected(); err != nil {
		return err
	} else if rows != 1 {
		return errEvalRunLeaseLost
	}

	var output any
	var latencyMs int64
	var errMsg string
	tokenUsage := map[string]any{}
	scores := map[string]any{}
	status := "completed"
	if run.EvalTargetType != "model" {
		return invalidEvaluation("unsupported target")
	}
	var correlationID string
	var cost float64
	output, tokenUsage, latencyMs, correlationID, cost, err = r.runModelEval(ctx, run, item)
	if err != nil {
		status, errMsg = "failed", err.Error()
	} else if output == nil {
		status, errMsg = "failed", "The model did not return a message."
	} else if len(run.Scorers) > 0 {
		in := ScoreInput{Input: parseJSONBytesNoErr(item.Input), Output: output, ExpectedOutput: parseJSONBytesNoErr(item.ExpectedOutput), Metadata: parseJSONBytesNoErr(item.Metadata)}
		if r.retriever != nil {
			if cfg := parseRetrievalConfig(run.EvalConfig); cfg.Enabled {
				in.RetrievedContext, err = r.retriever.Retrieve(ctx, item, cfg)
				if err != nil {
					status, errMsg = "failed", "Could not retrieve scoring context."
				}
			}
		}
		if status == "completed" {
			scores = r.ScoreOutput(ctx, run.TenantID, evalRunSandboxNamespace(run.ID, leaseEpoch), in, run.Scorers)
			for _, cfg := range run.Scorers {
				if _, ok := scores[cfg.Name]; !ok {
					status, errMsg = "failed", fmt.Sprintf("%s could not score this example.", cfg.Name)
					break
				}
			}
		}
	}

	outputJSON, _ := json.Marshal(output)
	tokenJSON, _ := json.Marshal(tokenUsage)
	scoresJSON, _ := json.Marshal(scores)

	return r.writeItemResult(ctx, run, item.ID, leaseEpoch, evalItemResult{
		status:        status,
		outputJSON:    outputJSON,
		correlationID: correlationID,
		latencyMs:     latencyMs,
		cost:          cost,
		tokenJSON:     tokenJSON,
		errMsg:        errMsg,
		scoresJSON:    scoresJSON,
	})
}

func evalRunSandboxNamespace(runID string, leaseEpoch int64) string {
	return fmt.Sprintf("%s-e%d", runID, leaseEpoch)
}

type evalItemResult struct {
	status        string
	outputJSON    []byte
	correlationID string
	traceID       string
	latencyMs     int64
	cost          float64
	tokenJSON     []byte
	errMsg        string
	scoresJSON    []byte
}

func (r *Runner) writeItemResult(ctx context.Context, run evalRunRow, itemID string, leaseEpoch int64, result evalItemResult) error {
	ctx = contextkeys.WithTenantID(ctx, run.TenantID)
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	// Lock the live attempt before its item. A stop/retry either sees the
	// answer and its increment together, or fences both out. Finalization
	// computes full score distributions just once, not every 25 examples.
	writeRes, err := r.db.ExecContext(ctx, `
		WITH owner AS (
			SELECT id FROM eval_runs
			WHERE id=$11 AND tenant_id=$10 AND lease_epoch=$12 AND status='running'
			FOR UPDATE
		), finished AS (
			UPDATE eval_run_items i
			SET status=$2, output=$3, trace_id=$4, latency_ms=$5, cost=$6,
				token_usage=$7, error=$8, scores=$9, updated_at=NOW(), correlation_id=$13
			FROM owner
			WHERE i.id=$1 AND i.tenant_id=$10 AND i.eval_run_id=owner.id AND i.status='running'
			RETURNING i.eval_run_id, i.status
		)
		UPDATE eval_runs r
		SET completed_items = r.completed_items + (f.status='completed')::int,
			failed_items = r.failed_items + (f.status='failed')::int, updated_at=NOW()
		FROM finished f
		WHERE r.id=f.eval_run_id AND r.tenant_id=$10 AND r.lease_epoch=$12 AND r.status='running'
	`, itemID, result.status, result.outputJSON, result.traceID, result.latencyMs, result.cost, result.tokenJSON, result.errMsg, result.scoresJSON, run.TenantID, run.ID, leaseEpoch, result.correlationID)
	if err != nil {
		return err
	}
	if rows, err := writeRes.RowsAffected(); err != nil {
		return err
	} else if rows != 1 {
		return errEvalRunLeaseLost
	}
	return nil
}

func (r *Runner) runModelEval(ctx context.Context, run evalRunRow, item pendingItemRow) (interface{}, map[string]interface{}, int64, string, float64, error) {
	input, err := parseJSONBytes(item.Input)
	if err != nil {
		return nil, nil, 0, "", 0, fmt.Errorf("failed to parse input: %w", err)
	}

	model := run.EvalTargetID
	if model == "" {
		if cfg := parseEvalConfig(run.EvalConfig); cfg != nil {
			if v, ok := cfg["model"].(string); ok && v != "" {
				model = v
			}
		}
	}
	if model == "" {
		if meta := parseJSONBytesNoErr(item.Metadata); meta != nil {
			if m, ok := meta.(map[string]interface{}); ok {
				if v, ok := m["model"].(string); ok && v != "" {
					model = v
				}
			}
		}
	}
	if model == "" {
		return nil, nil, 0, "", 0, fmt.Errorf("model target not specified")
	}

	cfg := parseEvalConfig(run.EvalConfig)

	// When the eval config carries a prompt template (`prompt_messages`), render
	// it against the dataset item — substituting {{input}}/{{expected}} — instead
	// of deriving the request straight from the raw input. This is what lets a
	// playground "experiment" snapshot reproduce a task's system+user prompt
	// faithfully (see the frontend's applyRowTemplate).
	var reqPayload map[string]interface{}
	if tmpl := extractPromptMessages(cfg); tmpl != nil {
		expected := parseJSONBytesNoErr(item.ExpectedOutput)
		engine := "mustache"
		if e, ok := cfg["templating"].(string); ok && e != "" {
			engine = e
		}
		reqPayload = map[string]interface{}{
			"model":    model,
			"messages": renderPromptTemplate(tmpl, input, expected, engine),
		}
	} else {
		reqPayload = buildChatRequest(input, model)
	}
	if reqPayload == nil {
		return nil, nil, 0, "", 0, fmt.Errorf("unable to build chat request from dataset input")
	}

	// Ensure non-streaming so we get a single JSON response
	reqPayload["stream"] = false

	if cfg != nil {
		mergeEvalConfig(reqPayload, cfg)
	}

	// Every run on this dataset shares one session in Observability.
	result, err := callGateway(ctx, run.TenantID, run.DatasetID, reqPayload, 90*time.Second)
	if err != nil {
		return nil, nil, result.latencyMS, result.correlationID, 0, err
	}
	return extractChatOutput(result.data), extractTokenUsage(result.data), result.latencyMS, result.correlationID, responseCost(result.data, metrics.CalculateCostWithCacheTokens), nil
}

func buildChatRequest(input interface{}, model string) map[string]interface{} {
	switch v := input.(type) {
	case map[string]interface{}:
		if msgs, ok := v["messages"]; ok {
			return map[string]interface{}{"model": model, "messages": msgs}
		}
		if msg, ok := v["message"]; ok {
			return map[string]interface{}{"model": model, "messages": []interface{}{msg}}
		}
		if content, ok := v["content"]; ok {
			return map[string]interface{}{
				"model": model,
				"messages": []map[string]interface{}{
					{"role": "user", "content": content},
				},
			}
		}
		if prompt, ok := v["prompt"]; ok {
			return map[string]interface{}{
				"model": model,
				"messages": []map[string]interface{}{
					{"role": "user", "content": prompt},
				},
			}
		}
		if msgs, ok := v["input"].([]any); ok {
			return map[string]any{"model": model, "messages": msgs}
		}
		if text, ok := v["input"].(string); ok {
			return buildChatRequest(text, model)
		}
		if text, ok := v["text"]; ok {
			return map[string]interface{}{
				"model": model,
				"messages": []map[string]interface{}{
					{"role": "user", "content": text},
				},
			}
		}
		if raw, ok := v["raw"]; ok {
			return map[string]interface{}{
				"model": model,
				"messages": []map[string]interface{}{
					{"role": "user", "content": raw},
				},
			}
		}
		// Last resort: if map has any content, serialize it as the user message
		if len(v) > 0 {
			data, _ := json.Marshal(v)
			return map[string]interface{}{
				"model": model,
				"messages": []map[string]interface{}{
					{"role": "user", "content": string(data)},
				},
			}
		}
	case []interface{}:
		return map[string]interface{}{
			"model":    model,
			"messages": v,
		}
	case string:
		return map[string]interface{}{
			"model": model,
			"messages": []map[string]interface{}{
				{"role": "user", "content": v},
			},
		}
	}
	return nil
}

func extractChatOutput(resp map[string]interface{}) interface{} {
	if choices, ok := resp["choices"].([]interface{}); ok && len(choices) > 0 {
		if choice, ok := choices[0].(map[string]interface{}); ok {
			if msg, ok := choice["message"].(map[string]interface{}); ok {
				return msg
			}
			if text, ok := choice["text"]; ok {
				return map[string]interface{}{"role": "assistant", "content": text}
			}
		}
	}
	return nil
}

func extractTokenUsage(resp map[string]interface{}) map[string]interface{} {
	if usage, ok := resp["usage"].(map[string]interface{}); ok {
		return usage
	}
	return map[string]interface{}{}
}

func parseEvalConfig(raw []byte) map[string]interface{} {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func mergeEvalConfig(dst map[string]interface{}, cfg map[string]interface{}) {
	for k, v := range cfg {
		// Skip keys that are not gateway chat-completion params: the model is
		// applied separately, and prompt_messages/templating/messages are
		// prompt-template inputs consumed by renderPromptTemplate above.
		switch k {
		case "model", "prompt_messages", "templating", "messages", "dataset_version_id", "prompt_version_id", "prompt_version", "prompt_name", "prompt_id", "retrieval", "playground":
			continue
		}
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
}

// extractPromptMessages returns the eval config's prompt template messages, or
// nil if none are configured.
func extractPromptMessages(cfg map[string]interface{}) []interface{} {
	if cfg == nil {
		return nil
	}
	if pm, ok := cfg["prompt_messages"].([]interface{}); ok && len(pm) > 0 {
		return pm
	}
	return nil
}

var promptVarRe = regexp.MustCompile(`\{\{\s*(input|expected|context|input\.[a-zA-Z0-9_.-]+)\s*\}\}`)

// renderPromptTemplate substitutes {{input}}/{{expected}} into each template
// message's content and returns chat-completion messages. Mirrors the
// playground's applyRowTemplate so a snapshot reproduces the task exactly.
// engine "none" disables substitution.
func renderPromptTemplate(msgs []interface{}, input, expected interface{}, engine string) []map[string]interface{} {
	inStr := templateText(input)
	expStr := templateText(expected)
	out := make([]map[string]interface{}, 0, len(msgs))
	for _, m := range msgs {
		mm, ok := m.(map[string]interface{})
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		if role == "" {
			role = "user"
		}
		content, _ := mm["content"].(string)
		if engine != "none" {
			content = promptVarRe.ReplaceAllStringFunc(content, func(tok string) string {
				name := strings.TrimSpace(tok[2 : len(tok)-2])
				switch name {
				case "expected":
					return expStr
				case "input":
					return inStr
				}
				value := input
				for _, field := range strings.Split(strings.TrimPrefix(name, "input."), ".") {
					obj, ok := value.(map[string]any)
					if !ok {
						return ""
					}
					value = obj[field]
				}
				return templateText(value)
			})
		}
		out = append(out, map[string]interface{}{"role": role, "content": content})
	}
	return out
}

// templateText derives a string form of a dataset item field for {{var}}
// substitution. Mirrors the frontend's structToText: unwrap common single-value
// shapes, else JSON-encode.
func templateText(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case map[string]interface{}:
		for _, k := range []string{"input", "value", "text", "output", "expected", "expected_output", "content", "prompt"} {
			if val, ok := t[k]; ok {
				return templateText(val)
			}
		}
		if len(t) == 1 {
			for _, val := range t {
				return templateText(val)
			}
		}
		b, _ := json.Marshal(t)
		return string(b)
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func parseJSONBytesNoErr(raw []byte) interface{} {
	if len(raw) == 0 {
		return nil
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func (r *Runner) updateRunStats(ctx context.Context, runID, tenantID string, leaseEpoch int64) error {
	var total, completed, failed int
	err := r.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) as total,
			COUNT(*) FILTER (WHERE status = 'completed') as completed,
			COUNT(*) FILTER (WHERE status = 'failed') as failed
		FROM eval_run_items
		WHERE eval_run_id = $1 AND tenant_id = $2
	`, runID, tenantID).Scan(&total, &completed, &failed)
	if err != nil {
		return err
	}

	scoreSummary, err := r.buildScoreSummary(ctx, runID, tenantID, completed)
	if err != nil {
		return err
	}

	res, err := r.db.ExecContext(ctx, `
		UPDATE eval_runs
		SET total_items = $2, completed_items = $3, failed_items = $4,
			score_summary = $5, updated_at = NOW()
		WHERE id = $1 AND tenant_id = $6 AND lease_epoch=$7 AND status='running'
	`, runID, total, completed, failed, scoreSummary, tenantID, leaseEpoch)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errEvalRunLeaseLost
	}
	return err
}

func (r *Runner) finalizeRun(ctx context.Context, runID, tenantID string, leaseEpoch int64) error {
	var pending int
	if err := r.db.GetContext(ctx, &pending, `
		SELECT COUNT(*) FROM eval_run_items
		WHERE eval_run_id = $1 AND tenant_id = $2 AND status IN ('pending','running')
	`, runID, tenantID); err != nil {
		return err
	}
	if pending > 0 {
		return fmt.Errorf("incomplete evaluation items remain")
	}

	if err := r.updateRunStats(ctx, runID, tenantID, leaseEpoch); err != nil {
		return err
	}
	var failed int
	if err := r.db.GetContext(ctx, &failed, `
		SELECT COUNT(*) FROM eval_run_items
		WHERE eval_run_id = $1 AND tenant_id = $2 AND status = 'failed'
	`, runID, tenantID); err != nil {
		return err
	}

	finalStatus := "completed"
	if failed > 0 {
		finalStatus = "failed"
	}

	res, err := r.db.ExecContext(ctx, `
		UPDATE eval_runs
		SET status = $2::varchar,
            failure_reason=CASE WHEN $2::varchar='failed' THEN 'Some examples failed. Open the failed rows for details.' ELSE '' END,
            completed_at = NOW(),
			lease_owner = NULL,
			lease_expires_at = NULL,
			updated_at = NOW()
		WHERE id = $1
			AND tenant_id = $3
			AND lease_epoch = $4
			AND status NOT IN ('completed','failed','cancelled')
	`, runID, finalStatus, tenantID, leaseEpoch)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return nil
	}

	// Clean up sandboxes for this run after this caller wins the terminal
	// transition; stale finalizers must not reap the current owner's sandboxes.
	if r.sandboxScorer != nil {
		r.sandboxScorer.DestroyRunSandboxes(ctx, runID)
	}

	// Run regression detection against baseline (best-effort, don't fail the run)
	if finalStatus == "completed" {
		if regResult, regErr := CheckRegression(ctx, r.db, tenantID, runID); regErr != nil {
			logger.WithError(regErr).Warn("regression check failed for run ", runID)
		} else if regResult != nil {
			if storeErr := StoreRegressionResult(ctx, r.db, tenantID, runID, leaseEpoch, regResult); storeErr != nil {
				logger.WithError(storeErr).Warn("failed to store regression result for run ", runID)
				return nil
			}
			if regResult.HasRegression {
				logger.Warn("regression detected in eval run ", runID, " vs baseline ", regResult.BaselineRunID)
				r.depsMu.RLock()
				notifier := r.regNotifier
				r.depsMu.RUnlock()
				if notifier != nil {
					notifier.NotifyRegression(ctx, tenantID, runID, regResult)
				}
			}
		}
	}

	return nil
}

// Numeric scores include boolean pass rates. Keep label counts separate:
// missing data, mixed types and a grade of zero must never be conflated.
// Bound the size of the distribution copied into every run history response.
func (r *Runner) buildScoreSummary(ctx context.Context, runID, tenantID string, completed int) ([]byte, error) {
	if completed == 0 {
		return []byte("{}"), nil
	}
	var summary []byte
	err := r.db.GetContext(ctx, &summary, `
WITH scored AS (
    SELECT s.key,
      CASE jsonb_typeof(s.value)
        WHEN 'boolean' THEN CASE WHEN s.value='true'::jsonb THEN 1.0 ELSE 0.0 END
        WHEN 'number' THEN (s.value#>>'{}')::float8
      END AS numeric_value,
      CASE WHEN jsonb_typeof(s.value)='string' THEN s.value#>>'{}' END AS label
    FROM eval_run_items i CROSS JOIN LATERAL jsonb_each(i.scores) AS s(key,value)
    WHERE i.eval_run_id=$1 AND i.tenant_id=$2 AND i.status='completed'
      AND jsonb_typeof(s.value) IN ('number','boolean','string')
      AND s.key NOT LIKE '%\_error' AND s.key NOT LIKE '%\_reason'
), stats AS (
    SELECT key,count(*) AS n, count(numeric_value) AS measured,
           avg(numeric_value) AS mean,min(numeric_value) AS low,max(numeric_value) AS high
    FROM scored GROUP BY key
), labels AS (
    SELECT key,label,count(*) AS n,row_number() OVER (PARTITION BY key ORDER BY count(*) DESC,label) AS rank
    FROM scored WHERE label IS NOT NULL GROUP BY key,label
), distribution AS (
    SELECT key,jsonb_agg(jsonb_build_object('label',left(label,120),'count',n) ORDER BY rank) AS buckets
    FROM labels WHERE rank<=8 GROUP BY key
)
SELECT CASE WHEN count(*)=0 THEN '{}'::jsonb ELSE jsonb_build_object('scores',jsonb_agg(
    jsonb_build_object('name',s.key,'count',s.n) ||
    CASE WHEN s.measured=s.n THEN jsonb_build_object('avgScore',s.mean,'minScore',s.low,'maxScore',s.high)
         ELSE jsonb_build_object('labels',d.buckets) END
    ORDER BY s.key)) END
FROM stats s LEFT JOIN distribution d USING(key)`, runID, tenantID)
	return summary, err
}

func parseJSON(raw string) (interface{}, error) {
	var out interface{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func parseJSONBytes(raw []byte) (interface{}, error) {
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
