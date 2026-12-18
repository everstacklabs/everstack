package billingidentity

import "testing"

// Exercise the reader against a scratch column before and after it exists.
func limitScopeMigration(t *testing.T) string {
	t.Helper()
	return `ALTER TABLE everstack.organizations ADD COLUMN plan_limit_exempt boolean NOT NULL DEFAULT false`
}
