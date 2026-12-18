package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// Never read the shell environment, commands or credentials into the
// collector. Only the durable billing_terms column can prove an opening rate.
func captureOpen(ctx context.Context, tx *sqlx.Tx, tenant string, at time.Time, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var rows []struct {
		ID, Inc, Meter, Backend string
		Start                   time.Time
		End                     sql.NullTime
		Resources, Terms        []byte
	}
	err := tx.SelectContext(ctx, &rows, `SELECT id,workspace_incarnation AS inc,tenant_id AS meter,backend,
 billing_started_at AS start,billing_ended_at AS "end",billing_terms AS terms,
 jsonb_build_object('machine_class',config->'machine_class','cpu_limit',config->'cpu_limit',
   'memory_mb',config->'memory_mb','disk_mb',config->'disk_mb','metered',config->'metered') AS resources
 FROM sandbox_instances WHERE COALESCE(NULLIF(instance_id,''),tenant_id)=$1 AND id=ANY($2::text[])
 AND billing_started_at IS NOT NULL AND billing_started_at <= $3 AND destroyed_at IS NULL`, tenant, pq.Array(ids), at)
	if err != nil {
		return err
	}
	proofs := make([]sandbox.AllocationProof, 0, len(rows))
	for _, r := range rows {
		p := sandbox.AllocationProof{InstanceID: tenant, MeterTenantID: r.Meter, SandboxID: r.ID,
			Incarnation: r.Inc, Start: r.Start, End: r.End.Time}
		var cfg sandbox.InstanceConfig
		if json.Unmarshal(r.Resources, &cfg) == nil {
			p.Resources = sandbox.ObservedResources(cfg, r.Backend, r.Terms)
		}
		proofs = append(proofs, p)
	}
	return saveProofs(ctx, tx, tenant, at, proofs)
}

func milliCPU(cpu float64) int64 {
	m := math.Round(cpu * 1000)
	if m <= 0 || m >= math.MaxInt64 || m/1000 != cpu {
		return 0
	}
	return int64(m)
}

