// Package metrics implements lightweight time-series collection for
// per-sandbox resource usage (CPU %, memory, disk).
//
// The Collector runs as a background goroutine, polls Stats() for every
// running sandbox every 30s, and prunes the resource and network histories.
package metrics

import (
	"context"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

const (
	collectionInterval = 30 * time.Second
	retentionPeriod    = 2 * time.Hour
)

// Snapshot is a single resource usage sample.
type Snapshot struct {
	ID          int64     `db:"id"           json:"id"`
	SandboxID   string    `db:"sandbox_id"   json:"sandbox_id"`
	TenantID    string    `db:"tenant_id"    json:"tenant_id"`
	CPUPercent  float64   `db:"cpu_percent"  json:"cpu_percent"`
	MemoryUsage int64     `db:"memory_usage" json:"memory_usage"`
	MemoryLimit int64     `db:"memory_limit" json:"memory_limit"`
	DiskUsedMB  int64     `db:"disk_used_mb" json:"disk_used_mb"`
	CollectedAt time.Time `db:"collected_at" json:"collected_at"`
}

// Collector collects sandbox metrics periodically and stores them.
type Collector struct {
	db  *sqlx.DB
	mgr SandboxStater
}

// SandboxStater is the minimal interface the Collector needs from SandboxManager.
type SandboxStater interface {
	RunningMetricInstances() []*sandbox.Instance
	CollectStats(ctx context.Context, inst *sandbox.Instance) (*sandbox.ContainerStats, error)
}

// NewCollector creates a Collector.
func NewCollector(db *sqlx.DB, mgr SandboxStater) *Collector {
	return &Collector{db: db, mgr: mgr}
}

// Run starts the collection loop. Blocks until ctx is cancelled.
func (c *Collector) Run(ctx context.Context) {
	logger.Info("sandbox_metrics_collector: starting")
	ticker := time.NewTicker(collectionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collect(ctx)
			c.prune(ctx)
		}
	}
}

func (c *Collector) collect(ctx context.Context) {
	var workers sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, inst := range c.mgr.RunningMetricInstances() {
		select {
		case slots <- struct{}{}:
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer func() { <-slots }()
				c.collectInstance(ctx, inst)
			}()
		case <-ctx.Done():
			workers.Wait()
			return
		}
	}
	workers.Wait()
}

func (c *Collector) collectInstance(ctx context.Context, inst *sandbox.Instance) {
	collectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stats, err := c.mgr.CollectStats(collectCtx, inst)
	if err != nil || stats == nil {
		return
	}
	_, _ = c.db.ExecContext(collectCtx,
		`INSERT INTO sandbox_metrics_history (sandbox_id, tenant_id, cpu_percent, memory_usage, memory_limit, disk_used_mb, collected_at)
         VALUES ($1,$2,$3,$4,$5,0,NOW())`,
		inst.ID, inst.Config.TenantID, stats.CPUPercent, stats.MemoryUsage, stats.MemoryLimit)
}

func (c *Collector) prune(ctx context.Context) {
	for _, q := range []string{
		`DELETE FROM sandbox_network_samples WHERE collected_at < now()-interval '25 hours'`,
		`DELETE FROM sandbox_network_activity WHERE minute < now()-interval '25 hours'`,
	} {
		if _, err := c.db.ExecContext(ctx, q); err != nil {
			logger.WithError(err).Warn("could not prune sandbox network history")
		}
	}
	// Keep last 2h worth of data to bound table growth.
	_, _ = c.db.ExecContext(ctx,
		`DELETE FROM sandbox_metrics_history WHERE collected_at < NOW() - INTERVAL '2 hours'`)
}

// Repository handles metric history queries.
type Repository struct {
	db *sqlx.DB
}

// NewRepository creates a Repository.
func NewRepository(db *sqlx.DB) *Repository { return &Repository{db: db} }

// History returns the last N snapshots for a sandbox in ascending time order.
func (r *Repository) History(ctx context.Context, tenantID, sandboxID string, limit int) ([]Snapshot, error) {
	if limit <= 0 || limit > 500 {
		limit = 120 // default: last hour at 30s intervals
	}
	const q = `
		SELECT * FROM (
			SELECT * FROM sandbox_metrics_history
			WHERE tenant_id = $1 AND sandbox_id = $2
			ORDER BY collected_at DESC LIMIT $3
		) t ORDER BY collected_at ASC`
	var snaps []Snapshot
	if err := r.db.SelectContext(ctx, &snaps, q, tenantID, sandboxID, limit); err != nil {
		return nil, err
	}
	if snaps == nil {
		snaps = []Snapshot{}
	}
	return snaps, nil
}

// LatestBatch returns the most recent snapshot for each of the given sandbox IDs.
func (r *Repository) LatestBatch(ctx context.Context, tenantID string, sandboxIDs []string) ([]Snapshot, error) {
	if len(sandboxIDs) == 0 {
		return []Snapshot{}, nil
	}
	// Use a lateral join to get the latest row per sandbox efficiently.
	query, args, err := sqlx.In(
		`SELECT DISTINCT ON (sandbox_id) * FROM sandbox_metrics_history
		 WHERE tenant_id = ? AND sandbox_id IN (?) ORDER BY sandbox_id, collected_at DESC`,
		tenantID, sandboxIDs,
	)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	var snaps []Snapshot
	if err := r.db.SelectContext(ctx, &snaps, query, args...); err != nil {
		return nil, err
	}
	if snaps == nil {
		snaps = []Snapshot{}
	}
	return snaps, nil
}
