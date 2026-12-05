/**
 * Stacking for additive metrics, done here rather than by ECharts: on the
 * numeric bucket axis ECharts does not stack line series, so every band was
 * drawn from zero and the chart showed one colour.
 */

export type StackedValues = {
  /** Each series' own values, unchanged; what the tooltip reports. */
  own: (number | null)[][]
  /** Lower edge of each series' band: the cumulative value below it. */
  base: number[][]
  /** Upper edge of each series' band, where its line is drawn. */
  top: number[][]
  /** Sum of all series per bucket, or null where no series has a value. */
  totals: (number | null)[]
}

/**
 * Stacks series in the given order (the first sits on the axis). A bucket a
 * series has no value for adds nothing to the stack, so the bands above it
 * stay continuous; the tooltip still reports that series as having no data.
 */
export function stackValues(series: readonly (readonly (number | null)[])[]): StackedValues {
  const n = Math.max(0, ...series.map((s) => s.length))
  const running = new Array<number>(n).fill(0)
  const seen = new Array<boolean>(n).fill(false)
  const base: number[][] = []
  const top: number[][] = []
  for (const s of series) {
    const lo = running.slice()
    for (let j = 0; j < n; j++) {
      const v = s[j]
      if (typeof v === 'number' && Number.isFinite(v)) {
        running[j] = running[j]! + v
        seen[j] = true
      }
    }
    base.push(lo)
    top.push(running.slice())
  }
  return {
    own: series.map((s) => Array.from({ length: n }, (_, j) => s[j] ?? null)),
    base,
    top,
    totals: running.map((v, j) => (seen[j] ? v : null)),
  }
}

/** Sum of the values a tooltip shows for one bucket; null when all are missing. */
export function tooltipTotal(rows: readonly { value: number; missing: boolean }[]): number | null {
  const present = rows.filter((r) => !r.missing && Number.isFinite(r.value))
  return present.length === 0 ? null : present.reduce((a, r) => a + r.value, 0)
}
