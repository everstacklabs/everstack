package sandbox

// Durable /workspace persistence across sleep and wake.
//
// A sleeping sandbox has no VM; its /workspace exists only as a tarball.
// That tarball used to live on the gateway pod's local disk, which has no
// persistent volume, so every gateway rollout deleted it and the next wake
// silently booted an empty workspace. Now:
//
//   - Sleep uploads the tarball to object storage (the sandbox R2 store),
//     verifies it by SHA-256 and size, and only then lets the VM be
//     destroyed. Upload failure keeps the VM running and the reconciler
//     retries. A workspace over the size cap is refused with a
//     customer-facing reason and the sandbox keeps running.
//   - Wake downloads and verifies the tarball before any VM is created. A
//     missing or corrupt tarball fails the wake loudly with a
//     customer-facing reason; it never boots an empty workspace in its
//     place.
//   - With object storage unconfigured the old local-disk behaviour
//     remains, with a warning on every sleep.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
)

const (
	// WorkspaceSnapshotTransportMaxBytes is the hard ceiling the snapshot
	// transports enforce (fcagent MaxBytes and execSnapshot). A configured
	// cap above it is clamped.
	WorkspaceSnapshotTransportMaxBytes int64 = 1 << 30
	// DefaultWorkspaceMaxBytes is the default sleep size cap.
	DefaultWorkspaceMaxBytes = WorkspaceSnapshotTransportMaxBytes

	// WorkspaceErrorCodeRestoreFailed prefixes sandbox_instances.error for
	// a wake that could not restore the saved workspace. The recovery
	// checker skips rows carrying it: retrying cannot bring the data back.
	WorkspaceErrorCodeRestoreFailed = "workspace_restore_failed"
	// WorkspaceErrorCodeTooLarge prefixes sandbox_instances.error for a
	// sleep refused because the workspace is over the cap.
	WorkspaceErrorCodeTooLarge = "workspace_too_large"
	// WorkspaceErrorCodeNeedsAttention prefixes sandbox_instances.error for
	// a sandbox automatic cleanup refused to touch because object storage
	// holds its only workspace copy. Also skipped by the recovery checker.
	WorkspaceErrorCodeNeedsAttention = "workspace_needs_attention"

	// RestoreFailedCustomerMessage is shown to the customer (error_reason)
	// when a wake cannot restore the saved workspace.
	RestoreFailedCustomerMessage = "This sandbox could not be started because its saved /workspace from the last sleep is missing or damaged. " +
		"We did not start it with an empty workspace. Delete this sandbox and create a new one, or contact support."

	workspaceUploadTimeout   = 3 * time.Minute
	workspaceDownloadTimeout = 3 * time.Minute
)

var (
	// ErrWorkspaceRestoreFailed marks a permanent wake failure: the saved
	// workspace is missing, corrupt, or unreachable by configuration.
	ErrWorkspaceRestoreFailed = errors.New("sandbox: saved workspace could not be restored")
	// ErrWorkspaceTooLarge marks a sleep refused because the workspace
	// tarball is over the configured cap.
	ErrWorkspaceTooLarge = errors.New("sandbox: workspace exceeds the sleep size limit")
)

// WorkspaceError carries a stable code, an internal detail (safe to log:
// no credentials or URLs) and the customer-facing message.
type WorkspaceError struct {
	kind            error
	Code            string
	Detail          string
	CustomerMessage string
}

func (e *WorkspaceError) Error() string { return e.Code + ": " + e.Detail }

// Is lets errors.Is match the sentinel kind.
func (e *WorkspaceError) Is(target error) bool { return target == e.kind }

// AsWorkspaceError extracts a WorkspaceError from err.
func AsWorkspaceError(err error) (*WorkspaceError, bool) {
	var we *WorkspaceError
	if errors.As(err, &we) && we != nil {
		return we, true
	}
	return nil, false
}

func NewWorkspaceRestoreFailed(detail string) error {
	return &WorkspaceError{
		kind:            ErrWorkspaceRestoreFailed,
		Code:            WorkspaceErrorCodeRestoreFailed,
		Detail:          detail,
		CustomerMessage: RestoreFailedCustomerMessage,
	}
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30 && n%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", n>>30)
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

func NewWorkspaceTooLarge(size, limit int64) error {
	sizeText := "larger than"
	if size > 0 {
		sizeText = fmt.Sprintf("%s compressed, over", formatBytes(size))
	}
	return &WorkspaceError{
		kind:   ErrWorkspaceTooLarge,
		Code:   WorkspaceErrorCodeTooLarge,
		Detail: fmt.Sprintf("workspace tarball %d bytes exceeds cap %d", size, limit),
		CustomerMessage: fmt.Sprintf(
			"This sandbox was not put to sleep because its /workspace is %s the %s limit for sleeping sandboxes. "+
				"It is still running. Remove files from /workspace to let it sleep.",
			sizeText, formatBytes(limit)),
	}
}

// isTransportSizeCapError recognises the size refusals the snapshot
// transports return as plain strings (fcagent server and execSnapshot).
func isTransportSizeCapError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "exceeds cap") || strings.Contains(msg, "snapshot too large")
}

