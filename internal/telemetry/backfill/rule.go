package backfill

// Rule is shared by Preview and Apply. Tenant values are always bound, including
// the literal tenant check on every individual row in the mutation.
const executionSQL = `lower(JSONExtractString(LogAttributes['log_payload'], 'workflow', 'workflow.execution_id'))`
const tenantSQL = `JSONExtractString(LogAttributes['log_payload'], 'workflow', 'workflow.tenant_id')`
const untaggedSQL = `LogAttributes['tenant.id'] = '' AND LogAttributes['tenant_id'] = '' AND LogAttributes['event'] LIKE 'workflow.node.%' AND TraceId = '' AND NOT mapContains(LogAttributes, 'correlation_id')`

func rowRule() string {
	return untaggedSQL + ` AND ` + tenantSQL + ` = ? AND ? != '' AND ` + executionSQL + ` != ''`
}

// candidatesSQL groups spans over ALL tenants before comparing to the payload.
// Filtering the spans to T first would hide collisions and cross tenant data.
func candidatesSQL(database string) string {
	return `SELECT l.tenant, l.execution_id, l.logs,
 ifNull(r.trace_id, ''), ifNull(r.correlation_id, ''),
 multiIf(l.execution_id = '' OR ifNull(r.span_count, 0) = 0, 'no_run_span',
 empty(ifNull(r.tenants, [])) OR arrayExists(t -> t = '' OR t != l.tenant, ifNull(r.tenants, [])), 'collision',
 ifNull(r.trace_count, 0) != 1 OR ifNull(r.trace_id, '') = '', 'multi_trace', 'eligible') AS span_reason
 FROM (
 SELECT ` + tenantSQL + ` AS tenant, ` + executionSQL + ` AS execution_id, count() AS logs
 FROM ` + database + `.otel_logs WHERE ` + untaggedSQL + ` AND ` + tenantSQL + ` != ''
 GROUP BY tenant, execution_id
 ) l LEFT JOIN (
 SELECT lower(SpanAttributes['run.id']) AS execution_id, count() AS span_count,
 groupUniqArray(SpanAttributes['tenant.id']) AS tenants,
 uniqExact(TraceId) AS trace_count, any(TraceId) AS trace_id,
 any(SpanAttributes['correlation_id']) AS correlation_id
 FROM ` + database + `.otel_traces WHERE SpanName = 'workflow.run'
 GROUP BY execution_id
 ) r ON l.execution_id = r.execution_id`

}

func mutationSQL(database, mapping string) string {
	return `ALTER TABLE ` + database + `.otel_logs UPDATE LogAttributes = mapUpdate(LogAttributes,
 map('tenant.id', ?, 'tenant_id', ?, 'correlation_id', joinGet('` + mapping + `', 'correlation_id', ` + executionSQL + `),
 'evs.backfill_run', ?)), TraceId = joinGet('` + mapping + `', 'trace_id', ` + executionSQL + `)
 WHERE ` + rowRule() + ` AND ` + executionSQL + ` IN (SELECT execution_id FROM ` + mapping + `)
 SETTINGS mutations_sync = 0`
}
