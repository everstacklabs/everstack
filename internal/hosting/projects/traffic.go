package projects

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jmoiron/sqlx"
)

// Use the complete environment, including placements beyond the component
// page. Ownership and incarnation must still match at read time.
const appScope = ` FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND ` + ownedMachine + `
 JOIN sandbox_apps a ON ` + originApp

type Traffic struct {
	Partial         bool      `json:"partial"`
	WindowStart     time.Time `json:"window_start"`
	WindowEnd       time.Time `json:"window_end"`
	Minutes         []Minute  `json:"minutes"`
	P50ResponseMS   float64   `json:"p50_response_ms"`
	FailureFraction float64   `json:"failure_fraction"`
}
type Minute struct {
	Start          time.Time `json:"start"`
	Requests       *int64    `json:"requests"`
	FailedRequests *int64    `json:"failed_requests"`
}

func environmentTraffic(ctx context.Context, q sqlx.QueryerContext, tenant string, env *Environment, end time.Time) *Traffic {
	start := end.Add(-time.Hour)
	rows, err := q.QueryxContext(ctx, `SELECT x.minute,x.requests,x.failed_requests,x.histogram,x.partial`+appScope+`
 JOIN hosting_request_minutes x ON x.tenant_id=h.tenant_id AND x.placement_id=h.placement_id
 WHERE h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3 AND a.label LIKE 'app-%'
  AND x.minute>=date_trunc('minute',h.placed_at,'UTC') AND x.minute>=$4 AND x.minute<$5`, tenant, env.Project.ID, env.ID, start, end)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := &Traffic{WindowStart: start, WindowEnd: end, Minutes: make([]Minute, 60)}
	for i := range out.Minutes {
		out.Minutes[i].Start = start.Add(time.Duration(i) * time.Minute)
	}
	var requests, failed int64
	var bins responseBins
	sparse := map[uint8]int64{}
	for rows.Next() {
		var at time.Time
		var n, bad int64
		var encoded []byte
		var partial bool
		if rows.Scan(&at, &n, &bad, &encoded, &partial) != nil {
			return nil
		}
		out.Partial = out.Partial || partial
		if n == 0 {
			continue
		}
		m := &out.Minutes[int(at.Sub(start)/time.Minute)]
		if m.Requests == nil {
			m.Requests = new(int64)
			m.FailedRequests = new(int64)
		}
		*m.Requests += n
		*m.FailedRequests += bad
		requests += n
		failed += bad
		clear(sparse)
		if json.Unmarshal(encoded, &sparse) != nil {
			return nil
		}
		for i, count := range sparse {
			bins[i] += count
		}
	}
	if rows.Err() != nil || requests == 0 {
		return nil
	}
	out.P50ResponseMS = bins.median(requests)
	out.FailureFraction = float64(failed) / float64(requests)
	return out
}
