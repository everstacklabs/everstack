package scopes

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

// Point is one 15 minute bucket.
type Point struct {
	Bucket time.Time `json:"bucket" db:"bucket"`
	Value  float64   `json:"value" db:"value"`
}

// Series is one metric of one resource in the scope.
type Series struct {
	Kind       string  `json:"kind"`
	ResourceID string  `json:"resource_id"`
	Metric     string  `json:"metric"`
	Points     []Point `json:"points"`
}

// ReleaseMark is the time a release went live, while its app was a member.
type ReleaseMark struct {
	Kind       string    `json:"kind" db:"kind"`
	ResourceID string    `json:"resource_id" db:"resource_id"`
	ReleaseID  string    `json:"release_id" db:"release_id"`
	At         time.Time `json:"at" db:"at"`
}

// MachineNumbers is the latest sample of one visible machine in the window.
type MachineNumbers struct {
	Kind        string    `json:"kind" db:"-"`
	ResourceID  string    `json:"resource_id" db:"-"`
	SandboxID   string    `json:"sandbox_id" db:"sandbox_id"`
	CPUPercent  float64   `json:"cpu_percent" db:"cpu_percent"`
	MemoryUsage int64     `json:"memory_usage" db:"memory_usage"`
	MemoryLimit int64     `json:"memory_limit" db:"memory_limit"`
	At          time.Time `json:"at" db:"collected_at"`
}

type Metrics struct {
	Series   []Series         `json:"series"`
	Releases []ReleaseMark    `json:"releases"`
	Machines []MachineNumbers `json:"machines"`
	// Truncated is true when the series row cap cut the series: the last
	// series, and every series after it in (kind, resource, metric) order,
	// is partial or missing.
	Truncated bool `json:"truncated"`
}

// seriesRowLimit caps the series rows of one read.
var seriesRowLimit = 20000

// seriesSQL reads the series of each member resource, only for buckets
// that overlap one of that resource's own member intervals. The series is
// keyed by resource, so without the clip a resource moved from A to B would
// show A's requests under B. $1 tenant, $2..$5 parallel member arrays
// (kind, resource, from, until), $6 from, $7 to, $8 the row limit; one row
// past seriesRowLimit tells a cut series from a full one.
const seriesSQL = `SELECT s.kind,s.resource_id,s.metric,s.bucket,s.value FROM hosting_resource_series s
 WHERE s.tenant_id=$1 AND s.bucket>=$6::timestamptz-interval '15 minutes' AND s.bucket<$7
 AND EXISTS (SELECT 1 FROM unnest($2::text[],$3::text[],$4::timestamptz[],$5::timestamptz[]) m(kind,resource_id,from_ts,until_ts)
  WHERE m.kind=s.kind AND m.resource_id=s.resource_id AND s.bucket+interval '15 minutes'>m.from_ts AND s.bucket<=m.until_ts)
 ORDER BY 1,2,3,4 LIMIT $8`

// releasesSQL reads releases of member apps and workers that went live
// while the app was a member. The app is matched on its own tenant.
const releasesSQL = `SELECT DISTINCT m.kind,m.resource_id,r.id AS release_id,r.live_at AS at
 FROM unnest($2::text[],$3::text[],$4::timestamptz[],$5::timestamptz[]) m(kind,resource_id,from_ts,until_ts)
 JOIN sandbox_apps a ON a.tenant_id=$1 AND a.sandbox_id=m.resource_id
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.live_at IS NOT NULL
 WHERE m.kind IN ('app','worker') AND r.live_at>=m.from_ts AND r.live_at<=m.until_ts
 ORDER BY 4,3 LIMIT 500`

