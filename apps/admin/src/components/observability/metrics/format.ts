import type { TracePrice } from '@/utils/trace-price'
import type { Unit } from './catalog'

/** A chart point. A null value is a bucket with no samples: draw a gap. */
export type MetricPoint = {
  timestamp: number
  value: number | null
  priceStatus?: TracePrice['status']
}

const NO_DATA = 'No data'

function compact(n: number, smallDigits = 0): string {
  const abs = Math.abs(n)
  if (abs >= 1_000_000_000) return `${trim((n / 1_000_000_000).toFixed(2))}B`
  if (abs >= 1_000_000) return `${trim((n / 1_000_000).toFixed(2))}M`
  if (abs >= 1_000) return `${trim((n / 1_000).toFixed(1))}K`
  return trim(n.toFixed(smallDigits))
}

/** Drops trailing zeros after the decimal point ("1.50" -> "1.5", "2.0" -> "2"). */
function trim(s: string): string {
  return s.includes('.') ? s.replace(/\.?0+$/, '') : s
}

export function formatCount(n: number): string {
  if (!Number.isFinite(n)) return NO_DATA
  // Bucket values of a count are integers; averages of counts are not, and
  // keep one decimal so 0.4 users per bucket does not read as 0.
  return compact(n, Number.isInteger(n) ? 0 : 1)
}

export const formatTokens = formatCount

/**
 * One cost formatter for tiles, axes, tooltips and rankings. Two decimals at
 * or above $1; below that up to three significant digits, so a $0.00042 call
 * does not collapse to $0.00 and a column of small costs stays scannable.
 * Exactly zero is "$0".
 */
export function formatUsd(n: number): string {
  if (!Number.isFinite(n)) return NO_DATA
  if (n === 0) return '$0'
  const sign = n < 0 ? '-' : ''
  const abs = Math.abs(n)
  if (abs >= 1) {
    return `${sign}$${abs.toLocaleString('en-US', {
      minimumFractionDigits: 2,
      maximumFractionDigits: 2,
    })}`
  }
  if (abs < 1e-8) return `${sign}<$0.00000001`
  const decimals = Math.min(10, Math.max(2, 2 - Math.floor(Math.log10(abs))))
  let s = abs.toFixed(decimals)
  // Strip zeros past the significant digits, keeping cents.
  while (s.endsWith('0') && s.split('.')[1]!.length > 2) s = s.slice(0, -1)
  return `${sign}$${s}`
}

export function formatLatency(ms: number): string {
  if (!Number.isFinite(ms)) return NO_DATA
  if (ms >= 60_000) {
    const m = Math.floor(ms / 60_000)
    const s = Math.round((ms % 60_000) / 1000)
    return s === 60 ? `${m + 1}m` : s > 0 ? `${m}m ${s}s` : `${m}m`
  }
  if (ms >= 1000) return `${trim((ms / 1000).toFixed(2))}s`
  if (ms > 0 && ms < 10) return `${trim(ms.toFixed(1))}ms`
  return `${ms.toFixed(0)}ms`
}

/** A 0..1 ratio as a percentage. */
export function formatPercent(ratio: number): string {
  if (!Number.isFinite(ratio)) return NO_DATA
  if (ratio === 0) return '0%'
  const pct = ratio * 100
  if (Math.abs(pct) < 0.01) return '<0.01%'
  if (Math.abs(pct) < 10) return `${trim(pct.toFixed(2))}%`
  return `${trim(pct.toFixed(1))}%`
}

export function formatTokensPerSec(n: number): string {
  if (!Number.isFinite(n)) return NO_DATA
  return `${n >= 100 ? compact(n) : trim(n.toFixed(1))} tok/s`
}

/** Requests per minute: decimals below 10 so light traffic is not shown as 0. */
export function formatPerMinute(n: number): string {
  if (!Number.isFinite(n)) return NO_DATA
  if (n === 0) return '0'
  if (n < 0.01) return '<0.01'
  if (n < 10) return trim(n.toFixed(2))
  return compact(n, 1)
}

export function formatByUnit(unit: Unit, value: number): string {
  switch (unit) {
    case 'usd':
      return formatUsd(value)
    case 'ms':
      return formatLatency(value)
    case 'percent':
      return formatPercent(value)
    case 'tokens':
      return formatTokens(value)
    case 'tokens_per_sec':
      return formatTokensPerSec(value)
    case 'count':
      return formatCount(value)
  }
}

/** A value the dashboard could not compute (no samples) reads "No data", never 0. */
export function formatMaybe(unit: Unit, value: number | null | undefined): string {
  return value === null || value === undefined ? NO_DATA : formatByUnit(unit, value)
}

/** Shorter axis labels: same rules, but percentages with fewer digits. */
export function formatAxisByUnit(unit: Unit, value: number): string {
  if (unit === 'percent') {
    if (value === 0) return '0%'
    const pct = value * 100
    return `${trim(pct.toFixed(Math.abs(pct) < 1 ? 2 : Math.abs(pct) < 10 ? 1 : 0))}%`
  }
  if (unit === 'tokens_per_sec') return compact(value, value < 10 ? 1 : 0)
  return formatByUnit(unit, value)
}
