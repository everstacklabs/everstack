package v1

import (
	"context"
	"strconv"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/everstacklabs/everstack/internal/storageauth"
)

// Today's plan says nothing about the applicable terms last month. Optional
// allowance failures must not prevent a reader from seeing usage quantities.
func (h hostingUsageReader) allowances(ctx context.Context, tenant string, d entryaccess.Decision, month string, now time.Time) []usage.Allowance {
	if month != now.UTC().Format("2006-01") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var out []usage.Allowance
	if d.Perms.Has("storage.read") {
		if _, err := storageauth.AuthorizeTenant(ctx, storageauth.ActionUsageRead, tenant); err == nil {
			ent := enterprise.ResolveEntitlements(ctx, enterprise.LicenseMonitorFromContext(ctx))
			capacity, capped := ent.Limit(enterprise.UsageTypeStorageBytes)
			if capped && (ent.Source == "managed-plan" || ent.Source == "license" || ent.Source == "ce") {
				n := strconv.FormatInt(capacity, 10)
				out = append(out, usage.Allowance{Scope: "instance", Metric: "storage", Unit: "byte", Quantity: &n})
			}
		}
	}
	return out
}