// refuseSleep records a refused sleep: it restarts the in-memory idle clock
// so persistent-agent idle policy does not immediately retry the same
// oversized tarball, logs, and returns err unchanged.
func (m *SandboxManager) refuseSleep(sandboxID string, err error) error {
	m.TouchActivityBySandboxID(sandboxID, "sleep_refused")
	logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
		Warn("sandbox_executor: sleep refused; workspace is over the size cap, VM kept running")
	return err
}

// SetWorkspaceMaxBytes sets the sleep size cap. Zero or negative restores
// the default; values above the transport ceiling are clamped to it.
func (m *SandboxManager) SetWorkspaceMaxBytes(n int64) {
	switch {
	case n <= 0:
		n = DefaultWorkspaceMaxBytes
	case n > WorkspaceSnapshotTransportMaxBytes:
		logger.WithFields("requested_bytes", n, "ceiling_bytes", WorkspaceSnapshotTransportMaxBytes).
			Warn("sandbox: workspace size cap above the snapshot transport ceiling; clamping")
		n = WorkspaceSnapshotTransportMaxBytes
	}
	m.workspaceMaxBytes.Store(n)
}

// WorkspaceMaxBytes returns the effective sleep size cap.
func (m *SandboxManager) WorkspaceMaxBytes() int64 {
	if n := m.workspaceMaxBytes.Load(); n > 0 {
		return n
	}
	return DefaultWorkspaceMaxBytes
}

// workspaceStore returns the verified workspace store, or false when
// object storage is not configured.
func (m *SandboxManager) workspaceStore() (snapshot.WorkspaceStore, bool) {
	ws, ok := m.snapshotStore().(snapshot.WorkspaceStore)
	return ws, ok
}

// WorkspacePersistenceConfigured reports whether sleeping workspaces are
// persisted to object storage.
func (m *SandboxManager) WorkspacePersistenceConfigured() bool {
	_, ok := m.workspaceStore()
	return ok
}

// resolveTenantID returns the tenant that owns sandboxID, preferring the
// config value and falling back to the row column.
func (m *SandboxManager) resolveTenantID(ctx context.Context, sandboxID, fromConfig string) string {
	if t := strings.TrimSpace(fromConfig); t != "" {
		return t
	}
	if m.db == nil {
		return ""
	}
	var tenantID string
	_ = m.db.GetContext(ctx, &tenantID, `SELECT tenant_id FROM sandbox_instances WHERE id = $1`, sandboxID)
	return strings.TrimSpace(tenantID)
}

// checkWorkspaceSize enforces the sleep size cap on a local tarball.
func (m *SandboxManager) checkWorkspaceSize(localPath string) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("stat workspace tarball: %w", err)
	}
	if limit := m.WorkspaceMaxBytes(); info.Size() > limit {
		return NewWorkspaceTooLarge(info.Size(), limit)
	}
	return nil
}

// persistWorkspace uploads the local tarball and returns the ref to store
// on the row. With object storage unconfigured it returns the local path
// (legacy behaviour) and logs a warning. An error means nothing durable was
// written and the caller must not destroy the VM.
func (m *SandboxManager) persistWorkspace(ctx context.Context, tenantID, sandboxID, localPath string) (string, error) {
	ws, ok := m.workspaceStore()
	if !ok {
		logger.WithFields("sandbox_id", sandboxID).
			Warn("sandbox_executor: workspace persistence is NOT configured (EVS_SANDBOX_R2_*); the sleeping workspace stays on this gateway's local disk and is lost when the gateway pod restarts")
		return localPath, nil
	}
	upCtx, cancel := context.WithTimeout(ctx, workspaceUploadTimeout)
	defer cancel()
	ref, err := ws.PutWorkspace(upCtx, tenantID, sandboxID, localPath)
	if err != nil {
		return "", fmt.Errorf("persist workspace to object storage: %w", err)
	}

	// The new generation is verified; older ones are now redundant.
	// Best-effort: a leftover is pruned next sleep or deleted on terminate.
	pruneCtx, pruneCancel := context.WithTimeout(ctx, 30*time.Second)
	if err := ws.PruneWorkspaces(pruneCtx, tenantID, sandboxID, ref); err != nil {
		logger.WithFields("sandbox_id", sandboxID, "error", err.Error()).
			Warn("sandbox_executor: pruning older workspace tarballs failed")
	}
	pruneCancel()
	_ = os.Remove(localPath)

	logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID, "size_bytes", ref.SizeBytes).
		Info("sandbox_executor: workspace persisted to object storage and verified")
	return ref.String(), nil
}

