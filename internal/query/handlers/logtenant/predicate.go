// Package logtenant provides tenant isolation for operational and OTLP log reads.
package logtenant

// Predicate uses the legacy tenant key only when the canonical key is absent or empty.
// Empty tenants fail closed because missing ClickHouse map entries read as empty strings.
func Predicate(tenantID string) (string, []interface{}) {
	if tenantID == "" {
		return "0 = 1", nil
	}
	return "(LogAttributes['tenant.id'] = ? OR (LogAttributes['tenant.id'] = '' AND LogAttributes['tenant_id'] = ?))", []interface{}{tenantID, tenantID}
}
