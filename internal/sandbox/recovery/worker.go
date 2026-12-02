package recovery

import (
	"context"
	"errors"
	"io"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/google/uuid"
)

type Exporter interface {
	ExportFilesystem(context.Context, string, string, string, int64, io.Writer) error
}
type Worker struct {
	Repo   *Repository
	Store  *snapshot.ObjectStoreBacked
	Runner Exporter
}

func (w *Worker) Run(ctx context.Context, onError func(error)) {
	id := uuid.NewString()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	gc := time.NewTicker(time.Minute)
	defer gc.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-gc.C:
			gcCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := w.Repo.Collect(gcCtx, w.Store)
			cancel()
			if err != nil {
				onError(err)
			}
		case <-ticker.C:
			op, err := w.Repo.Claim(ctx, id)
			if err != nil {
				onError(err)
				continue
			}
			if op == nil {
				continue
			}
			if err := w.Process(ctx, op); err != nil {
				onError(err)
			}
		}
	}
}

func (w *Worker) Process(ctx context.Context, op *Operation) error {
	// A queued capture is a new unit of work. Re-read its persisted instance's
	// policy rather than inheriting the scheduler's earlier decision.
	policyID := op.TenantID
	if op.InstanceID != "" {
		policyID = op.InstanceID
	}
	ctx = contextkeys.WithTenantID(retention.WithoutPolicy(ctx), policyID)
	job, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	var scanned int64
	process := func() error {
		if retention.Enabled(job) {
			return retention.ErrContentPersistence
		}
		// Recover a completed upload after a worker crash without recapturing
		// a different point in time under the same operation ID.
		m, err := w.Store.GetFilesystemCheckpoint(job, op.TenantID, op.ID)
		if err == nil {
			if m.Owner.SandboxID != op.SourceID || m.Owner.Incarnation != op.Incarnation || m.Owner.RunID != op.RunID {
				return errors.New("checkpoint operation ownership mismatch")
			}
			for _, c := range m.Chunks {
				if _, err := w.Repo.ClaimChunk(job, op, c); err != nil {
					return err
				}
			}
			if err := w.Store.RestoreFilesystemCheckpoint(job, op.TenantID, op.ID, io.Discard); err != nil {
				return err
			}
			return w.Repo.Complete(job, op, m)
		}
		if !errors.Is(err, snapshot.ErrSnapshotMissing) {
			return err
		}
		if op.Attempts > 1 {
			scanned = op.MaxScanBytes
			return errors.New("interrupted capture requires a new budgeted request")
		}
		if err := w.Repo.ValidateSource(job, op); err != nil {
			return err
		}
		r, pw := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := w.Runner.ExportFilesystem(job, op.SourceID, op.TenantID, op.BackendRunID, op.MaxScanBytes, pw)
			pw.CloseWithError(err)
			done <- err
		}()
		counter := &countedSource{Reader: r, n: &scanned}
		m, err = w.Store.PutFilesystemCheckpoint(job, op.ID, snapshot.CheckpointOwner{TenantID: op.TenantID, SandboxID: op.SourceID, Incarnation: op.Incarnation, RunID: op.RunID}, counter, op.MaxScanBytes, op.ReservedBytes, func(ctx context.Context, c snapshot.CheckpointChunk) (bool, error) {
			return w.Repo.ClaimChunk(ctx, op, c)
		})
		r.CloseWithError(err)
		exportErr := <-done
		if err != nil {
			return err
		}
		if exportErr != nil {
			return exportErr
		}
		return w.Repo.Complete(job, op, m)
	}
	err := process()
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if failErr := w.Repo.Fail(cleanup, op, scanned); failErr != nil && !errors.Is(failErr, ErrLeaseLost) {
			return errors.Join(err, failErr)
		}
	}
	return err
}

type countedSource struct {
	io.Reader
	n *int64
}

func (r *countedSource) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	*r.n += int64(n)
	return n, err
}
