package scores

// TenantFilter returns the WHERE fragment, and the args it binds, that scopes
// an otel_trace_scores read to one tenant. prefix qualifies the columns
// ("s." when the table is aliased).
//
// Scores carry their tenant in TenantId, stamped by the recorder from
// server-side context. Rows written before that column existed stored the
// tenant in Environment, but only the agent autoscorer did so: the sampling
// runner wrote the trace's deployment environment there (a value the
// customer controls) and the score API left it empty. The fallback therefore
// accepts a legacy row only when it has no TenantId, its Environment is the
// tenant, and it carries no score config, which every sampling-runner row
// does. A customer naming its deployment environment after another tenant
// can no longer place scores in that tenant's views.
func TenantFilter(prefix, tenantID string) (string, []interface{}) {
	p := prefix
	clause := "(" + p + "TenantId = ? OR (" + p + "TenantId = '' AND " + p + "Environment = ? AND " + p + "ConfigId = ''))"
	return clause, []interface{}{tenantID, tenantID}
}
