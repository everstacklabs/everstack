package projects

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
)

const requestBatch = 4096

type requestSample struct {
	Tenant    string    `json:"tenant"`
	Placement string    `json:"placement"`
	Started   time.Time `json:"started"`
	Duration  int64     `json:"duration"`
	Failure   string    `json:"failure"`
}

// RequestRecorder never waits for the observation store on the public path.
// One consumer owns batching, expiry and the final drain on gateway shutdown.
type RequestRecorder struct {
	store   *Store
	queue   chan requestSample
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	dropped atomic.Uint64
}

func (s *Store) NewRequestRecorder() *RequestRecorder {
	r := &RequestRecorder{store: s, queue: make(chan requestSample, 4*requestBatch), stop: make(chan struct{}), done: make(chan struct{})}
	go r.run()
	return r
}

func (r *RequestRecorder) RecordRequest(tenant, placement string, started time.Time, elapsed time.Duration, status int) {
	if tenant == "" || placement == "" || elapsed < 0 {
		return
	}
	sample := requestSample{Tenant: tenant, Placement: placement, Started: started.UTC(), Duration: elapsed.Microseconds()}
	switch {
	case status == 504:
		sample.Failure = "Hosting app gateway timeout"
	case status >= 500 && status < 600:
		sample.Failure = "Hosting app server error"
	}
	select {
	case r.queue <- sample:
	default:
		r.dropped.Add(1)
	}
}

func (r *RequestRecorder) Stop() {
	if r == nil {
		return
	}
	r.once.Do(func() { close(r.stop) })
	<-r.done
}

func (r *RequestRecorder) run() {
	defer close(r.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	clean := time.NewTicker(time.Minute)
	defer clean.Stop()
	batch := make([]requestSample, 0, requestBatch)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := r.store.saveRequests(ctx, batch); err != nil {
			r.dropped.Add(uint64(len(batch)))
		}
		batch = batch[:0]
	}
	report := func() {
		if n := r.dropped.Swap(0); n != 0 {
			slog.Warn("Hosting could not record some request timings", "count", n)
		}
	}
	defer report()
	add := func(x requestSample) {
		batch = append(batch, x)
		if len(batch) == requestBatch {
			flush()
		}
	}
	for {
		select {
		case sample := <-r.queue:
			add(sample)
		case <-tick.C:
			flush()
		case <-clean.C:
			report()
			r.store.expireRequests()
		case <-r.stop:
			for range len(r.queue) {
				add(<-r.queue)
			}
			flush()
			return
		}
	}
}

func (s *Store) expireRequests() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// System maintenance only. Bound the sweep even on a shared gateway.
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM hosting_request_minutes WHERE ctid IN (
 SELECT ctid FROM hosting_request_minutes WHERE minute<now()-interval '2 hours'
 ORDER BY minute LIMIT 32768)`)
}

func (s *Store) saveRequests(ctx context.Context, batch []requestSample) error {
	data, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	var failures []occurrence
	err = s.DB.SelectContext(ctx, &failures, `WITH scoped AS MATERIALIZED (
 SELECT x.*
 FROM jsonb_to_recordset($1::jsonb) AS x(tenant text,placement uuid,started timestamptz,duration bigint,failure text)
 JOIN hosting_placements h ON h.tenant_id=x.tenant AND h.placement_id=x.placement AND h.placed_at<=x.started
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=h.tenant_id
 JOIN sandbox_apps a ON a.tenant_id=h.tenant_id AND a.sandbox_id=s.id AND a.incarnation=h.incarnation AND a.label LIKE 'app-%'
 WHERE x.started>=now()-interval '2 hours'
 FOR KEY SHARE OF h
 ), stored AS (
 INSERT INTO hosting_request_minutes(tenant_id,placement_id,minute,response_us,failed_requests)
 SELECT tenant,placement,date_trunc('minute',started,'UTC'),array_agg(duration),count(*) FILTER (WHERE failure<>'')
 FROM scoped GROUP BY 1,2,3
 )
 SELECT tenant,placement::text,failure AS signature,max(started+duration*interval '1 microsecond') AS seen
 FROM scoped WHERE $2 AND failure<>'' GROUP BY 1,2,3`, string(data), s.IssueTracer != nil)
	if err == nil {
		s.recordOccurrences(ctx, failures)
	}
	return err
}

// Use the complete environment, including placements beyond the component
// page. Ownership and incarnation must still match at read time.
const appScope = ` FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation AND ` + ownedMachine + `
 JOIN sandbox_apps a ON ` + originApp

type Traffic struct {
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
	var rows []struct {
		Minute           time.Time
		Requests, Failed int64
		Median           float64
	}
	err := sqlx.SelectContext(ctx, q, &rows, `WITH batches AS MATERIALIZED (
 SELECT x.minute,x.response_us,x.failed_requests`+appScope+`
 JOIN hosting_request_minutes x ON x.tenant_id=h.tenant_id AND x.placement_id=h.placement_id
 WHERE h.tenant_id=$1 AND h.project_id=$2 AND h.environment_id=$3 AND a.label LIKE 'app-%'
  AND x.minute>=date_trunc('minute',h.placed_at,'UTC') AND x.minute>=$4 AND x.minute<$5
 )
 SELECT minute,sum(cardinality(response_us)) AS requests,sum(failed_requests) AS failed,
 (SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY duration) FROM batches b
   CROSS JOIN LATERAL unnest(b.response_us) AS t(duration)) AS median
 FROM batches GROUP BY minute`, tenant, env.Project.ID, env.ID, start, end)
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := &Traffic{WindowStart: start, WindowEnd: end, Minutes: make([]Minute, 60), P50ResponseMS: rows[0].Median / 1000}
	for i := range out.Minutes {
		out.Minutes[i].Start = start.Add(time.Duration(i) * time.Minute)
	}
	var requests, failed int64
	for _, r := range rows {
		m := &out.Minutes[int(r.Minute.Sub(start)/time.Minute)]
		m.Requests = &r.Requests
		m.FailedRequests = &r.Failed
		requests += r.Requests
		failed += r.Failed
	}
	out.FailureFraction = float64(failed) / float64(requests)
	return out
}
