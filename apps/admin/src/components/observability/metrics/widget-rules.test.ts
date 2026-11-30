import { describe, expect, it } from 'vitest'
import { DIMENSIONS, METRICS, type DimensionId, type MetricId } from './catalog'
import {
  MAX_DASHBOARD_WIDGETS,
  MAX_STAT_TILES,
  STAT_OPTIONS,
  cloneWidgets,
  dimensionsFor,
  draftFromSpec,
  draftToSpec,
  emptyDraft,
  metricsByPopulation,
  newWidgetId,
  runeLength,
  setDraftGroupBy,
  setDraftMetric,
  setDraftTitle,
  setDraftViz,
  seriesMetricSelectable,
  toggleDraftSeriesMetric,
  toggleDraftStat,
  validateDashboardDescription,
  validateDashboardName,
  validateWidget,
  validateWidgetList,
} from './widget-rules'
import { TAB_WIDGETS, type WidgetSpec } from './widgets'

const kpi = (over: Partial<Extract<WidgetSpec, { viz: 'kpi' }>> = {}): WidgetSpec => ({
  id: 'k1',
  title: 'Requests',
  viz: 'kpi',
  metric: 'request_count',
  ...over,
})

describe('validateWidget', () => {
  it('accepts every built-in tab widget', () => {
    for (const spec of Object.values(TAB_WIDGETS).flat()) expect(validateWidget(spec)).toBeNull()
  })

  it('checks the id and title', () => {
    expect(validateWidget(kpi({ id: '' }))).toMatch(/^Id must be/)
    expect(validateWidget(kpi({ id: 'has space' }))).toMatch(/^Id must be/)
    expect(validateWidget(kpi({ id: 'a'.repeat(65) }))).toMatch(/^Id must be/)
    expect(validateWidget(kpi({ id: 'a.B_c-9' }))).toBeNull()
    expect(validateWidget(kpi({ title: '' }))).toMatch(/^Title/)
    expect(validateWidget(kpi({ title: 'x'.repeat(81) }))).toMatch(/^Title/)
  })

  it('counts title length in code points like the server', () => {
    expect(runeLength('🙂'.repeat(80))).toBe(80)
    expect(validateWidget(kpi({ title: '🙂'.repeat(80) }))).toBeNull()
  })

  it('refuses a KPI for a metric without a headline value', () => {
    expect(validateWidget(kpi({ metric: 'llm_avg_latency_ms' }))).toMatch(/no headline value/)
  })

  it('accepts any drill the server accepts; the editor only offers it on error metrics', () => {
    expect(validateWidget(kpi({ metric: 'error_rate', drill: 'errors' }))).toBeNull()
    expect(validateWidget(kpi({ metric: 'total_cost', drill: 'errors' }))).toBeNull()
    const d = { ...draftFromSpec(kpi({ metric: 'total_cost', drill: 'errors' })) }
    expect(draftToSpec(d)).toEqual({ spec: { id: 'k1', title: 'Requests', viz: 'kpi', metric: 'total_cost', size: 'full' } })
  })

  it('bounds time series metrics', () => {
    const ts = (metrics: MetricId[]): WidgetSpec => ({ id: 't', title: 'T', viz: 'timeseries', metrics })
    expect(validateWidget(ts([]))).toMatch(/1 to 4/)
    expect(validateWidget(ts(['p50_latency_ms', 'p95_latency_ms', 'p99_latency_ms', 'avg_latency_ms']))).toBeNull()
    expect(
      validateWidget(ts(['p50_latency_ms', 'p95_latency_ms', 'p99_latency_ms', 'avg_latency_ms', 'llm_avg_latency_ms'])),
    ).toMatch(/1 to 4/)
  })

  it('requires a dimension valid for the metric population, and a limit in range', () => {
    const g = (metric: MetricId, groupBy: DimensionId, limit?: number): WidgetSpec => ({
      id: 'g',
      title: 'G',
      viz: 'grouped',
      metric,
      groupBy,
      limit,
    })
    expect(validateWidget(g('request_count', 'kind'))).toBeNull()
    expect(validateWidget(g('llm_call_count', 'kind'))).toMatch(/cannot be split/)
    expect(validateWidget(g('request_count', 'error_type'))).toMatch(/cannot be split/)
    expect(validateWidget(g('request_count', 'model', 25))).toBeNull()
    expect(validateWidget(g('request_count', 'model', 26))).toMatch(/0 to 25/)
    expect(validateWidget(g('request_count', 'model', -1))).toMatch(/0 to 25/)
  })

  it('bounds stat tiles and only takes tile ids', () => {
    const st = (stats: Extract<WidgetSpec, { viz: 'stat' }>['stats']): WidgetSpec => ({ id: 's', title: 'S', viz: 'stat', stats })
    expect(validateWidget(st([]))).toMatch(/1 to 12/)
    expect(validateWidget(st(STAT_OPTIONS.slice(0, 12)))).toBeNull()
    expect(validateWidget(st(STAT_OPTIONS.slice(0, 13)))).toMatch(/1 to 12/)
    expect(validateWidget(st(['llm_avg_latency_ms']))).toMatch(/cannot be a tile/)
  })
})