// isPermanentWorkspaceFetchError reports whether retrying the download
// cannot help.
func isPermanentWorkspaceFetchError(err error) bool {
	return errors.Is(err, snapshot.ErrSnapshotMissing) ||
		errors.Is(err, snapshot.ErrWorkspaceCorrupt) ||
		errors.Is(err, snapshot.ErrWorkspaceRefForeign) ||
		errors.Is(err, snapshot.ErrInvalidWorkspaceOwner) ||
		errors.Is(err, snapshot.ErrWorkspaceStoreUnsupported)
}

// materializeWorkspace resolves the row's workspace refs to a verified
// local tarball ready to restore. It returns "" with no error only when no
// workspace was ever saved. downloaded reports whether the file is a
// temporary download the caller should delete after restoring.
//
// Errors are either a *WorkspaceError (permanent: the saved workspace is
// gone or corrupt) or a plain error (transient: retry).
func (m *SandboxManager) materializeWorkspace(ctx context.Context, tenantID, sandboxID, snapshotRef, archiveRef string) (localPath string, downloaded bool, err error) {
	refs := make([]string, 0, 2)
	for _, r := range []string{snapshotRef, archiveRef} {
		if r = strings.TrimSpace(r); r != "" {
			refs = append(refs, r)
		}
	}
	if len(refs) == 0 {
		return m.adoptLatestWorkspaceForRestore(ctx, tenantID, sandboxID)
	}

	var transient error
	var reasons []string
	for _, r := range refs {
		path, dl, fetchErr := m.fetchWorkspaceRef(ctx, tenantID, sandboxID, r)
		if fetchErr == nil {
			return path, dl, nil
		}
		if isPermanentWorkspaceFetchError(fetchErr) || errors.Is(fetchErr, ErrWorkspaceRestoreFailed) {
			reasons = append(reasons, fetchErr.Error())
			continue
		}
		transient = fetchErr
	}
	if transient != nil {
		return "", false, fmt.Errorf("download saved workspace: %w", transient)
	}
	detail := strings.Join(reasons, "; ")
	logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID, "detail", detail).
		Error("sandbox_executor: saved workspace could not be restored; refusing to wake with an empty workspace")
	return "", false, NewWorkspaceRestoreFailed(detail)
}

// adoptLatestWorkspaceForRestore covers a row that carries no workspace
// ref although a verified generation exists in object storage: the stop
// uploaded it and destroyed the VM, but the row write-back was lost.
// Consumed generations are deleted once a wake commits (see
// ReleaseConsumedWorkspace), so any generation found here was written
// after the sandbox last woke and is its newest durable workspace.
func (m *SandboxManager) adoptLatestWorkspaceForRestore(ctx context.Context, tenantID, sandboxID string) (string, bool, error) {
	ws, ok := m.workspaceStore()
	if !ok {
		return "", false, nil
	}
	found := false
	var adopted snapshot.WorkspaceRef
	path, downloaded, err := m.downloadWorkspace(ctx, sandboxID, func(ctx context.Context, f *os.File) error {
		ref, fnd, err := ws.LatestWorkspace(ctx, tenantID, sandboxID, f)
		found, adopted = fnd, ref
		return err
	})
	if err != nil {
		if isPermanentWorkspaceFetchError(err) {
			logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID, "error", err.Error()).
				Error("sandbox_executor: an unreferenced workspace exists but cannot be verified; refusing to wake with an empty workspace")
			return "", false, NewWorkspaceRestoreFailed("unreferenced workspace generation failed verification: " + err.Error())
		}
		return "", false, fmt.Errorf("look up stored workspace: %w", err)
	}
	if !found {
		_ = os.Remove(path)
		return "", false, nil
	}
	logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID, "size_bytes", adopted.SizeBytes).
		Warn("sandbox_executor: row had no workspace ref; adopted the newest verified generation from object storage")
	return path, downloaded, nil
}

