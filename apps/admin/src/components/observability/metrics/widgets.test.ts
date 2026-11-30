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
  widgetInfo,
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
