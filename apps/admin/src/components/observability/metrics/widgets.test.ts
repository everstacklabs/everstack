import { describe, expect, it } from 'vitest'
import {
  DIMENSIONS,
  MAX_BREAKDOWN_LIMIT,
  MAX_SERIES_LIMIT,
  METRICS,
  isMetricId,
  supportsGroupBy,
} from './catalog'
import { statDef } from './stats'
import {
  TAB_WIDGETS,
  isWidgetVisible,
  parseWidgetVisibility,
  rowDrill,
  validateWidgetSpec,
  widgetInfo,
  type TableWidget,
  type WidgetSpec,
} from './widgets'

const allSpecs: WidgetSpec[] = Object.values(TAB_WIDGETS).flat()

describe('tab widget specs', () => {
  it('have unique ids', () => {
    const ids = allSpecs.map((s) => s.id)
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('are plain serialisable data', () => {
    expect(JSON.parse(JSON.stringify(TAB_WIDGETS))).toEqual(TAB_WIDGETS)
  })

  it('only pair metrics with dimensions the server accepts', () => {
    for (const s of allSpecs) {
      if (s.viz === 'grouped' || s.viz === 'topn') {
        expect(isMetricId(s.metric), s.id).toBe(true)
        expect(supportsGroupBy(s.metric, s.groupBy), `${s.id}: ${s.metric} by ${s.groupBy}`).toBe(true)
      }
      if (s.viz === 'table') {
        for (const m of s.metrics) {
          expect(supportsGroupBy(m, s.groupBy), `${s.id}: ${m} by ${s.groupBy}`).toBe(true)
        }
      }
    }
  })

  it('all pass validation', () => {
    for (const s of allSpecs) expect(validateWidgetSpec(s), s.id).toEqual([])
  })

  it('never draw a grouped chart of a non-additive metric with more than six lines', () => {
    for (const s of allSpecs) {
      if (s.viz === 'grouped' && !METRICS[s.metric].additive) {
        expect(s.limit, s.id).toBeDefined()
        expect(s.limit!, s.id).toBeLessThanOrEqual(6)
      }
    }
  })

  it('stay within the server limits', () => {
    for (const s of allSpecs) {
      if (s.viz === 'grouped' && s.limit !== undefined) expect(s.limit).toBeLessThanOrEqual(MAX_SERIES_LIMIT)
      if (s.viz === 'topn' && s.limit !== undefined) expect(s.limit).toBeLessThanOrEqual(MAX_BREAKDOWN_LIMIT)
    }
  })

  it('share one unit within a multi-metric chart', () => {
    for (const s of allSpecs) {
      if (s.viz === 'timeseries') {
        expect(s.metrics.length, s.id).toBeGreaterThan(0)
        const units = new Set(s.metrics.map((m) => METRICS[m].unit))
        expect(units.size, s.id).toBe(1)
        // The info text names one population; one chart never mixes two.
        const populations = new Set(s.metrics.map((m) => METRICS[m].population))
        expect(populations.size, s.id).toBe(1)
      }
    }
  })

  it('use known stats', () => {
    for (const s of allSpecs) {
      if (s.viz === 'stat') {
        for (const id of s.stats) {
          if (id === 'win_rate') continue
          expect(statDef(id).label, `${s.id}: ${id}`).toBeTruthy()
        }
      }
    }
  })

  it('give every chart an info text that names its population', () => {
    for (const s of allSpecs) {
      if (s.viz === 'stat') continue
      expect(widgetInfo(s), s.id).toMatch(/Counts (requests|LLM calls)/)
    }
  })

  it('name every population a table mixes', () => {
    const models = allSpecs.find((s) => s.id === 'overview.models')!
    expect(widgetInfo(models)).toContain('Counts requests')
    expect(widgetInfo(models)).toContain('Counts LLM calls')
  })
})

describe('table spec validation', () => {
  const base: TableWidget = {
    id: 't',
    title: 'T',
    viz: 'table',
    groupBy: 'model',
    metrics: ['request_count', 'llm_p95_latency_ms'],
  }

  it('accepts metrics that are all valid for the dimension', () => {
    expect(validateWidgetSpec(base)).toEqual([])
  })

  it('refuses an LLM-call metric split by a request-only dimension', () => {
    expect(validateWidgetSpec({ ...base, groupBy: 'kind' })).toEqual([
      'llm_p95_latency_ms cannot be split by kind',
    ])
  })

  it('refuses a request metric split by an LLM-only dimension', () => {
    expect(validateWidgetSpec({ ...base, groupBy: 'error_type', metrics: ['error_rate'] })).toEqual([
      'error_rate cannot be split by error_type',
    ])
  })

  it('refuses no metrics, too many, repeats and unknown ones', () => {
    expect(validateWidgetSpec({ ...base, metrics: [] })).toContain('a table needs 1 to 10 metrics')
    const eleven = Object.keys(METRICS).filter((m) => supportsGroupBy(m as never, 'model')).slice(0, 11)
    expect(validateWidgetSpec({ ...base, metrics: eleven as never })).toContain('a table needs 1 to 10 metrics')
    expect(validateWidgetSpec({ ...base, metrics: ['total_cost', 'total_cost'] })).toContain('metrics repeat')
    expect(validateWidgetSpec({ ...base, metrics: ['nope' as never] })).toContain('unknown metric nope')
  })

  it('refuses a sort column that is not shown and a limit over the cap', () => {
    expect(validateWidgetSpec({ ...base, sortBy: 'total_cost' })).toContain('sortBy total_cost is not a column')
    expect(validateWidgetSpec({ ...base, limit: 51 })).toContain('limit must be 1 to 50')
  })

  it('refuses a drill the dimension cannot do', () => {
    expect(validateWidgetSpec({ ...base, groupBy: 'user', metrics: ['request_count'], drill: 'filter' })).toEqual([
      'rows of user cannot drill to filter',
    ])
  })

  it('derives the drill from the dimension', () => {
    expect(rowDrill({ groupBy: 'model' })).toBe('filter')
    expect(rowDrill({ groupBy: 'kind' })).toBe('filter')
    expect(rowDrill({ groupBy: 'trace_name' })).toBe('traces')
    expect(rowDrill({ groupBy: 'user' })).toBe('traces')
    expect(rowDrill({ groupBy: 'error_type' })).toBeNull()
    expect(rowDrill({ groupBy: 'environment', drill: 'traces' })).toBe('traces')
  })
})

describe('catalog', () => {
  it('defines every metric with a population sentence', () => {
    for (const [id, m] of Object.entries(METRICS)) {
      expect(m.definition, id).toMatch(/Counts (requests|LLM calls)/)
      expect(m.definition, id).not.toContain('—')
    }
  })

  it('marks only zero-filled sums as additive (distinct counts are not)', () => {
    expect(METRICS.active_users.additive).toBe(false)
    expect(METRICS.active_sessions.additive).toBe(false)
    expect(METRICS.request_count.additive).toBe(true)
    expect(METRICS.error_rate.additive).toBe(false)
  })

  it('limits LLM-only dimensions to LLM-call metrics', () => {
    expect(DIMENSIONS.error_type.populations).toEqual(['llm_call'])
    expect(supportsGroupBy('request_count', 'error_type')).toBe(false)
    expect(supportsGroupBy('llm_error_count', 'trace_name')).toBe(false)
  })
})

describe('widget visibility', () => {
  it('defaults to visible and ignores malformed storage', () => {
    expect(isWidgetVisible({}, 'overview.cost')).toBe(true)
    expect(isWidgetVisible({ 'overview.cost': false }, 'overview.cost')).toBe(false)
    expect(parseWidgetVisibility('not json')).toEqual({})
    expect(parseWidgetVisibility('[1,2]')).toEqual({})
    expect(parseWidgetVisibility('{"a":false,"b":"x"}')).toEqual({ a: false })
  })
})

// The server validates custom dashboards against the metric catalog, and a Go
// test checks every built-in tab against that validation from this fixture,
// so cloning a built-in tab always saves. Regenerate after changing
// TAB_WIDGETS:  UPDATE_DASHBOARD_FIXTURE=1 pnpm exec vitest run src/components/observability/metrics/widgets.test.ts
describe('built-in tabs fixture for the server', () => {
  it('matches TAB_WIDGETS', async () => {
    const { readFileSync, writeFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const path = resolve(
      __dirname,
      '../../../../../../internal/query/handlers/traces/testdata/builtin_dashboard_widgets.json',
    )
    const current = `${JSON.stringify(TAB_WIDGETS, null, 2)}\n`
    if (process.env.UPDATE_DASHBOARD_FIXTURE) writeFileSync(path, current)
    expect(readFileSync(path, 'utf8')).toBe(current)
  })
})
