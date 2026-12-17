package usage

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func findLine(t *testing.T, totals Totals, metric, month string) Line {
	t.Helper()
	for _, line := range totals.Metrics {
		if line.Metric == metric && line.UsageMonth == month {
			return line
		}
	}
	t.Fatalf("missing %s in %s: %+v", metric, month, totals)
	return Line{}
}

func TestUsageProjectionMoneyAndOriginalPins(t *testing.T) {
	next := &pricing.Pin{Version: 2, SHA256: strings.Repeat("b", 64)}
	old := &pricing.Pin{Version: 1, SHA256: strings.Repeat("a", 64)}
	r := Report{Month: "2027-01", Pricing: next, Projects: []string{"p"}, projects: map[string]*projectStats{"p": {gaps: []string{}}}}
	add := func(component, metric, month, quantity, estimate, quality string, pin *pricing.Pin) {
		row := Row{ProjectID: "p", EnvironmentID: "production", ComponentID: component, Kind: "app",
			Metric: metric, Dimension: "small", Unit: units[metric], Quantity: quantity,
			Quality: quality, UsageMonth: month, Pricing: pin}
		if estimate != "" {
			row.EstimateMicros = &estimate
		}
		r.Rows = append(r.Rows, row)
	}
	add("a", "compute", "2026-12", "-7", "-52", "measured", old)
	add("a", "compute", r.Month, "120", "941", "measured", next)
	add("a", "compute.cpu", r.Month, "120000", "", "measured", next)
	add("a", "compute.sandbox_charge", "2026-12", "-129", "", "measured", old)
	add("a", "compute.sandbox_charge", r.Month, "2220", "", "estimated", next)
	add("b", "compute", r.Month, "10", "78", "measured", next)
	add("b", "compute.sandbox_charge", r.Month, "185", "", "measured", next)
	add("b", "network.rx", r.Month, "98765432109876543210987654321098765432", "", "partial", next)
	add("c", "network.rx", r.Month, "98765432109876543210987654321098765432", "", "partial", next)
	view, err := r.Project("p", true, nil)
	require.NoError(t, err)
	require.Equal(t, view.Summary, r.Home(true, nil).Projects[0])
	require.Equal(t, "967", *view.Totals.EstimateMicros)
	require.Equal(t, "2276", *view.Totals.SandboxChargeMicros)
	require.Equal(t, "estimated", view.Totals.SandboxQuality)
	require.Equal(t, "estimated", view.Totals.EstimateQuality)
	require.Equal(t, "130", *findLine(t, view.Totals, "compute", r.Month).Quantity)
	require.Equal(t, "1019", *findLine(t, view.Totals, "compute", r.Month).EstimateMicros)
	correction := findLine(t, view.Totals, "compute", "2026-12")
	require.Equal(t, "-52", *correction.EstimateMicros)
	require.Equal(t, *old, correction.Pricing.Pin)
	require.Equal(t, "197530864219753086421975308642197530864", *findLine(t, view.Totals, "network.rx", r.Month).Quantity)
	require.Nil(t, findLine(t, view.Totals, "compute.sandbox_charge", r.Month).EstimateMicros)
	require.Nil(t, findLine(t, view.Totals, "compute.cpu", r.Month).EstimateMicros)
	require.Equal(t, "sandbox", view.Pricing.Basis)
	require.True(t, view.Pricing.Tentative)
	require.Equal(t, "USD", view.Pricing.Currency)

	// Revocation between the ledger read and HTTP serialization hides both
	// types of money including historical corrections and never changes r.
	hidden, err := r.Project("p", false, nil)
	require.NoError(t, err)
	require.Nil(t, hidden.Pricing)
	require.Nil(t, hidden.Totals.SandboxChargeMicros)
	require.Nil(t, hidden.Totals.EstimateMicros)
	for _, row := range hidden.Rows {
		require.Nil(t, row.Pricing)
		require.Nil(t, row.EstimateMicros)
		require.NotEqual(t, "compute.sandbox_charge", row.Metric)
	}
	require.Equal(t, hidden.Summary, r.Home(false, nil).Projects[0])
	require.Equal(t, view.Summary, r.Home(true, nil).Projects[0])
	_, err = r.Project("foreign", true, nil)
	require.ErrorIs(t, err, projects.ErrNotFound)
}