describe('stat options', () => {
  it('are every headline metric plus the three derived tiles', () => {
    expect(STAT_OPTIONS).not.toContain('llm_avg_latency_ms')
    expect(STAT_OPTIONS).toContain('requests_per_min')
    expect(STAT_OPTIONS).toContain('cost_per_1k_tokens')
    expect(STAT_OPTIONS).toContain('win_rate')
    expect(STAT_OPTIONS).toHaveLength(Object.keys(METRICS).length - 1 + 3)
  })
})

describe('validateWidgetList', () => {
  const many = (n: number): WidgetSpec[] => Array.from({ length: n }, (_, i) => kpi({ id: `k${i}` }))

  it('enforces the widget cap', () => {
    expect(validateWidgetList(many(MAX_DASHBOARD_WIDGETS))).toBeNull()
    expect(validateWidgetList(many(MAX_DASHBOARD_WIDGETS + 1))).toMatch(/at most 24/)
  })

  it('requires unique ids and numbers the widget like the server', () => {
    expect(validateWidgetList([kpi({ id: 'a' }), kpi({ id: 'b' }), kpi({ id: 'a' })])).toBe(
      'Widget 3: its id is used twice.',
    )
    expect(validateWidgetList([kpi({ id: 'a' }), kpi({ id: 'b', title: '' })])).toMatch(/^Widget 2: Title/)
  })
})

describe('dashboard name and description', () => {
  it('mirrors the caps', () => {
    expect(validateDashboardName('  ')).toBe('Enter a name.')
    expect(validateDashboardName('x'.repeat(80))).toBeNull()
    expect(validateDashboardName('x'.repeat(81))).toMatch(/80/)
    expect(validateDashboardDescription('x'.repeat(500))).toBeNull()
    expect(validateDashboardDescription('x'.repeat(501))).toMatch(/500/)
  })
})

describe('ids', () => {
  it('newWidgetId avoids taken ids and matches the server pattern', () => {
    const taken = new Set<string>()
    for (let i = 0; i < 200; i++) {
      const id = newWidgetId(taken)
      expect(taken.has(id)).toBe(false)
      expect(id).toMatch(/^[A-Za-z0-9._-]{1,64}$/)
      taken.add(id)
    }
  })

  it('cloneWidgets gives fresh unique ids and leaves the source alone', () => {
    const src = TAB_WIDGETS.performance
    const before = JSON.stringify(src)
    const out = cloneWidgets(src)
    expect(JSON.stringify(src)).toBe(before)
    expect(new Set(out.map((s) => s.id)).size).toBe(src.length)
    expect(out.some((s, i) => s.id === src[i]!.id)).toBe(false)
    expect(out.map(({ id: _id, ...rest }) => rest)).toEqual(src.map(({ id: _id, ...rest }) => rest))
    expect(validateWidgetList(out)).toBeNull()
  })
})

