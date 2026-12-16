package usage

import (
	"cmp"
	"context"
	"database/sql"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type Query struct {
	ProjectID, EnvironmentID, ComponentID, Month string
}

type Report struct {
	Month           string
	StartedAt, AsOf *time.Time
	Closed          bool
	Pricing         *pricing.Pin
	Gaps            []string
	Projects        []string
	Months          []string
	Scopes          []Scope
	Rows            []Row
}

type Scope struct{ ProjectID, EnvironmentID, ComponentID, Kind string }

// Row is an authorized service aggregate. UsageMonth differs from the
// requested posting month on corrections. A nil estimate is never a zero.
type Row struct {
	ProjectID, EnvironmentID, ComponentID, Kind            string
	Metric, Dimension, Unit, Quantity, Quality, UsageMonth string
	EstimateMicros                                         *string
	Pricing                                                *pricing.Pin
}

func (q Query) valid() bool {
	if q.ProjectID == "" && (q.EnvironmentID != "" || q.ComponentID != "") {
		return false
	}
	for _, s := range []string{q.ProjectID, q.EnvironmentID, q.ComponentID} {
		if len(s) > 255 || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

type fact struct {
	owner
	Metric, Dimension, Quantity, Quality, Month string
	Start, End                                  time.Time
	Active, Current                             bool
}

func (f fact) scope() Scope { return Scope{f.Project, f.Environment, f.Component, f.Kind} }

func (s Scope) matches(q Query) bool {
	return (q.ProjectID == "" || s.ProjectID == q.ProjectID) &&
		(q.EnvironmentID == "" || s.EnvironmentID == q.EnvironmentID) &&
		(q.ComponentID == "" || s.ComponentID == q.ComponentID)
}

func scopeOrder(a, b Scope) int {
	return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.EnvironmentID, b.EnvironmentID),
		cmp.Compare(a.ComponentID, b.ComponentID), cmp.Compare(a.Kind, b.Kind))
}

// Read uses a single snapshot across the selected projects. Filters and
// totals are derived only after the existing machine permission check. The
// caller supplies the verified request tenant, never an ID from a URL.
func (l *Ledger) Read(ctx context.Context, tenant string, q Query) (Report, error) {
	return l.read(ctx, tenant, q, time.Time{})
}

func (l *Ledger) read(ctx context.Context, tenant string, q Query, clock time.Time) (Report, error) {
	if !l.enabled(tenant) {
		return Report{}, projects.ErrNotFound
	}
	access := projects.Access(ctx, tenant)
	if !access.Read || l.canAccess == nil {
		return Report{}, projects.ErrForbidden
	}
	if !q.valid() {
		return Report{}, projects.ErrInvalid
	}
	tx, err := l.db.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return Report{}, err
	}
	defer tx.Rollback()
	if clock.IsZero() {
		if err = tx.GetContext(ctx, &clock, "SELECT transaction_timestamp()"); err != nil {
			return Report{}, err
		}
	}
	current := monthStart(clock)
	month := current
	if q.Month != "" {
		month, err = time.Parse(monthLayout, q.Month)
		if err != nil || month.After(current) || month.Year() < 1 {
			return Report{}, projects.ErrInvalid
		}
	}
	result := Report{Month: month.Format(monthLayout), Projects: []string{}, Months: []string{}, Rows: []Row{}, Scopes: []Scope{},
		Gaps: []string{"database_unavailable", "storage_unavailable", "domain_unavailable", "public_http_unavailable", "preview_unavailable", "network_unavailable"}}
	var envs []struct{ Project, Environment string }
	err = tx.SelectContext(ctx, &envs, `SELECT p.id AS project,e.id AS environment FROM hosting_projects p
		JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.id AND e.kind='production'
		WHERE p.tenant_id=$1 AND ($2='' OR p.id=$2) ORDER BY p.id,e.id LIMIT 100`, tenant, q.ProjectID)
	if err != nil {
		return Report{}, err
	}
	if q.ProjectID != "" && len(envs) == 0 {
		return Report{}, projects.ErrNotFound
	}
	scopes := map[Scope]bool{}
	for _, env := range envs {
		result.Projects = append(result.Projects, env.Project)
		scopes[Scope{ProjectID: env.Project, EnvironmentID: env.Environment}] = true
	}
	books, err := l.reportMonths(ctx, tx, tenant, current, &result)
	if err != nil {
		return Report{}, err
	}
	var facts []fact
	if !month.Before(current.AddDate(0, -12, 0)) {
		err = tx.SelectContext(ctx, &facts, reportSQL, tenant, month.Format(time.DateOnly), q.ProjectID, month, month.AddDate(0, 1, 0), month.Equal(current))
		if err != nil {
			return Report{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Report{}, err
	}

	// CanAccessMachine may do a database read of its own. Return the snapshot
	// connection first, including on a single-connection gateway. A missing
	// or replaced guest has lost its private marker, so only a verified
	// Production administrator may read a retained historical aggregate.
	allowed := make(map[string]bool)
	visible := func(id string) bool {
		if ok, seen := allowed[id]; seen {
			return ok
		}
		ok := l.canAccess(ctx, tenant, id)
		allowed[id] = ok
		return ok
	}
	authorized := facts[:0]
	// A placed sandbox can become an app without changing component ID.
	// Use the latest authorized classification for that service, including
	// when its observations span several pool generations.
	type service struct{ project, env, component string }
	kinds := make(map[service]fact)
	for _, f := range facts {
		if (!f.Current && !access.Production) || !visible(f.Origin) || !visible(f.Machine) {
			continue
		}
		key := service{f.Project, f.Environment, f.Component}
		last := kinds[key]
		if f.Metric == "scope" || (last.Metric != "scope" && (f.End.After(last.End) ||
			f.End.Equal(last.End) && f.Kind < last.Kind)) {
			kinds[key] = f
		}
		authorized = append(authorized, f)
	}
	for i, f := range authorized {
		authorized[i].Kind = kinds[service{f.Project, f.Environment, f.Component}].Kind
		scopes[authorized[i].scope()] = true
		// A placement or build observer can have evidence from before the
		// first sweep. Its timestamp is private until its owner is visible.
		if result.StartedAt != nil && f.Metric != "scope" && f.scope().matches(q) &&
			(f.Month == "" || f.Month == result.Month) && f.Start.Before(*result.StartedAt) {
			start := later(month, f.Start.UTC())
			result.StartedAt = &start
		}
	}
	if err = ctx.Err(); err != nil {
		return Report{}, err
	}
	found := q.EnvironmentID == "" && q.ComponentID == ""
	for scope := range scopes {
		result.Scopes = append(result.Scopes, scope)
		found = found || scope.matches(q)
	}
	if !found {
		return Report{}, projects.ErrNotFound
	}
	slices.SortFunc(result.Scopes, scopeOrder)
	result.aggregate(authorized, q, books)
	slices.Sort(result.Gaps)
	result.Gaps = slices.Compact(result.Gaps)
	return result, nil
}

func (l *Ledger) reportMonths(ctx context.Context, tx *sqlx.Tx, tenant string, current time.Time, r *Report) (map[string]*pricing.Book, error) {
	var periods []struct {
		Month            string
		Started, Through time.Time
		Closed, Closing  bool
		Version          int64
		SHA              string
		Gaps             pq.StringArray
	}
	err := tx.SelectContext(ctx, &periods, `SELECT to_char(month,'YYYY-MM') AS month,started_at AS started,through,
		closed_at IS NOT NULL AS closed,closing_cursor IS NOT NULL AS closing,
		COALESCE(price_version,0) AS version,COALESCE(price_sha256,'') AS sha,gaps
		FROM hosting_usage_periods WHERE tenant_id=$1 AND month BETWEEN $2 AND $3 ORDER BY month DESC LIMIT 13`,
		tenant, current.AddDate(0, -12, 0).Format(time.DateOnly), current.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	books := map[string]*pricing.Book{}
	nowBook := l.prices.ForMonth(current)
	for _, p := range periods {
		if nowBook != nil {
			if p.Closed && p.Version > 0 {
				m, _ := time.Parse(monthLayout, p.Month)
				books[p.Month] = l.prices.Pinned(m, pricing.Pin{Version: p.Version, SHA256: p.SHA})
			} else if !p.Closed && p.Month == current.Format(monthLayout) {
				books[p.Month] = nowBook
			}
		}
		// A synthetic period pins a late correction. It does not establish
		// coverage or a visible month of history for any project.
		if slices.Contains(p.Gaps, "unobserved") {
			continue
		}
		r.Months = append(r.Months, p.Month)
		if p.Month == r.Month {
			start, through := p.Started.UTC(), p.Through.UTC()
			r.StartedAt, r.AsOf, r.Closed = &start, &through, p.Closed
			r.Gaps = append(r.Gaps, p.Gaps...)
			if p.Closing {
				r.Gaps = append(r.Gaps, "catching_up")
			}
			if book := books[p.Month]; book != nil {
				pin := book.Pin()
				r.Pricing = &pin
			}
		}
	}
	if r.AsOf == nil {
		r.Gaps = append(r.Gaps, "unobserved")
	}
	if r.Pricing == nil {
		r.Gaps = append(r.Gaps, "prices_unavailable")
	}
	return books, nil
}

// Do not expose a global sequence or return names, raw owner aliases, source
// keys, commands or stored terms. The final join excludes deleted projects
// even if someone later creates another project with the same slug.
const reportSQL = liveMembers + `, facts AS (
 SELECT project_id,environment_id,component_id,placement_id::text,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
   metric,dimension,quantity::text AS quantity,quality,to_char(usage_month,'YYYY-MM') AS month,slice_start AS start,slice_end AS "end",active
 FROM hosting_usage_entries WHERE tenant_id=$1 AND posted_month=$2 AND ($3='' OR project_id=$3)
 UNION ALL
 SELECT project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
   'scope','','','','',$4,$4,false FROM members WHERE role='origin' AND $6 AND ($3='' OR project_id=$3)
 UNION ALL
 SELECT b.project_id,b.environment_id,b.component_id,b.placement_id::text,b.kind,b.origin_id,b.origin_incarnation,
   b.sandbox_id,b.incarnation,'copy_observation','','','','',b.valid_from,b.verified_through,
   EXISTS (SELECT 1 FROM hosting_usage_allocations a
     WHERE a.tenant_id=$1 AND a.meter_tenant_id=b.meter_tenant_id AND a.sandbox_id=b.sandbox_id
       AND a.incarnation=b.incarnation AND a.basis='sandbox' AND a.period_start<=b.verified_through
       AND a.verified_through>=b.verified_through AND (a.period_end IS NULL OR a.period_end>b.verified_through))
 FROM hosting_usage_bindings b JOIN hosting_usage_periods p ON p.tenant_id=$1 AND p.month=$2
 WHERE b.tenant_id=$1 AND $6 AND ($3='' OR b.project_id=$3) AND b.valid_until IS NULL
   AND b.verified_through BETWEEN $4 AND p.through
 UNION ALL
 SELECT project_id,environment_id,component_id,placement_id::text,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
   'build_incomplete','','','','',started_at,started_at,false
 FROM hosting_usage_builds WHERE tenant_id=$1 AND ($3='' OR project_id=$3) AND started_at>=$4 AND started_at<$5
   AND (outcome='incomplete' OR (ended_at IS NOT NULL AND NOT verified_end))
 UNION ALL
 SELECT project_id,environment_id,component_id,placement_id::text,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
   'membership_gap','','','','',valid_from,verified_through,false
 FROM hosting_usage_bindings WHERE tenant_id=$1 AND ($3='' OR project_id=$3) AND uncertain
   AND valid_from<$5 AND verified_through>=$4
)
SELECT f.*,o.id IS NOT NULL AND s.id IS NOT NULL AS current FROM facts f
 JOIN hosting_projects p ON p.id=f.project_id AND p.tenant_id=$1
 LEFT JOIN sandbox_instances o ON o.id=f.origin_id AND o.workspace_incarnation=f.origin_incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1 AND o.destroyed_at IS NULL
 LEFT JOIN sandbox_instances s ON s.id=f.sandbox_id AND s.workspace_incarnation=f.incarnation
   AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.destroyed_at IS NULL`

var units = map[string]string{
	"compute": "copy_second", "compute.cpu": "millicpu_second", "compute.memory": "mib_second", "compute.sandbox_charge": "micros",
	"copies.current": "count", "copies.peak": "count", "build": "millisecond",
	"network.rx": "byte", "network.tx": "byte", "network.coverage": "millisecond",
}

type rowKey struct {
	Scope
	metric, dim, month string
}

type subtotal struct {
	quantity big.Int
	quality  string
}

type edge struct {
	at    time.Time
	delta int
}

func peak(edges []edge) int {
	slices.SortFunc(edges, func(a, b edge) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.delta, b.delta)) })
	running, highest := 0, 0
	for _, e := range edges {
		running += e.delta
		highest = max(highest, running)
	}
	return highest
}

