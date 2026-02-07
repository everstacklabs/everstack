package sandbox

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Reaper periodically cleans up expired sandbox instances.
// Follows the same pattern as runtime.StaleDetector and HeartbeatWriter.
type Reaper struct {
	manager  *SandboxManager
	interval time.Duration
	cancel   context.CancelFunc
	done     chan struct{}
}

// NewReaper creates and starts a new reaper goroutine.
func NewReaper(manager *SandboxManager, interval time.Duration) *Reaper {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Reaper{
		manager:  manager,
		interval: interval,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	go r.run(ctx)
	return r
}

func (r *Reaper) run(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	// Immediate startup sweep
	r.sweep()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.sweep()
		}
	}
}

func (r *Reaper) sweep() {
	// Flush in-memory LastUsedAt timestamps to the database before checking
	// for expired instances. This runs at most once per sweep interval (60s).
	r.manager.flushLastUsedTimestamps()

	expired := r.manager.GetExpiredInstances()
	if len(expired) == 0 {
		return
	}

	logger.WithFields("count", len(expired)).Info("sandbox_reaper: cleaning up expired sandboxes")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for _, sessionID := range expired {
		if err := r.manager.Destroy(ctx, sessionID); err != nil {
			logger.WithFields("session_id", sessionID, "error", err.Error()).
				Warn("sandbox_reaper: failed to destroy expired sandbox")
		}
	}
}

// Stop shuts down the reaper goroutine and waits for it to finish.
func (r *Reaper) Stop() {
	r.cancel()
	<-r.done
}
