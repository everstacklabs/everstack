/**
 * Converts between the client's WidgetSpec and the stored DashboardWidget.
 *
 * The client keeps `metric` for kpi, grouped and topn and `metrics` for
 * timeseries and table; the stored form always uses `metrics`. Reads are not validated
 * by the server, so a stored widget can name a metric, dimension or stat this
 * console does not know (a later catalog rename, an older console). Such a
 * widget becomes "unavailable": it renders as a notice on its own and keeps
 * its stored form, so nothing is lost until someone removes it.
 */
import type { DashboardWidgetInit } from '@/server/observability'
import { DIMENSIONS, isDimensionId, isMetricId, supportsGroupBy, type MetricId } from './catalog'
import { isStatId } from './stats'
import type { ExternalStatId, RowDrill, WidgetSize, WidgetSpec } from './widgets'

export type WidgetStatId = Extract<WidgetSpec, { viz: 'stat' }>['stats'][number]

export type StoredWidget =
  | { kind: 'ok'; spec: WidgetSpec }
  | {
      kind: 'unavailable'
      /** The stored widget as read, sent back unchanged if kept. */
      raw: DashboardWidgetInit
      /** Short product text naming what is missing. */
      reason: string
    }

const EXTERNAL_STATS: readonly ExternalStatId[] = ['win_rate']

export function isWidgetStatId(id: string): id is WidgetStatId {
  return isStatId(id) || (EXTERNAL_STATS as readonly string[]).includes(id)
}

function toSize(size: string): WidgetSize | undefined {
  return size === 'full' || size === 'half' || size === 'third' || size === 'quarter' ? size : undefined
}

function plain(w: DashboardWidgetInit): DashboardWidgetInit {
  return {
    id: w.id,
    title: w.title,
    viz: w.viz,
    size: w.size,
    metrics: [...w.metrics],
    groupBy: w.groupBy,
    limit: w.limit,
    compare: w.compare,
    large: w.large,
    drill: w.drill,
    stats: [...w.stats],
    sortBy: w.sortBy,
  }
}

function firstUnknown(ids: readonly string[], known: (id: string) => boolean): string | undefined {
  return ids.find((id) => !known(id))
}

