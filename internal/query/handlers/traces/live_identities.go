package traces

import (
	"fmt"
	"time"
)

const rawTraceRetention = 30 * 24 * time.Hour

// identityWindow bounds raw reads to retention. Missing starts use the 24 hours
// before the requested end; missing ends use now. Both boundaries are span times,
// just like Metrics, with an exclusive end.
func identityWindow(tenantID string, start, end, now time.Time) metricsWindow {
	if end.IsZero() {
		end = now
	}
	if start.IsZero() {
		start = end.Add(-24 * time.Hour)
	}
	if oldest := now.Add(-rawTraceRetention); start.Before(oldest) {
		start = oldest
	}
	return metricsWindow{TenantID: tenantID, Start: start, End: end}
}

// identityStatsWindow reads retained history before the requested end, so list
// activity filters do not clip an identity's first timestamp, usage or cost.
func identityStatsWindow(w metricsWindow, now time.Time) metricsWindow {
	return identityWindow(w.TenantID, w.End.Add(-rawTraceRetention), w.End, now)
}

// identitySamplesSQL narrows by-id reads to candidate trace ids first. The outer
// sample identity filter remains necessary: a child's id must not override the
// root-preferred identity. Both raw reads use the same tenant and time guards.
func identitySamplesSQL(w metricsWindow, identity, id string) (string, []interface{}) {
	if id == "" {
		return requestSamplesSQL(w)
	}
	identityExpr := sessionSQL()
	if identity == "user_id" {
		identityExpr = userSQL()
	}
	where, args := w.where()
	condition := fmt.Sprintf("TraceId IN (SELECT DISTINCT TraceId FROM otel_traces WHERE %s AND %s = ?)", where, identityExpr)
	return requestSamplesWithConditionSQL(w, condition, append(args, id), true)
}

// Casts retain the existing read model wire types. Tags were always an empty
// array in the legacy writer and remain empty. Last times are latest span start
// times, preserving the previous first/last timestamp convention.
func groupedSessionsSQL(w metricsWindow, q *ListSessionsQuery, id string, activeWindow *metricsWindow) (string, []interface{}) {
	samples, args := identitySamplesSQL(w, "session_id", id)
	having := []string{}
	if activeWindow != nil {
		having = append(having, "max(last_ts) >= ?", "min(ts) < ?")
		args = append(args, activeWindow.Start, activeWindow.End)
	}
	if id != "" {
		having = append(having, "session_id = ?")
		args = append(args, id)
	}
	if q.UserID != "" {
		having = append(having, "user_id = ?")
		args = append(args, q.UserID)
	}
	if q.Search != "" {
		having = append(having, "session_id LIKE ?")
		args = append(args, "%"+q.Search+"%")
	}
	sql := fmt.Sprintf(`SELECT
		session_id,
		argMaxIf(samples.user_id, ts, samples.user_id != '') AS user_id,
		min(ts) AS first_trace_at,
		max(last_ts) AS last_trace_at,
		toUInt32(count()) AS trace_count,
		toUInt64(sum(duration_ns)) AS total_duration_ns,
		toUInt64(sum(input_tokens)) AS total_input_tokens,
		toUInt64(sum(output_tokens)) AS total_output_tokens,
		toUInt64(sum(reported_tokens)) AS total_tokens,
		sum(cost) AS total_cost,
		toUInt64(sum(priced_spans)) AS priced_span_count,
		toUInt64(sum(unpriced_spans)) AS unpriced_span_count,
		toUInt32(countIf(is_error)) AS error_count,
		arrayFilter(x -> x != '', groupUniqArray(model)) AS models,
		CAST([], 'Array(String)') AS tags,
		argMaxIf(samples.environment, ts, samples.environment != '') AS environment,
		groupUniqArray(kind) AS kinds
	FROM (%s) AS samples
	WHERE session_id != ''
	GROUP BY session_id`, samples)
	if len(having) > 0 {
		sql += "\n\tHAVING " + joinConditions(having)
	}
	return sql, args
}

func groupedUsersSQL(w metricsWindow, q *ListUsersQuery, id string, activeWindow *metricsWindow) (string, []interface{}) {
	samples, args := identitySamplesSQL(w, "user_id", id)
	having := []string{}
	if activeWindow != nil {
		having = append(having, "max(last_ts) >= ?", "min(ts) < ?")
		args = append(args, activeWindow.Start, activeWindow.End)
	}
	if id != "" {
		having = append(having, "user_id = ?")
		args = append(args, id)
	}
	if q.Search != "" {
		having = append(having, "user_id LIKE ?")
		args = append(args, "%"+q.Search+"%")
	}
	// Preserve reported totals when the provider omitted the split.
	sql := fmt.Sprintf(`SELECT
		user_id,
		min(ts) AS first_seen,
		max(last_ts) AS last_seen,
		toUInt32(uniqExactIf(session_id, session_id != '')) AS session_count,
		toUInt32(count()) AS trace_count,
		toUInt64(sum(reported_tokens)) AS total_tokens,
		sum(cost) AS total_cost,
		toUInt64(sum(priced_spans)) AS priced_span_count,
		toUInt64(sum(unpriced_spans)) AS unpriced_span_count,
		countIf(is_error) / count() AS error_rate,
		toUInt64(avg(duration_ns)) AS avg_latency_ns
	FROM (%s) AS samples
	WHERE user_id != ''
	GROUP BY user_id`, samples)
	if len(having) > 0 {
		sql += "\n\tHAVING " + joinConditions(having)
	}
	return sql, args
}

func identityPageSQL(grouped, orderBy, identity string, args []interface{}, limit, offset int) (string, []interface{}) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return grouped + "\nORDER BY " + orderBy + " DESC, " + identity + " ASC\nLIMIT ? OFFSET ?", append(args, limit, offset)
}

func listSessionsSQL(w metricsWindow, q *ListSessionsQuery, now time.Time) (string, []interface{}, string, []interface{}) {
	grouped, args := groupedSessionsSQL(identityStatsWindow(w, now), q, "", &w)
	orderBy := "last_trace_at"
	switch q.OrderBy {
	case "trace_count", "total_cost", "first_trace_at":
		orderBy = q.OrderBy
	}
	dataSQL, dataArgs := identityPageSQL(grouped, orderBy, "session_id", args, q.Limit, q.Offset)
	return dataSQL, dataArgs, "SELECT count() FROM (" + grouped + ")", args
}

func listUsersSQL(w metricsWindow, q *ListUsersQuery, now time.Time) (string, []interface{}, string, []interface{}) {
	grouped, args := groupedUsersSQL(identityStatsWindow(w, now), q, "", &w)
	orderBy := "last_seen"
	switch q.OrderBy {
	case "trace_count", "total_cost", "first_seen", "session_count":
		orderBy = q.OrderBy
	}
	dataSQL, dataArgs := identityPageSQL(grouped, orderBy, "user_id", args, q.Limit, q.Offset)
	return dataSQL, dataArgs, "SELECT count() FROM (" + grouped + ")", args
}