func TestUsageProjectionMissingInputsAndZero(t *testing.T) {
	pin := &pricing.Pin{Version: 1, SHA256: strings.Repeat("a", 64)}
	r := Report{Month: "2026-12", Pricing: pin, Projects: []string{"p"}, projects: map[string]*projectStats{"p": {gaps: []string{}}}}
	summary := func() Totals { return r.Home(true, nil).Projects[0].Totals }
	require.Empty(t, summary().Metrics)
	require.Nil(t, summary().SandboxChargeMicros)
	require.Nil(t, summary().EstimateMicros)
	zero := "0"
	r.Rows = []Row{{ProjectID: "p", Metric: "build", UsageMonth: r.Month, Quantity: "60000", Unit: "millisecond",
		Quality: "measured", EstimateMicros: &zero, Pricing: pin}}
	require.Equal(t, "0", *summary().Metrics[0].EstimateMicros)
	require.Nil(t, summary().EstimateMicros, "included work alone cannot prove a free machine")
	r.Rows = append(r.Rows, Row{ProjectID: "p", Metric: "compute", UsageMonth: r.Month,
		Quantity: "99", Dimension: "unknown", Quality: "partial", Unit: "copy_second", Pricing: pin})
	require.Nil(t, summary().EstimateMicros)
	require.Equal(t, "unavailable", summary().EstimateQuality)
	known := "100"
	r.Rows = append(r.Rows, Row{ProjectID: "p", Metric: "compute", UsageMonth: r.Month,
		Quantity: "20", Dimension: "small", Quality: "measured", Unit: "copy_second", Pricing: pin, EstimateMicros: &known},
		Row{ProjectID: "p", Metric: "compute.sandbox_charge", UsageMonth: r.Month, Quantity: "0",
			Unit: "micros", Quality: "measured", Dimension: "small", Pricing: pin})
	require.Equal(t, "partial", summary().EstimateQuality)
	require.Equal(t, known, *summary().EstimateMicros)
	require.Equal(t, "0", *summary().SandboxChargeMicros)
	require.Equal(t, "measured", summary().SandboxQuality)
	r.projects["p"].gaps = []string{"sandbox_terms_unavailable"}
	require.Equal(t, "partial", summary().SandboxQuality)
}