/** Reads a stored widget; never throws. */
export function widgetFromProto(w: DashboardWidgetInit): StoredWidget {
  const raw = plain(w)
  const unavailable = (reason: string): StoredWidget => ({ kind: 'unavailable', raw, reason })
  const base = { id: w.id, title: w.title, size: toSize(w.size) }

  const oneMetric = (): MetricId | StoredWidget => {
    const m = w.metrics[0]
    if (m === undefined) return unavailable('No metric is set')
    if (!isMetricId(m)) return unavailable(`Unknown metric: ${m}`)
    return m
  }

  switch (w.viz) {
    case 'kpi': {
      const metric = oneMetric()
      if (typeof metric !== 'string') return metric
      return {
        kind: 'ok',
        spec: {
          ...base,
          viz: 'kpi',
          metric,
          ...(w.large ? { large: true } : {}),
          ...(w.drill === 'errors' ? { drill: 'errors' as const } : {}),
        },
      }
    }
    case 'timeseries': {
      if (w.metrics.length === 0) return unavailable('No metric is set')
      const unknown = firstUnknown(w.metrics, isMetricId)
      if (unknown !== undefined) return unavailable(`Unknown metric: ${unknown}`)
      return {
        kind: 'ok',
        spec: {
          ...base,
          viz: 'timeseries',
          metrics: w.metrics as MetricId[],
          ...(w.compare ? { compare: true } : {}),
        },
      }
    }
    case 'grouped':
    case 'topn': {
      const metric = oneMetric()
      if (typeof metric !== 'string') return metric
      if (!isDimensionId(w.groupBy)) {
        return unavailable(w.groupBy ? `Unknown dimension: ${w.groupBy}` : 'No dimension is set')
      }
      return {
        kind: 'ok',
        spec: {
          ...base,
          viz: w.viz,
          metric,
          groupBy: w.groupBy,
          ...(w.limit > 0 ? { limit: w.limit } : {}),
        },
      }
    }
    case 'stat': {
      if (w.stats.length === 0) return unavailable('No stat is set')
      const unknown = firstUnknown(w.stats, isWidgetStatId)
      if (unknown !== undefined) return unavailable(`Unknown stat: ${unknown}`)
      return {
        kind: 'ok',
        spec: { ...base, viz: 'stat', stats: w.stats as WidgetStatId[] },
      }
    }
    case 'table': {
      if (w.metrics.length === 0) return unavailable('No metric is set')
      const unknown = firstUnknown(w.metrics, isMetricId)
      if (unknown !== undefined) return unavailable(`Unknown metric: ${unknown}`)
      const groupBy = w.groupBy
      if (!isDimensionId(groupBy)) {
        return unavailable(groupBy ? `Unknown dimension: ${groupBy}` : 'No dimension is set')
      }
      const metrics = w.metrics as MetricId[]
      const unsplittable = metrics.find((m) => !supportsGroupBy(m, groupBy))
      if (unsplittable !== undefined) {
        return unavailable(`Metric ${unsplittable} cannot be split by ${DIMENSIONS[groupBy].label.toLowerCase()}`)
      }
      // A sort or drill this console cannot honour falls back to the
      // default rather than costing the user the whole table.
      const sortBy = (metrics as string[]).includes(w.sortBy) ? (w.sortBy as MetricId) : undefined
      const drill: RowDrill | undefined = w.drill === 'filter' || w.drill === 'traces' ? w.drill : undefined
      return {
        kind: 'ok',
        spec: {
          ...base,
          viz: 'table',
          groupBy,
          metrics: [...new Set(metrics)],
          ...(sortBy ? { sortBy } : {}),
          ...(w.limit > 0 ? { limit: w.limit } : {}),
          ...(drill ? { drill } : {}),
        },
      }
    }
    default:
      return unavailable(`Unknown chart type: ${w.viz || 'none'}`)
  }
}

/** The stored form of a client spec, every field set. */
export function widgetToProto(spec: WidgetSpec): DashboardWidgetInit {
  const out: DashboardWidgetInit = {
    id: spec.id,
    title: spec.title,
    viz: spec.viz,
    size: spec.size ?? 'full',
    metrics: [],
    groupBy: '',
    limit: 0,
    compare: false,
    large: false,
    drill: '',
    stats: [],
    sortBy: '',
  }
  switch (spec.viz) {
    case 'kpi':
      out.metrics = [spec.metric]
      out.large = !!spec.large
      out.drill = spec.drill ?? ''
      break
    case 'timeseries':
      out.metrics = [...spec.metrics]
      out.compare = !!spec.compare
      break
    case 'grouped':
    case 'topn':
      out.metrics = [spec.metric]
      out.groupBy = spec.groupBy
      out.limit = spec.limit ?? 0
      break
    case 'stat':
      out.stats = [...spec.stats]
      break
    case 'table':
      out.metrics = [...spec.metrics]
      out.groupBy = spec.groupBy
      out.limit = spec.limit ?? 0
      out.drill = spec.drill ?? ''
      out.sortBy = spec.sortBy ?? ''
      break
  }
  return out
}

export function storedToProto(item: StoredWidget): DashboardWidgetInit {
  return item.kind === 'ok' ? widgetToProto(item.spec) : plain(item.raw)
}

export function storedWidgetId(item: StoredWidget): string {
  return item.kind === 'ok' ? item.spec.id : item.raw.id
}

export function storedWidgetTitle(item: StoredWidget): string {
  return item.kind === 'ok' ? item.spec.title : item.raw.title
}

export function storedWidgetSize(item: StoredWidget): WidgetSize {
  return (item.kind === 'ok' ? item.spec.size : toSize(item.raw.size)) ?? 'full'
}