// Do not store unplaced usage. A close can arrive after the placement, the
// sandbox or the project has been deleted. Match the retained proof, never
// the new occupant of a recycled sandbox ID.
func saveProofs(ctx context.Context, tx *sqlx.Tx, tenant string, at time.Time, proofs []sandbox.AllocationProof) error {
	type proof struct {
		Meter, Machine, Inc, Class string
		CPU, Memory, Disk          int64
		Start                      time.Time
		End                        *time.Time
		Rate                       string
	}
	type key struct {
		Meter, Machine string
		Start          int64
	}
	seen := make(map[key]bool, len(proofs))
	pending := make([]proof, 0, len(proofs))
	for _, v := range proofs {
		if v.InstanceID != tenant || v.Start.IsZero() || v.Start.After(at) ||
			(!v.End.IsZero() && (!v.End.After(v.Start) || v.End.Before(monthStart(at).AddDate(0, -12, 0)))) {
			continue
		}
		k := key{v.MeterTenantID, v.SandboxID, v.Start.UnixMicro()}
		if seen[k] {
			continue
		}
		seen[k] = true
		r := v.Resources
		p := proof{Meter: v.MeterTenantID, Machine: v.SandboxID, Inc: v.Incarnation,
			CPU: milliCPU(r.CPU), Memory: max(0, r.MemoryMiB), Disk: max(0, r.DiskMiB), Start: v.Start, Rate: r.HourlyUSD}
		if r.Class == sandbox.LinuxCPUClass {
			p.Class = r.Class
		}
		if _, ok := amount(p.Rate); !ok {
			p.Rate = ""
		}
		if !v.End.IsZero() {
			p.End = &v.End
		}
		pending = append(pending, p)
	}
	if len(pending) == 0 {
		return nil
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hosting_usage_allocations AS a(tenant_id,meter_tenant_id,
 sandbox_id,incarnation,period_start,period_end,machine_class,cpu_millis,memory_mib,disk_mib,
 hourly_usd,observed_at,verified_through,next_check)
 SELECT $1,p."Meter",p."Machine",p."Inc",p."Start",p."End",p."Class",NULLIF(p."CPU",0),
 NULLIF(p."Memory",0),p."Disk",NULLIF(p."Rate",'')::numeric,$2,LEAST($2,p."End"),$2
 FROM jsonb_to_recordset($3::jsonb) p("Meter" text,"Machine" text,"Inc" text,"Class" text,
 "CPU" bigint,"Memory" bigint,"Disk" bigint,"Start" timestamptz,"End" timestamptz,"Rate" text)
 WHERE EXISTS (SELECT 1 FROM hosting_usage_bindings b WHERE b.tenant_id=$1 AND b.sandbox_id=p."Machine"
   AND b.incarnation=p."Inc" AND b.meter_tenant_id=p."Meter" AND (p."End" IS NULL OR b.valid_from<p."End")
   AND (b.valid_until IS NULL OR b.valid_until>p."Start"))
 ORDER BY p."Machine",p."Start"
 ON CONFLICT (tenant_id,meter_tenant_id,sandbox_id,period_start) DO UPDATE SET
   period_end=COALESCE(a.period_end,EXCLUDED.period_end),
   hourly_usd=COALESCE(a.hourly_usd,EXCLUDED.hourly_usd),
   verified_through=GREATEST(a.verified_through,EXCLUDED.verified_through),
   next_check=LEAST(a.next_check,EXCLUDED.next_check)
 WHERE a.incarnation=EXCLUDED.incarnation AND a.settled_at IS NULL AND a.basis='sandbox'`, tenant, at, raw)
	return err
}

type allocation struct {
	ID, Meter, Machine, Inc, Class string
	CPU, Memory                    int64
	Start, Through                 time.Time
	End                            sql.NullTime
	Record, Duration               int64
	Gross, Hourly                  string
}

// Take both sides of settlement in the same repeatable-read transaction.
// The exact decimal supplement is the meter's own numerator. The original
// USD field is the fallback for records that predate that supplement.
const allocationsSQL = `SELECT a.allocation_id::text AS id,a.meter_tenant_id AS meter,a.sandbox_id AS machine,
 a.incarnation AS inc,a.machine_class AS class,COALESCE(a.cpu_millis,0) AS cpu,COALESCE(a.memory_mib,0) AS memory,
 a.period_start AS start,a.verified_through AS through,COALESCE(u.period_end,a.period_end) AS "end",
 COALESCE(u.id,a.usage_record_id,0) AS record,COALESCE(u.duration_seconds,a.duration_seconds,0) AS duration,
 COALESCE(u.pricing->'hourly_usd_times_seconds'->>'gross',(u.cost_total_usd::numeric*3600)::text,
    a.gross_x3600::text,'') AS gross,COALESCE(a.hourly_usd::text,'') AS hourly
 FROM hosting_usage_allocations a LEFT JOIN sandbox_usage_records u
 ON u.tenant_id=a.meter_tenant_id AND u.sandbox_id=a.sandbox_id AND u.period_start=a.period_start
   AND (a.usage_record_id IS NULL OR a.usage_record_id=u.id) AND u.period_end>a.period_start AND u.duration_seconds>0
 WHERE a.tenant_id=$1 AND a.basis='sandbox' `

func (a allocation) dimension() string {
	if a.Class != sandbox.LinuxCPUClass || a.CPU <= 0 || a.Memory <= 0 {
		return "unknown"
	}
	for _, profile := range sandbox.ManagedMachineProfiles {
		if milliCPU(profile.CPU) == a.CPU && profile.MemoryMB == a.Memory {
			return profile.ID
		}
	}
	return fmt.Sprintf("custom-%d-%d", a.CPU, a.Memory)
}

func (a allocation) seconds(at time.Time) int64 {
	n := startedSeconds(a.Start, at)
	if a.Record != 0 {
		if !at.Before(a.End.Time) {
			return a.Duration
		}
		return min(n, a.Duration)
	}
	return n
}

// These values normally originate in the meter. Reject malformed legacy
// supplements, including extreme exponents, before decimal arithmetic.
func amount(raw string) (decimal.Decimal, bool) {
	if len(raw) == 0 || len(raw) > 160 {
		return decimal.Zero, false
	}
	v, err := decimal.NewFromString(raw)
	return v, err == nil && !v.IsNegative() && v.Exponent() >= -120 && v.Exponent() <= 120
}

// Round cumulative micros once at each boundary. Adjacent pieces telescope
// to exactly the settled record, including old discounted and waived runs.
func (a allocation) micros(seconds int64) (int64, bool) {
	raw, divisor := a.Hourly, decimal.NewFromInt(3600)
	if a.Record != 0 {
		if a.Duration <= 0 {
			return 0, false
		}
		raw = a.Gross
		divisor = divisor.Mul(decimal.NewFromInt(a.Duration))
	}
	v, ok := amount(raw)
	if !ok {
		return 0, false
	}
	v = v.Shift(6).Mul(decimal.NewFromInt(seconds)).DivRound(divisor, 0)
	if v.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, false
	}
	return v.IntPart(), true
}

func (a allocation) measure(p *postings, bindings []binding, at, retained time.Time) {
	source := "a:" + a.ID
	p.sources = append(p.sources, source)
	end := earlier(a.Through, at)
	if a.End.Valid {
		end = earlier(at, a.End.Time)
	}
	dim := a.dimension()
	for _, b := range bindings {
		if b.Inc != a.Inc || b.Meter != a.Meter || b.Machine != a.Machine {
			continue
		}
		left := later(later(a.Start, b.From), retained)
		right := earlier(end, b.Through)
		splitMonths(left, right, func(month, from, until time.Time) {
			before, after := a.seconds(from), a.seconds(until)
			seconds := after - before
			row := entry{owner: b.owner, Source: source, Binding: b.ID, Month: month.Format(time.DateOnly),
				Dimension: dim, Quality: "measured", Start: from, End: until,
				Active: b.Open && !a.End.Valid && until.Equal(at)}
			if b.Uncertain || dim == "unknown" || (!a.End.Valid && a.Through.Before(at) && b.Open) {
				row.Quality = "partial"
			}
			p.add(row, "compute", seconds)
			addDimension := func(metric string, amount int64) {
				if amount > 0 {
					e := row
					e.Metric = metric
					e.Quantity = new(big.Int).Mul(big.NewInt(amount), big.NewInt(seconds)).String()
					p.rows = append(p.rows, e)
				}
			}
			addDimension("compute.cpu", a.CPU)
			addDimension("compute.memory", a.Memory)
			x, ok1 := a.micros(before)
			y, ok2 := a.micros(after)
			if !ok1 || !ok2 {
				row.Quality = "unavailable"
				p.add(row, "compute.sandbox_charge", 0)
			} else {
				if a.Record == 0 && row.Quality == "measured" {
					row.Quality = "estimated"
				}
				p.add(row, "compute.sandbox_charge", y-x)
			}
		})
	}
}

func allocationBindings(ctx context.Context, tx *sqlx.Tx, tenant string, machines []string, retained time.Time) (map[string][]binding, error) {
	result := make(map[string][]binding)
	if len(machines) == 0 {
		return result, nil
	}
	var rows []binding
	if err := tx.SelectContext(ctx, &rows, bindingSelect+`AND sandbox_id=ANY($2::text[]) AND (valid_until IS NULL OR valid_until>$3)
		ORDER BY sandbox_id,valid_from`, tenant, pq.Array(machines), retained); err != nil {
		return nil, err
	}
	for _, b := range rows {
		result[b.Machine] = append(result[b.Machine], b)
	}
	return result, nil
}

func (l *Ledger) processAllocations(ctx context.Context, tx *sqlx.Tx, tenant string, at, retained time.Time, p *postings) (bool, error) {
	var rows []allocation
	err := tx.SelectContext(ctx, &rows, allocationsSQL+`AND a.next_check<=$2
		ORDER BY a.next_check,a.allocation_id LIMIT $3`, tenant, at, pageSize+1)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	more := len(rows) > pageSize
	rows = rows[:min(pageSize, len(rows))]
	machines := make([]string, 0, len(rows))
	for _, a := range rows {
		machines = append(machines, a.Machine)
	}
	bindings, err := allocationBindings(ctx, tx, tenant, machines, retained)
	if err != nil {
		return false, err
	}
	var pending, observed []string
	for _, a := range rows {
		if a.dimension() == "unknown" {
			l.invalidShapes.Add(1)
		}
		a.measure(p, bindings[a.Machine], at, retained)
		observed = append(observed, a.ID)
		if a.Record == 0 {
			pending = append(pending, a.ID)
			continue
		}
		total, ok := a.micros(a.Duration)
		if !ok {
			// The physical duration is still known. Do not invent a charge
			// or block unrelated tenants and observations on its repair.
			l.invalidCharges.Add(1)
			pending = append(pending, a.ID)
			continue
		}
		_, err = tx.ExecContext(ctx, `UPDATE hosting_usage_allocations SET period_end=$3,duration_seconds=$4,
			usage_record_id=$5,sandbox_charge_micros=$6,gross_x3600=$7,settled_at=COALESCE(settled_at,$8),
			verified_through=$3,next_check=$8::timestamptz+CASE WHEN $3::timestamptz<$8::timestamptz-interval '48 hours'
				THEN interval '24 hours' ELSE interval '1 hour' END
			WHERE tenant_id=$1 AND allocation_id=$2`, tenant, a.ID, a.End.Time, a.Duration, a.Record, total, a.Gross, at)
		if err != nil {
			return false, err
		}
	}
	if len(pending) > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE hosting_usage_allocations SET next_check=$3::timestamptz+interval '1 minute'
			WHERE tenant_id=$1 AND allocation_id=ANY($2::uuid[])`, tenant, pq.Array(pending), at)
	}
	if err != nil {
		return false, err
	}
	var backlog bool
	err = optionalInput(ctx, tx, &l.networkUnavailable, func() error {
		var err error
		backlog, err = processNetwork(ctx, tx, tenant, at, observed)
		return err
	})
	return more || backlog, err
}