func TestUsageProjectionPeaksAndScopedCoverage(t *testing.T) {
	start := time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC)
	asOf := start.Add(time.Hour)
	newReport := func() Report {
		return Report{AsOf: &asOf, Month: "2027-02", Projects: []string{"a", "b", "c"}, Gaps: []string{"network_unavailable"}}
	}
	var facts []fact
	add := func(project, component string, from, until int) {
		o := owner{Project: project, Environment: "e", Component: component, Kind: "app"}
		facts = append(facts, fact{owner: o, Metric: "compute", Month: "2027-02", Dimension: "small", Quality: "measured",
			Quantity: "60", Start: start.Add(time.Duration(from) * time.Minute), End: start.Add(time.Duration(until) * time.Minute)},
			fact{owner: o, Metric: "copy_observation", End: asOf})
	}
	add("a", "first", 1, 2)
	add("a", "second", 2, 3)
	add("a", "third", 3, 4)
	add("b", "overlap", 1, 3)
	add("b", "peer", 2, 4)
	facts = append(facts, fact{owner: facts[0].owner, Metric: "network.rx", Month: "2027-02", Quantity: "48", Quality: "measured"},
		fact{owner: facts[0].owner, Metric: "build_incomplete"},
		fact{owner: facts[0].owner, Metric: "compute.cpu", Month: "2027-02", Quantity: "0", Quality: "unavailable"})
	// readPeaks sweeps the intervals in SQL (TestPGPeaksSweepIntervalsInSQL);
	// aggregate only attaches them to the services that ran this month.
	r := newReport()
	one := map[service]int{{"a", "e", "first"}: 1, {"a", "e", "second"}: 1, {"a", "e", "third"}: 1, {"b", "e", "overlap"}: 1, {"b", "e", "peer"}: 1}
	r.peaks = peaks{services: one, projects: map[string]int{"a": 1, "b": 2}}
	r.aggregate(facts, Query{}, nil)
	home := r.Home(false, nil)
	a, b, c := home.Projects[0], home.Projects[1], home.Projects[2]
	require.Equal(t, "1", *findLine(t, a.Totals, "copies.peak", r.Month).Quantity)
	require.Equal(t, "2", *findLine(t, b.Totals, "copies.peak", r.Month).Quantity)
	require.Equal(t, "0", *findLine(t, a.Totals, "copies.current", r.Month).Quantity)
	require.Equal(t, "partial", findLine(t, a.Totals, "network.rx", r.Month).Quality)
	require.Contains(t, a.Gaps, "network_partial")
	require.Contains(t, a.Gaps, "build_incomplete")
	require.Contains(t, a.Gaps, "reading_unavailable")
	require.NotContains(t, a.Gaps, "network_unavailable")
	require.False(t, slices.ContainsFunc(a.Totals.Metrics, func(l Line) bool { return l.Metric == "compute.cpu" }))
	require.Equal(t, []string{"network_unavailable", "prices_unavailable"}, b.Gaps)
	require.Empty(t, c.Totals.Metrics)
	require.Nil(t, c.Totals.SandboxChargeMicros)
	filtered := newReport()
	filtered.Projects = []string{"b"}
	filtered.peaks = peaks{services: one, projects: map[string]int{"b": 1}}
	filtered.aggregate(facts, Query{ProjectID: "b", ComponentID: "peer"}, nil)
	require.Equal(t, "1", *findLine(t, filtered.Home(false, nil).Projects[0].Totals, "copies.peak", r.Month).Quantity)
}

func TestUsageProjectionUnobservedCopyDoesNotCompleteProjectCount(t *testing.T) {
	at := time.Date(2027, time.January, 1, 12, 0, 0, 0, time.UTC)
	first := owner{Project: "p", Environment: "e", Component: "first", Kind: "app"}
	second := owner{Project: "p", Environment: "e", Component: "second", Kind: "app"}
	facts := []fact{{owner: first, Metric: "scope"}, {owner: first, Metric: "copy_observation", End: at, Active: true},
		{owner: second, Metric: "scope"}}
	read := func(component string) Project {
		t.Helper()
		r := Report{AsOf: &at, Month: "2027-01", Projects: []string{"p"}}
		r.aggregate(facts, Query{ProjectID: "p", ComponentID: component}, nil)
		out, err := r.Project("p", false, nil)
		require.NoError(t, err)
		return out
	}
	whole := read("")
	require.Contains(t, whole.Gaps, "copies_stale")
	current := findLine(t, whole.Totals, "copies.current", whole.Month)
	require.Equal(t, "1", *current.Quantity)
	require.Equal(t, "partial", current.Quality)
	require.Empty(t, read("second").Rows)
	require.NotContains(t, read("first").Gaps, "copies_stale")
}