describe('editor draft', () => {
  it('lists dimensions valid for the metric population only', () => {
    expect(dimensionsFor('llm_call_count')).not.toContain('kind')
    expect(dimensionsFor('llm_call_count')).toContain('error_type')
    expect(dimensionsFor('request_count')).not.toContain('error_type')
    for (const m of Object.keys(METRICS) as MetricId[]) {
      for (const d of dimensionsFor(m)) expect(DIMENSIONS[d].populations).toContain(METRICS[m].population)
    }
  })

  it('groups the metric picker by population and filters KPI metrics', () => {
    const groups = metricsByPopulation((m) => m !== 'llm_avg_latency_ms')
    expect(groups.map((g) => g.population)).toEqual(['request', 'llm_call'])
    expect(groups.flatMap((g) => g.metrics)).not.toContain('llm_avg_latency_ms')
  })

  it('resets an incompatible dimension when the metric changes', () => {
    let d = setDraftViz(emptyDraft('x'), 'topn')
    d = setDraftMetric(d, 'request_count')
    d = setDraftGroupBy(d, 'kind')
    expect(d.groupBy).toBe('kind')
    d = setDraftMetric(d, 'llm_error_count')
    expect(d.groupBy).toBeNull()
    expect('error' in draftToSpec(d)).toBe(true)
    d = setDraftGroupBy(d, 'model')
    d = setDraftMetric(d, 'total_cost')
    expect(d.groupBy).toBe('model')
  })

  it('drops the errors drill when the metric is no longer an error metric', () => {
    let d = setDraftMetric(emptyDraft('x'), 'error_rate')
    d = { ...d, drill: true }
    expect(draftToSpec(d)).toEqual({
      spec: { id: 'x', title: 'Error rate', viz: 'kpi', metric: 'error_rate', drill: 'errors', size: 'third' },
    })
    d = setDraftMetric(d, 'total_cost')
    expect(d.drill).toBe(false)
  })

  it('clears a metric the new viz cannot show', () => {
    let d = setDraftViz(emptyDraft('x'), 'timeseries')
    d = toggleDraftSeriesMetric(d, 'llm_avg_latency_ms')
    d = setDraftViz(d, 'kpi')
    expect(d.metric).toBeNull()
    expect('error' in draftToSpec(d)).toBe(true)
  })

  it('keeps time series lines on one unit and at most four', () => {
    let d = setDraftViz(emptyDraft('x'), 'timeseries')
    d = toggleDraftSeriesMetric(d, 'p50_latency_ms')
    expect(seriesMetricSelectable(d, 'total_cost')).toBe(false)
    expect(toggleDraftSeriesMetric(d, 'total_cost')).toBe(d)
    for (const m of ['p95_latency_ms', 'p99_latency_ms', 'avg_latency_ms'] as const) d = toggleDraftSeriesMetric(d, m)
    expect(d.metrics).toHaveLength(4)
    expect(seriesMetricSelectable(d, 'llm_p50_latency_ms')).toBe(false)
    d = toggleDraftSeriesMetric(d, 'p50_latency_ms')
    expect(d.metrics).toEqual(['p95_latency_ms', 'p99_latency_ms', 'avg_latency_ms'])
  })

  it('caps stat tiles and never repeats one', () => {
    let d = setDraftViz(emptyDraft('x'), 'stat')
    for (const s of STAT_OPTIONS) d = toggleDraftStat(d, s)
    expect(d.stats).toHaveLength(MAX_STAT_TILES)
    expect(new Set(d.stats).size).toBe(MAX_STAT_TILES)
    d = toggleDraftStat(d, d.stats[0]!)
    expect(d.stats).toHaveLength(MAX_STAT_TILES - 1)
  })

  it('suggests a title until the user types one', () => {
    let d = setDraftViz(emptyDraft('x'), 'grouped')
    d = setDraftMetric(d, 'total_cost')
    d = setDraftGroupBy(d, 'provider')
    expect(d.title).toBe('Cost by provider')
    d = setDraftTitle(d, 'Spend')
    d = setDraftMetric(d, 'request_count')
    expect(d.title).toBe('Spend')
  })

  it('round-trips every built-in widget through the draft', () => {
    for (const spec of Object.values(TAB_WIDGETS).flat()) {
      const out = draftToSpec(draftFromSpec(spec))
      expect(out).toEqual({ spec: { ...spec, size: spec.size ?? 'full' } })
    }
  })
})
