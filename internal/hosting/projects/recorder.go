package projects

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

type minuteKey struct {
	Tenant    string    `json:"tenant"`
	Placement string    `json:"placement"`
	Minute    time.Time `json:"minute"`
}

type requestMinute struct {
	minuteKey
	First       time.Time    `json:"started"`
	Requests    int64        `json:"requests"`
	Failed      int64        `json:"failed"`
	Histogram   responseBins `json:"histogram"`
	Partial     bool         `json:"partial"`
	ServerError time.Time    `json:"server_error,omitzero"`
	Timeout     time.Time    `json:"timeout,omitzero"`
}

// A minute costs the same for one request or a million. No request waits
// on I/O. Late responses can touch at most the two-hour retention window.
type RequestRecorder struct {
	store   *Store
	replica string
	mu      sync.Mutex
	minutes map[minuteKey]*requestMinute
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (s *Store) NewRequestRecorder() *RequestRecorder {
	if s == nil || len(s.Instances) == 0 {
		return nil
	}
	r := &RequestRecorder{store: s, replica: uuid.NewString(), minutes: make(map[minuteKey]*requestMinute), stop: make(chan struct{}), done: make(chan struct{})}
	go r.run()
	return r
}

func (r *RequestRecorder) RecordRequest(tenant, placement string, started time.Time, elapsed time.Duration, status int) {
	if r == nil || r.store.For(tenant) == nil || placement == "" || elapsed < 0 {
		return
	}
	now := time.Now()
	if started.Before(now.Add(-2*time.Hour)) || started.After(now) {
		return
	}
	key := minuteKey{tenant, placement, started.UTC().Truncate(time.Minute)}
	bin := responseBin(elapsed)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.minutes == nil {
		return
	}
	m := r.minutes[key]
	if m == nil {
		m = &requestMinute{minuteKey: key, First: started}
		r.minutes[key] = m
	} else if started.Before(m.First) {
		m.First = started
	}
	m.Requests++
	m.Histogram[bin]++
	if status >= 500 && status < 600 {
		m.Failed++
		last := &m.ServerError
		if status == 504 {
			last = &m.Timeout
		}
		if end := started.Add(elapsed); end.After(*last) {
			*last = end
		}
	}
}

func (r *RequestRecorder) Stop() {
	if r == nil {
		return
	}
	r.once.Do(func() { close(r.stop) })
	<-r.done
}

func nextMinute() time.Duration {
	return time.Until(time.Now().Truncate(time.Minute).Add(time.Minute))
}

func (r *RequestRecorder) run() {
	defer close(r.done)
	timer := time.NewTimer(nextMinute())
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			r.flush(false)
			r.store.expireObservations()
			timer.Reset(nextMinute())
		case <-r.stop:
			r.flush(true)
			return
		}
	}
}

func (r *RequestRecorder) flush(final bool) {
	r.mu.Lock()
	ready := r.minutes
	r.minutes = nil
	if !final {
		r.minutes = make(map[minuteKey]*requestMinute)
	}
	r.mu.Unlock()

	const batchSize = 256
	batch := make([]*requestMinute, 0, min(len(ready), batchSize))
	for _, m := range ready {
		batch = append(batch, m)
		if len(batch) == batchSize {
			r.save(batch)
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		r.save(batch)
	}
}

func (r *RequestRecorder) save(batch []*requestMinute) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := json.Marshal(batch)
	var events []occurrence
	if err == nil {
		err = r.store.DB.SelectContext(ctx, &events, saveMinutesSQL, string(data), r.replica, r.store.IssueTracer != nil)
	}
	if err == nil {
		r.store.recordOccurrences(ctx, events)
		return
	}
	// A timed-out commit may have succeeded. Retry only a gap marker, never
	// the counts. Its lifetime and tenant scope match the original minute.
	slog.Warn("Hosting could not flush request minutes", "minutes", len(batch))
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.minutes == nil {
		return
	}
	cutoff := time.Now().Add(-2 * time.Hour)
	for _, m := range batch {
		if m.First.Before(cutoff) {
			continue
		}
		current := r.minutes[m.minuteKey]
		if current == nil {
			current = &requestMinute{minuteKey: m.minuteKey, First: m.First}
			r.minutes[m.minuteKey] = current
		}
		current.Partial = true
	}
}

// Only late completions or a gap marker normally hit ON CONFLICT. Combine
// disjoint batches, never overwrite an earlier portion of the same minute.
const saveMinutesSQL = `WITH scoped AS MATERIALIZED (
 SELECT x.*
 FROM jsonb_to_recordset($1::jsonb) AS x(tenant text,placement uuid,minute timestamptz,started timestamptz,
    requests bigint,failed bigint,histogram jsonb,partial boolean,server_error timestamptz,timeout timestamptz)
 JOIN hosting_placements h ON h.tenant_id=x.tenant AND h.placement_id=x.placement AND h.placed_at<=x.started
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=h.tenant_id
 JOIN sandbox_apps a ON a.tenant_id=h.tenant_id AND a.sandbox_id=s.id AND a.incarnation=h.incarnation AND a.label LIKE 'app-%'
 WHERE x.minute>=now()-interval '2 hours'
 FOR KEY SHARE OF h
 ), stored AS (
 INSERT INTO hosting_request_minutes AS old(tenant_id,placement_id,minute,replica_id,requests,failed_requests,histogram,partial)
 SELECT tenant,placement,minute,$2,requests,failed,histogram,partial FROM scoped
 ON CONFLICT (tenant_id,placement_id,minute,replica_id) DO UPDATE SET
 requests=old.requests+EXCLUDED.requests,
 failed_requests=old.failed_requests+EXCLUDED.failed_requests,
 partial=old.partial OR EXCLUDED.partial,
 histogram=(SELECT COALESCE(jsonb_object_agg(key,n),'{}') FROM (
   SELECT key,sum(value::bigint) AS n FROM (
     SELECT * FROM jsonb_each_text(old.histogram) UNION ALL SELECT * FROM jsonb_each_text(EXCLUDED.histogram)
   ) bins GROUP BY key
 ) combined)
 )
 SELECT tenant,placement::text,signature,max(seen) AS seen
 FROM scoped CROSS JOIN LATERAL (VALUES
 ('Hosting app server error',server_error),('Hosting app gateway timeout',timeout)
 ) event(signature,seen) WHERE $3 AND seen IS NOT NULL GROUP BY 1,2,3`
