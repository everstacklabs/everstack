package buckets

import (
	"context"

	"github.com/jmoiron/sqlx"
)

type ledgers struct {
	bucket, instance, shared Usage
}

func includes(parent, child Usage) bool {
	return parent.Bytes >= child.Bytes && parent.Objects >= child.Objects &&
		parent.ReservedBytes >= child.ReservedBytes && parent.ReservedObjects >= child.ReservedObjects
}

// The bucket row is already locked. Initialize only on admission, in the
// same order as every subsequent change. Ordinary Storage locks only the
// last row. A missing or inconsistent ledger must never release quota.
func lockUsage(ctx context.Context, tx *sqlx.Tx, p Scope, b Bucket, initialize bool) (ledgers, error) {
	l := ledgers{bucket: b.Usage}
	if initialize {
		result, err := tx.ExecContext(ctx, `INSERT INTO hosting_bucket_usage (tenant_id)
 VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, p.Tenant)
		if err != nil {
			return ledgers{}, safeError(err)
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return ledgers{}, ErrUnavailable
		}
		if inserted == 1 {
			// Only the first admission scans the tenant's buckets. A lost
			// ledger must not let an empty sibling reset the instance cap.
			var charged bool
			if err := tx.GetContext(ctx, &charged, `SELECT EXISTS (SELECT 1 FROM hosting_buckets
 WHERE tenant_id=$1 AND (bytes<>0 OR objects<>0 OR reserved_bytes<>0 OR reserved_objects<>0))`, p.Tenant); err != nil || charged {
				return ledgers{}, ErrUnavailable
			}
		}
	}
	i := &l.instance
	if err := tx.QueryRowContext(ctx, `SELECT bytes,objects,reserved_bytes,reserved_objects
 FROM hosting_bucket_usage WHERE tenant_id=$1 FOR UPDATE`, p.Tenant).
		Scan(&i.Bytes, &i.Objects, &i.ReservedBytes, &i.ReservedObjects); err != nil || !includes(*i, b.Usage) {
		return ledgers{}, ErrUnavailable
	}
	if initialize {
		if _, err := tx.ExecContext(ctx, `INSERT INTO object_storage_usage (tenant_id)
 VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, p.Tenant); err != nil {
			return ledgers{}, safeError(err)
		}
	}
	u := &l.shared
	if err := tx.QueryRowContext(ctx, `SELECT total_bytes,object_count,reserved_bytes,reserved_object_count
 FROM object_storage_usage WHERE tenant_id=$1 FOR UPDATE`, p.Tenant).
		Scan(&u.Bytes, &u.Objects, &u.ReservedBytes, &u.ReservedObjects); err != nil || !includes(*u, *i) {
		return ledgers{}, ErrUnavailable
	}
	return l, nil
}

// Subtract from the allowance to avoid overflowing a bigint near its limit.
func fits(used, reserved, extra, limit int64) bool {
	return used >= 0 && reserved >= 0 && extra >= 0 && used <= limit &&
		reserved <= limit-used && extra <= limit-used-reserved
}

func (l ledgers) check(plan, bucketLimit, bytes, objects int64) error {
	if !fits(l.bucket.Objects, l.bucket.ReservedObjects, objects, bucketLimit) ||
		!fits(l.instance.Objects, l.instance.ReservedObjects, objects, MaxInstanceObjects) ||
		!fits(l.instance.Bytes, l.instance.ReservedBytes, bytes, MaxInstanceBytes) ||
		(plan != -1 && (plan == 0 || !fits(l.shared.Bytes, l.shared.ReservedBytes, bytes, plan))) {
		return ErrQuota
	}
	return nil
}

type delta struct {
	bytes, objects, reservedBytes, reservedObjects int64
}

// Called only in the transaction that wins the corresponding state change.
// Never clamp underflow to zero or overwrite ordinary Storage's contribution.
func adjust(ctx context.Context, tx *sqlx.Tx, p Scope, d delta) error {
	if err := exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_buckets SET
 bytes=bytes+$5, objects=objects+$6, reserved_bytes=reserved_bytes+$7, reserved_objects=reserved_objects+$8
 WHERE tenant_id=$1 AND project_id=$2 AND environment_id=$3 AND id=$4`,
		p.Tenant, p.Project, p.Environment, p.Bucket, d.bytes, d.objects, d.reservedBytes, d.reservedObjects)); err != nil {
		return err
	}
	if err := exactlyOne(tx.ExecContext(ctx, `UPDATE hosting_bucket_usage SET
 bytes=bytes+$2, objects=objects+$3, reserved_bytes=reserved_bytes+$4, reserved_objects=reserved_objects+$5,
 updated_at=clock_timestamp() WHERE tenant_id=$1`, p.Tenant, d.bytes, d.objects, d.reservedBytes, d.reservedObjects)); err != nil {
		return err
	}
	return exactlyOne(tx.ExecContext(ctx, `UPDATE object_storage_usage SET
 total_bytes=total_bytes+$2, object_count=object_count+$3, reserved_bytes=reserved_bytes+$4,
 reserved_object_count=reserved_object_count+$5, updated_at=clock_timestamp()
 WHERE tenant_id=$1 AND total_bytes+$2>=0 AND object_count+$3>=0`,
		p.Tenant, d.bytes, d.objects, d.reservedBytes, d.reservedObjects))
}
