/**
 * Cell values, formatting and sorting for metric tables. A metric absent from
 * a row means the group had no samples for it: an empty cell, never 0.
 */
import { METRICS, type MetricId } from './catalog'
import { deltaBadge, type DeltaBadge } from './delta'
import { formatByUnit } from './format'

export type TableSort = { by: MetricId; ascending: boolean }

/** The row's value for a metric, or null when the group has no samples. */
export function cellValue(
  values: Readonly<Record<string, number>> | undefined,
  metric: string,
): number | null {
  if (!values || !Object.prototype.hasOwnProperty.call(values, metric)) return null
  const v = values[metric]
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

/** Formatted per the metric's unit; empty for a missing value. */
export function formatCell(
  values: Readonly<Record<string, number>> | undefined,
  metric: MetricId,
): string {
  const v = cellValue(values, metric)
  return v === null ? '' : formatByUnit(METRICS[metric].unit, v)
}

/**
 * The previous-period change for a cell. Only a "change" badge is shown in a
 * table: "new" on every row of a fresh group would be noise.
 */
export function cellDelta(
  values: Readonly<Record<string, number>> | undefined,
  previous: Readonly<Record<string, number>> | undefined,
  metric: MetricId,
): Extract<DeltaBadge, { kind: 'change' }> | null {
  const badge = deltaBadge(cellValue(values, metric), cellValue(previous, metric), METRICS[metric].lowerIsBetter)
  return badge?.kind === 'change' ? badge : null
}

/**
 * Clicking the sorted column flips its direction; clicking another column
 * ranks by it, largest first, since the server returns only the top rows and
 * the biggest groups are usually the ones worth seeing.
 */
export function nextSort(current: TableSort, clicked: MetricId): TableSort {
  if (current.by === clicked) return { by: clicked, ascending: !current.ascending }
  return { by: clicked, ascending: false }
}
