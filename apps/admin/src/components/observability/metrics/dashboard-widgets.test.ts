import { describe, expect, it } from 'vitest'
import { create } from '@everstack/client'
import { DashboardWidgetSchema } from '@everstack/proto/everstack/traces/v1/observability_pb'
import type { DashboardWidgetInit } from '@/server/observability'
import {
  storedToProto,
  storedWidgetId,
  storedWidgetSize,
  widgetFromProto,
  widgetToProto,
} from './dashboard-widgets'
import { validateWidgetList } from './widget-rules'
import { TAB_WIDGETS, type WidgetSpec } from './widgets'

const allSpecs: WidgetSpec[] = Object.values(TAB_WIDGETS).flat()

function stored(partial: Partial<DashboardWidgetInit>): DashboardWidgetInit {
  return {
    id: 'w1',
    title: 'A widget',
    viz: 'kpi',
    size: 'third',
    metrics: [],
    groupBy: '',
    limit: 0,
    compare: false,
    large: false,
    drill: '',
    stats: [],
    ...partial,
  }
}

describe('widgetToProto', () => {
  it('uses metrics for every viz', () => {
    expect(widgetToProto({ id: 'a', title: 'A', viz: 'kpi', metric: 'error_rate', drill: 'errors', size: 'third' })).toEqual(
      stored({ id: 'a', title: 'A', viz: 'kpi', metrics: ['error_rate'], drill: 'errors', size: 'third' }),
    )
    expect(
      widgetToProto({ id: 'b', title: 'B', viz: 'topn', metric: 'total_cost', groupBy: 'model', limit: 7, size: 'half' }),
    ).toEqual(stored({ id: 'b', title: 'B', viz: 'topn', metrics: ['total_cost'], groupBy: 'model', limit: 7, size: 'half' }))
    expect(widgetToProto({ id: 'c', title: 'C', viz: 'timeseries', metrics: ['ttft_p50', 'ttft_p95'], compare: true })).toEqual(
      stored({ id: 'c', title: 'C', viz: 'timeseries', metrics: ['ttft_p50', 'ttft_p95'], compare: true, size: 'full' }),
    )
    expect(widgetToProto({ id: 'd', title: 'D', viz: 'stat', stats: ['win_rate', 'requests_per_min'] })).toEqual(
      stored({ id: 'd', title: 'D', viz: 'stat', stats: ['win_rate', 'requests_per_min'], size: 'full' }),
    )
  })

  it('is accepted by the generated message schema', () => {
    for (const spec of allSpecs) {
      const msg = create(DashboardWidgetSchema, widgetToProto(spec))
      expect(msg.id).toBe(spec.id)
    }
  })
})

describe('widgetFromProto', () => {
  it('round-trips every built-in tab widget', () => {
    for (const spec of allSpecs) {
      const back = widgetFromProto(widgetToProto(spec))
      expect(back).toEqual({ kind: 'ok', spec })
    }
  })

  it('reads a generated message, not only plain objects', () => {
    const msg = create(DashboardWidgetSchema, stored({ viz: 'grouped', metrics: ['request_count'], groupBy: 'kind' }))
    expect(widgetFromProto(msg)).toEqual({
      kind: 'ok',
      spec: { id: 'w1', title: 'A widget', viz: 'grouped', metric: 'request_count', groupBy: 'kind', size: 'third' },
    })
  })

  it('every built-in tab, cloned through the stored form, passes the editor rules', () => {
    for (const specs of Object.values(TAB_WIDGETS)) {
      const back = specs.map((s) => widgetFromProto(widgetToProto(s)))
      const ok = back.flatMap((b) => (b.kind === 'ok' ? [b.spec] : []))
      expect(ok).toHaveLength(specs.length)
      expect(validateWidgetList(ok)).toBeNull()
    }
  })

  it('treats an empty or unknown size as full width', () => {
    expect(storedWidgetSize(widgetFromProto(stored({ metrics: ['request_count'], size: '' })))).toBe('full')
    expect(storedWidgetSize(widgetFromProto(stored({ metrics: ['request_count'], size: 'huge' })))).toBe('full')
  })

  it.each([
    ['an unknown viz', stored({ viz: 'heatmap', metrics: ['request_count'] }), 'Unknown chart type: heatmap'],
    ['an unknown kpi metric', stored({ metrics: ['requests_total'] }), 'Unknown metric: requests_total'],
    ['a kpi with no metric', stored({ metrics: [] }), 'No metric is set'],
    ['an object prototype name as metric', stored({ metrics: ['constructor'] }), 'Unknown metric: constructor'],
    ['a timeseries with no metrics', stored({ viz: 'timeseries' }), 'No metric is set'],
    [
      'a timeseries with one unknown metric',
      stored({ viz: 'timeseries', metrics: ['p50_latency_ms', 'p42_latency_ms'] }),
      'Unknown metric: p42_latency_ms',
    ],
    ['a topn with an unknown dimension', stored({ viz: 'topn', metrics: ['total_cost'], groupBy: 'region' }), 'Unknown dimension: region'],
    ['a grouped widget with no dimension', stored({ viz: 'grouped', metrics: ['total_cost'] }), 'No dimension is set'],
    ['a stat widget with an unknown stat', stored({ viz: 'stat', stats: ['request_count', 'apdex'] }), 'Unknown stat: apdex'],
    ['a stat widget with no stats', stored({ viz: 'stat' }), 'No stat is set'],
  ])('marks %s unavailable and keeps it as stored', (_, raw, reason) => {
    const item = widgetFromProto(raw)
    expect(item.kind).toBe('unavailable')
    if (item.kind !== 'unavailable') return
    expect(item.reason).toBe(reason)
    expect(storedWidgetId(item)).toBe(raw.id)
    expect(storedToProto(item)).toEqual(raw)
  })

  it('keeps known widgets working next to an unavailable one', () => {
    const items = [
      stored({ id: 'a', metrics: ['request_count'] }),
      stored({ id: 'b', viz: 'sankey' }),
      stored({ id: 'c', viz: 'stat', stats: ['win_rate'] }),
    ].map(widgetFromProto)
    expect(items.map((i) => i.kind)).toEqual(['ok', 'unavailable', 'ok'])
    expect(items.map(storedToProto).map((w) => w.id)).toEqual(['a', 'b', 'c'])
  })

  it('drops an unknown drill rather than failing the widget', () => {
    const item = widgetFromProto(stored({ metrics: ['error_rate'], drill: 'latency' }))
    expect(item).toEqual({
      kind: 'ok',
      spec: { id: 'w1', title: 'A widget', viz: 'kpi', metric: 'error_rate', size: 'third' },
    })
  })
})