func (r *Report) aggregate(facts []fact, q Query, books map[string]*pricing.Book) {
	totals := map[rowKey]*subtotal{}
	edges := map[Scope][]edge{}
	running := map[Scope]int{}
	stale := map[Scope]bool{}
	selected := func(f fact, code string) {
		if f.scope().matches(q) {
			r.Gaps = append(r.Gaps, code)
		}
	}
	for _, f := range facts {
		switch f.Metric {
		case "scope":
			continue
		case "copy_observation":
			// Pages may finish at different instants. Use the allocation
			// verified for each guest on its page, including a measured
			// sleeping guest, without guessing through an outage.
			s := f.scope()
			if r.AsOf == nil || r.AsOf.Sub(f.End) > maxSilence {
				stale[s] = true
				selected(f, "copies_stale")
				continue
			}
			if _, ok := edges[s]; !ok {
				edges[s] = nil
			}
			if f.Active {
				running[s]++
			}
			continue
		case "build_incomplete", "membership_gap":
			selected(f, f.Metric)
			continue
		case "network.rx", "network.tx", "network.coverage":
			if f.scope().matches(q) {
				r.Gaps = slices.DeleteFunc(r.Gaps, func(s string) bool { return s == "network_unavailable" })
				selected(f, "network_partial")
			}
		case "compute.sandbox_charge":
			if books[f.Month] == nil || r.Pricing == nil {
				continue
			}
			if f.Quality == "unavailable" {
				selected(f, "sandbox_terms_unavailable")
				continue
			}
		case "compute":
			if f.Dimension == "unknown" {
				selected(f, "shape_unavailable")
			}
			if f.Month == r.Month && f.End.After(f.Start) {
				s := f.scope()
				edges[s] = append(edges[s], edge{f.Start, 1}, edge{f.End, -1})
			}
		}
		if units[f.Metric] == "" {
			continue
		}
		k := rowKey{f.scope(), f.Metric, f.Dimension, f.Month}
		t := totals[k]
		if t == nil {
			t = &subtotal{quality: "measured"}
			totals[k] = t
		}
		x, ok := new(big.Int).SetString(f.Quantity, 10)
		if !ok {
			selected(f, "reading_unavailable")
			continue
		}
		t.quantity.Add(&t.quantity, x)
		if f.Quality == "partial" || f.Quality == "estimated" && t.quality == "measured" {
			t.quality = f.Quality
		}
	}
	for s, e := range edges {
		for metric, v := range map[string]int{"copies.current": running[s], "copies.peak": max(peak(e), running[s])} {
			if metric == "copies.current" && (r.Closed || stale[s]) {
				continue
			}
			totals[rowKey{s, metric, "", r.Month}] = &subtotal{quantity: *big.NewInt(int64(v)), quality: "measured"}
		}
	}
	for k, t := range totals {
		row := Row{ProjectID: k.ProjectID, EnvironmentID: k.EnvironmentID, ComponentID: k.ComponentID, Kind: k.Kind,
			Metric: k.metric, Dimension: k.dim, Unit: units[k.metric], UsageMonth: k.month, Quantity: t.quantity.String(), Quality: t.quality}
		if b := books[k.month]; b != nil && r.Pricing != nil {
			pin := b.Pin()
			row.Pricing = &pin
		} else if k.Scope.matches(q) && k.month != r.Month {
			r.Gaps = append(r.Gaps, "correction_prices_unavailable")
		}
		r.Rows = append(r.Rows, row)
	}
	slices.SortFunc(r.Rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.EnvironmentID, b.EnvironmentID),
			cmp.Compare(a.ComponentID, b.ComponentID), cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Dimension, b.Dimension),
			cmp.Compare(a.UsageMonth, b.UsageMonth), cmp.Compare(a.Kind, b.Kind))
	})
	// Round before applying the display filters. A service's subtotal must
	// agree on the home grid, the project view and its own detail view.
	valueRows(r.Rows, books)
	r.Rows = slices.DeleteFunc(r.Rows, func(row Row) bool {
		return !(Scope{row.ProjectID, row.EnvironmentID, row.ComponentID, row.Kind}).matches(q)
	})
}

func shape(dimension string) *pricing.Selector {
	parts := strings.Split(dimension, "-")
	if len(parts) != 3 || parts[0] != "custom" {
		return nil
	}
	cpu, err1 := strconv.ParseInt(parts[1], 10, 64)
	mem, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || cpu <= 0 || mem <= 0 {
		return nil
	}
	return &pricing.Selector{Class: "linux-cpu", CPUMillis: cpu, MemoryMiB: mem}
}