// machinesSQL reads the latest 2 hour sample of each visible machine
// window. sandbox_metrics_history.tenant_id is the backend tenant, so the
// window's tenants are matched as for log lines.
const machinesSQL = `SELECT DISTINCT ON (h.sandbox_id) h.sandbox_id,h.cpu_percent,h.memory_usage,h.memory_limit,h.collected_at
 FROM sandbox_metrics_history h
 JOIN unnest($1::text[],$2::text[],$3::timestamptz[],$4::timestamptz[]) w(sandbox_id,tenant_id,from_ts,until_ts)
  ON w.sandbox_id=h.sandbox_id AND w.tenant_id=h.tenant_id AND h.collected_at>=w.from_ts AND h.collected_at<=w.until_ts
 ORDER BY h.sandbox_id,h.collected_at DESC`

// Metrics reads the one chart (series and release marks) and the machine
// numbers of a resolved scope. Request and failure counts and release
// times are not hidden for private machines, as on the project overview
// (plan 5.2). Machine numbers come only from visible windows, which the
// caller builds with Windows: restricted machines are already gone unless
// the caller has the private right.
func (s *Service) Metrics(ctx context.Context, tenant string, r Resolved, from, to time.Time, visible Visible) (Metrics, error) {
	out := Metrics{Series: []Series{}, Releases: []ReleaseMark{}, Machines: []MachineNumbers{}}
	if !s.EnabledFor(tenant) {
		return out, ErrNotFound
	}
	var kinds, ids []string
	var froms, untils []time.Time
	for _, m := range r.Members {
		switch m.Kind {
		case "app", "worker":
			if m.SandboxID != m.ResourceID {
				continue // a replica's interval is inside its origin's
			}
		case "function":
		default:
			continue
		}
		kinds, ids = append(kinds, m.Kind), append(ids, m.ResourceID)
		froms, untils = append(froms, m.From), append(untils, m.Until)
	}
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if len(kinds) > 0 {
		var rows []struct {
			Kind       string    `db:"kind"`
			ResourceID string    `db:"resource_id"`
			Metric     string    `db:"metric"`
			Bucket     time.Time `db:"bucket"`
			Value      float64   `db:"value"`
		}
		if err := tx.SelectContext(ctx, &rows, seriesSQL, tenant, pq.Array(kinds), pq.Array(ids),
			pq.Array(froms), pq.Array(untils), from, to, seriesRowLimit+1); err != nil {
			return out, err
		}
		if len(rows) > seriesRowLimit {
			rows, out.Truncated = rows[:seriesRowLimit], true
		}
		for _, row := range rows {
			n := len(out.Series)
			if n == 0 || out.Series[n-1].Kind != row.Kind || out.Series[n-1].ResourceID != row.ResourceID || out.Series[n-1].Metric != row.Metric {
				out.Series = append(out.Series, Series{Kind: row.Kind, ResourceID: row.ResourceID, Metric: row.Metric, Points: []Point{}})
				n++
			}
			out.Series[n-1].Points = append(out.Series[n-1].Points, Point{Bucket: row.Bucket.UTC(), Value: row.Value})
		}
		if err := tx.SelectContext(ctx, &out.Releases, releasesSQL, tenant, pq.Array(kinds), pq.Array(ids),
			pq.Array(froms), pq.Array(untils)); err != nil {
			return out, err
		}
	}
	var wm, wt []string
	var wf, wu []time.Time
	owner := map[string]MachineWindow{}
	for _, w := range visible.Windows {
		for _, t := range w.Tenants {
			wm, wt, wf, wu = append(wm, w.SandboxID), append(wt, t), append(wf, w.From), append(wu, w.To)
		}
		if _, ok := owner[w.SandboxID]; !ok || w.To.After(owner[w.SandboxID].To) {
			owner[w.SandboxID] = w
		}
	}
	if len(wm) > 0 {
		if err := tx.SelectContext(ctx, &out.Machines, machinesSQL, pq.Array(wm), pq.Array(wt), pq.Array(wf), pq.Array(wu)); err != nil {
			return out, err
		}
		for i := range out.Machines {
			w := owner[out.Machines[i].SandboxID]
			out.Machines[i].Kind, out.Machines[i].ResourceID = w.Kind, w.ResourceID
			out.Machines[i].At = out.Machines[i].At.UTC()
		}
	}
	return out, tx.Commit()
}
