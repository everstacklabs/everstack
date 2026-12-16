package sandbox

import (
	"bytes"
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
	if !strings.HasPrefix(prefix, "volumes/") {
		// The credential grants bucket-wide access regardless of prefix.
		return "", true
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(prefix, "volumes/"), "/")
	return id, true
}

func ManagedMounts(tenant string, env map[string]string) []string {
	return ManagedMountIDs(tenant, "", env["SANDBOX_MOUNTS_JSON"])
}

// ManagedMountIDs also recognizes the bucket recorded by the provisioner.
// Never decode or return credential fields from the stored mount.
func ManagedMountIDs(tenant, storedBucket, raw string) []string {
	if raw == "" {
		return nil
	}
	var mounts []json.RawMessage
	if json.Unmarshal([]byte(raw), &mounts) != nil {
		return nil
	}
	var ids []string
	for _, m := range mounts {
		// Preserve duplicate keys. Decoding into a map would hide a second
		// key whose null value leaves the guest's earlier string intact.
		dec := json.NewDecoder(bytes.NewReader(m))
		if token, err := dec.Token(); err != nil || token != json.Delim('{') {
			continue
		}
		fields := make(map[string]string, 3)
		for dec.More() {
			token, err := dec.Token()
			key, ok := token.(string)
			var data json.RawMessage
			if err != nil || !ok || dec.Decode(&data) != nil {
				return []string{""}
			}
			// Use the same Unicode case folding as encoding/json's struct decoder.
			switch {
			case strings.EqualFold(key, "type"):
				key = "type"
			case strings.EqualFold(key, "bucket"):
				key = "bucket"
			case strings.EqualFold(key, "subpath"):
				key = "subpath"
			default:
				continue
			}
			// JSONB loses the order of differently cased keys. An ambiguous
			// mount could refer to any volume in the tenant's bucket.
			var value string
			if _, seen := fields[key]; seen || json.Unmarshal(data, &value) != nil {
				return []string{""}
			}
			fields[key] = value
		}
		kind, bucket, prefix := fields["type"], fields["bucket"], fields["subpath"]
		if storedBucket != "" && strings.TrimSpace(bucket) == storedBucket && !strings.EqualFold(strings.TrimSpace(kind), "everstack-volume") {
			bucket = volstore.BucketName(tenant)
		}
		if id, ok := ManagedVolumeID(tenant, kind, bucket, prefix); ok {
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
	if err = m.production.CheckVolumeMounts(ctx, tx.Tx, tenant, inst.ID, ids); err != nil {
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
