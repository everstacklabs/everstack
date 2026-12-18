/**
 * Cell values, formatting and sorting for metric tables. A metric absent from
 * a row means the group had no samples for it: an empty cell, never 0.
 */
import type { CostCoverage } from './buckets'
import { METRICS, type MetricId } from './catalog'
import { deltaBadge, type DeltaBadge } from './delta'
import { formatByUnit } from './format'

export type PriceComparison = {
  costCoverage?: CostCoverage
  previousCostCoverage?: CostCoverage
}

export function comparableCosts(row: PriceComparison) {
  const current = row.costCoverage
  const previous = row.previousCostCoverage
  // Older servers and non-monetary metrics supply no coverage.
  if (!current && !previous) return true
  return !!current && !!previous && current.pricedSpanCount > 0 && previous.pricedSpanCount > 0 &&
    current.unpricedSpanCount === 0n && previous.unpricedSpanCount === 0n
}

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
  coverage?: CostCoverage,
): string {
  const v = cellValue(values, metric)
  if (v === null) return ''
  const partial = metric === 'total_cost' && coverage && coverage.unpricedSpanCount > 0
  return formatByUnit(METRICS[metric].unit, v) + (partial ? ' (partial)' : '')
}

/**
 * The previous-period change for a cell. Only a "change" badge is shown in a
 * table: "new" on every row of a fresh group would be noise.
 */
export function cellDelta(
  values: Readonly<Record<string, number>> | undefined,
  previous: Readonly<Record<string, number>> | undefined,
  metric: MetricId,
  row?: PriceComparison,
): Extract<DeltaBadge, { kind: 'change' }> | null {
  if (METRICS[metric].unit === 'usd' && row && !comparableCosts(row)) return null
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