func TestPGUsageProjectionLabelsAndMixedCharges(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.February, 3, 0, 0, 0, 0, time.UTC)
	f.clock(at)
	f.machine(t, "one", "visible", at)
	p, component := f.place(t, "one", "visible", "alpha")
	f.sweep(t, "one", at.Add(time.Minute))
	f.exec(t, `UPDATE hosting_usage_periods SET gaps=ARRAY['NEVER_RETURN','membership_gap'] WHERE tenant_id='one'`)
	f.exec(t, `INSERT INTO hosting_usage_entries(tenant_id,posted_month,source_key,binding_id,usage_month,metric,dimension,
		project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
		quantity,quality,slice_start,slice_end,active)
	SELECT tenant_id,posted_month,'SECRET_SOURCE',gen_random_uuid(),usage_month,metric,dimension,project_id,
		environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
		0,'unavailable',slice_start,slice_end,active FROM hosting_usage_entries
		WHERE tenant_id='one' AND metric='compute.sandbox_charge'`)
	read := func() Project {
		r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: p.ID}, at.Add(time.Minute))
		require.NoError(t, err)
		v, err := r.Project(p.ID, true, nil)
		require.NoError(t, err)
		return v
	}
	v := read()
	require.Equal(t, "Production", *v.Environments[0].Name)
	require.Equal(t, "Main", *v.Components[0].Name)
	require.Equal(t, component.ComponentID, v.Components[0].ComponentID)
	require.Equal(t, "1110", *v.Totals.SandboxChargeMicros)
	require.Equal(t, "partial", v.Totals.SandboxQuality)
	require.Equal(t, "partial", findLine(t, v.Totals, "compute.sandbox_charge", v.Month).Quality)
	require.Contains(t, v.Gaps, "sandbox_terms_unavailable")
	require.NotContains(t, v.Gaps, "membership_gap")
	b, err := json.Marshal(v)
	require.NoError(t, err)
	for _, private := range []string{"NEVER_RETURN", "SECRET_SOURCE", "inc-visible", "legacy", "PRIVATE"} {
		require.NotContains(t, string(b), private)
	}
	f.exec(t, `DELETE FROM hosting_placements WHERE tenant_id='one' AND component_id=$1`, component.ComponentID)
	f.exec(t, `UPDATE hosting_components SET name='Replacement' WHERE tenant_id='one' AND id=$1`, component.ComponentID)
	require.Nil(t, read().Components[0].Name)
}

func TestPGUsageProjectionPrivateMachineReplacedDuringRead(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.March, 1, 12, 0, 0, 0, time.UTC)
	f.clock(at)
	f.machine(t, "one", "protected", at)
	p, item := f.place(t, "one", "protected", "private-service")
	f.sweep(t, "one", at.Add(time.Minute))
	f.db.SetMaxOpenConns(1)
	f.exec(t, `INSERT INTO sandbox_app_private_machines(tenant_id,sandbox_id,incarnation)
		VALUES ('one','protected','inc-protected')`)
	svc := &apps.Service{DB: f.db, AllowVariables: func(context.Context, string) bool { return false }}
	ctx := reader(t, "one", "member")
	require.False(t, svc.CanAccessMachine(ctx, "one", "protected"))
	// Replace the machine from another connection after the snapshot has
	// started. By ID it is now unrestricted, but the read must judge the
	// protected incarnation its facts belong to.
	writer := pgscratch.Reopen(t, f.db, nil)
	replaced := false
	l := New(f.db, f.store.Instances, f.cache, replacingMachines{Service: svc, replace: func() {
		if !replaced {
			_, err := writer.Exec(`UPDATE sandbox_instances SET workspace_incarnation='replacement',instance_id='two'
				WHERE id='protected' AND instance_id='one'`)
			require.NoError(t, err)
			replaced = true
		}
	}})
	r, err := l.read(ctx, "one", Query{ProjectID: p.ID}, at.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, replaced)
	require.Empty(t, r.Rows)
	require.Len(t, r.Scopes, 1)
	_, err = l.read(ctx, "one", Query{ProjectID: p.ID, ComponentID: item.ComponentID}, at.Add(time.Minute))
	require.ErrorIs(t, err, projects.ErrNotFound)
}

type replacingMachines struct {
	*apps.Service
	replace func()
}

func (m replacingMachines) PrivateMachines(ctx context.Context, q sqlx.QueryerContext, ids []string) (map[string]bool, error) {
	m.replace()
	return m.Service.PrivateMachines(ctx, q, ids)
}
