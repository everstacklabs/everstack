package bucketlifecycle

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// CanEnroll is a read-only preflight for a gateway with no local grant and
// no stored bucket data. A registration hidden by a changed owner or a
// paused instance is never equivalent to an unregistered instance. The
// first create must still call Enroll under its own locks.
func CanEnroll(ctx context.Context, db *sqlx.DB, instance, org, workspace string) bool {
	var ok bool
	err := db.GetContext(ctx, &ok, `SELECT EXISTS (SELECT 1`+scope+active+`
 AND mi.organization_id=$2 AND mi.workspace_id=$3
 AND NOT EXISTS (SELECT 1 FROM everstack.hosting_bucket_registrations WHERE instance_id=$1))`,
		instance, org, workspace)
	return err == nil && ok
}