// adoptLatestWorkspaceRef returns the ref of the newest verified
// generation without keeping its bytes ("" when none). Used by a stop
// retry whose guest is already gone: the previous attempt may have
// uploaded the workspace before its row write was lost.
func (m *SandboxManager) adoptLatestWorkspaceRef(ctx context.Context, tenantID, sandboxID string) (string, error) {
	ws, ok := m.workspaceStore()
	if !ok {
		return "", nil
	}
	ref, found, err := ws.LatestWorkspace(ctx, tenantID, sandboxID, io.Discard)
	if err != nil {
		if isPermanentWorkspaceFetchError(err) {
			// The wake path repeats the lookup and fails loudly.
			logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID, "error", err.Error()).
				Error("sandbox_executor: stored workspace generation failed verification during stop")
			return "", nil
		}
		return "", fmt.Errorf("look up stored workspace: %w", err)
	}
	if !found {
		return "", nil
	}
	logger.WithFields("sandbox_id", sandboxID, "tenant_id", tenantID).
		Warn("sandbox_executor: guest gone on stop retry; adopted the workspace a previous attempt already persisted")
	return ref.String(), nil
}

// ReleaseConsumedWorkspace deletes the sandbox's workspace generations once
// a wake has committed (the reconciler calls it after the reviving to
// running write). This keeps "a generation exists" meaning "written since
// the last wake", which the adoption and reaper guards rely on.
func (m *SandboxManager) ReleaseConsumedWorkspace(ctx context.Context, sandboxID, tenantID string) error {
	ws, ok := m.workspaceStore()
	if !ok {
		return nil
	}
	owner := m.resolveTenantID(ctx, sandboxID, tenantID)
	if owner == "" {
		return fmt.Errorf("release workspace: no tenant for sandbox %s", sandboxID)
	}
	return ws.PruneWorkspaces(ctx, owner, sandboxID, snapshot.WorkspaceRef{})
}

// HasDurableWorkspace reports whether object storage holds a workspace
// generation written since the sandbox last woke. Automatic cleanup must
// not terminate such a sandbox: terminate deletes the only copy.
func (m *SandboxManager) HasDurableWorkspace(ctx context.Context, sandboxID string) (bool, error) {
	ws, ok := m.workspaceStore()
	if !ok {
		return false, nil
	}
	owner := m.resolveTenantID(ctx, sandboxID, "")
	if owner == "" {
		return false, fmt.Errorf("no tenant for sandbox %s", sandboxID)
	}
	return ws.HasWorkspace(ctx, owner, sandboxID)
}

func (m *SandboxManager) fetchWorkspaceRef(ctx context.Context, tenantID, sandboxID, ref string) (string, bool, error) {
	if objRef, ok, parseErr := snapshot.ParseWorkspaceRef(ref); ok {
		if parseErr != nil {
			return "", false, NewWorkspaceRestoreFailed(parseErr.Error())
		}
		ws, configured := m.workspaceStore()
		if !configured {
			return "", false, NewWorkspaceRestoreFailed("workspace is in object storage but object storage is not configured on this gateway")
		}
		return m.downloadWorkspace(ctx, sandboxID, func(ctx context.Context, f *os.File) error {
			return ws.GetWorkspace(ctx, tenantID, sandboxID, objRef, f)
		})
	}

	if ref == string(snapshot.KindWorkspace) {
		// Legacy archive marker: fixed key, no recorded digest.
		store := m.snapshotStore()
		if _, disabled := store.(*snapshot.Disabled); disabled {
			return "", false, NewWorkspaceRestoreFailed("workspace was archived to object storage but object storage is not configured on this gateway")
		}
		if strings.TrimSpace(tenantID) == "" {
			return "", false, NewWorkspaceRestoreFailed("sandbox has no tenant id; cannot locate its archived workspace")
		}
		return m.downloadWorkspace(ctx, sandboxID, func(ctx context.Context, f *os.File) error {
			rc, err := store.GetStream(ctx, tenantID, sandboxID, snapshot.KindWorkspace)
			if err != nil {
				return err
			}
			defer rc.Close()
			_, err = f.ReadFrom(rc)
			return err
		})
	}

	// Legacy local path written before object storage persistence, or by
	// a gateway without object storage configured.
	if _, err := os.Stat(ref); err != nil {
		return "", false, NewWorkspaceRestoreFailed("local workspace tarball is gone (gateway disk is not persistent)")
	}
	return ref, false, nil
}

// downloadWorkspace streams into <dataDir>/<id>/workspace-restore.tar.gz via
// a .partial file, so a failed download never leaves a usable-looking file.
func (m *SandboxManager) downloadWorkspace(ctx context.Context, sandboxID string, fetch func(context.Context, *os.File) error) (string, bool, error) {
	if err := m.ensureDataDirWritable(); err != nil {
		return "", false, fmt.Errorf("prepare sandbox data dir for restore: %w", err)
	}
	dest := filepath.Join(m.dataDir(), sandboxID, "workspace-restore.tar.gz")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", false, err
	}
	tmp := dest + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", false, err
	}
	dlCtx, cancel := context.WithTimeout(ctx, workspaceDownloadTimeout)
	defer cancel()
	if err := fetch(dlCtx, f); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", false, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", false, err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", false, err
	}
	return dest, true, nil
}
