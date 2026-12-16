package sandbox

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
)

// Managed mounts arrive as volume IDs and are persisted as a tenant bucket
// and prefix. An empty ID denotes the entire managed volumes prefix.
func ManagedVolumeID(tenant, kind, bucket, prefix string) (string, bool) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	bucket = strings.TrimSpace(bucket)
	if kind == "everstack-volume" {
		return bucket, bucket != ""
	}
	if (kind != "s3" && kind != "r2") || bucket != volstore.BucketName(tenant) {
		return "", false
	}
	prefix = strings.Trim(path.Clean("/"+strings.TrimSpace(prefix)), "/")
	if prefix == "" || prefix == "volumes" {
		return "", true
	}
	if !strings.HasPrefix(prefix, "volumes/") {
		return "", false
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(prefix, "volumes/"), "/")
	return id, true
}

func ManagedMounts(tenant string, env map[string]string) []string {
	raw := env["SANDBOX_MOUNTS_JSON"]
	if raw == "" {
		return nil
	}
	var mounts []struct{ Type, Bucket, Subpath string }
	if json.Unmarshal([]byte(raw), &mounts) != nil {
		return nil
	}
	var ids []string
	for _, m := range mounts {
		if id, ok := ManagedVolumeID(tenant, m.Type, m.Bucket, m.Subpath); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// Managed mounts must be durable before any guest can see the volume. Both
// ordinary and persistent agent allocations can carry a copied environment.
func (m *SandboxManager) persistMounted(ctx context.Context, inst *Instance) (bool, error) {
	if !m.ProductionEnabled() {
		return false, nil
	}
	tenant := inst.InstanceID
	if tenant == "" {
		tenant = inst.Config.TenantID
	}
	ids := ManagedMounts(tenant, inst.Config.EnvVars)
	if len(ids) == 0 {
		return false, nil
	}
	if m.db == nil {
		return false, ErrProductionUnavailable
	}
	tx, err := m.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, ErrProductionUnavailable
	}
	defer tx.Rollback()
	if err = m.production.CheckVolumeMounts(ctx, tx.Tx, tenant, ids); err != nil {
		return false, err
	}
	res, err := m.writeInstance(inst, tx)
	if err != nil {
		return false, ErrProductionUnavailable
	}
	if rows, err := res.RowsAffected(); err != nil || rows != 1 {
		return false, ErrProductionUnavailable
	}
	if err = tx.Commit(); err != nil {
		return false, ErrProductionUnavailable
	}
	return true, nil
}
