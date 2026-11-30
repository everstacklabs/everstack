export type DeltaTone = 'good' | 'bad' | 'neutral'

export type DeltaBadge =
  | { kind: 'change'; text: string; tone: DeltaTone }
  | { kind: 'new' }

/**
 * The previous-period badge for a value, or null for none. A previous value
 * of 0 or no previous data cannot give a percentage, so it shows "new" when
 * there is something now and nothing otherwise, never "0.0%".
 */
export function deltaBadge(
  current: number | null | undefined,
  previous: number | null | undefined,
  lowerIsBetter: boolean | null,
): DeltaBadge | null {
  if (current === null || current === undefined || !Number.isFinite(current)) return null
  if (previous === null || previous === undefined || !Number.isFinite(previous) || previous === 0) {
    return current > 0 ? { kind: 'new' } : null
  }
  const delta = (current - previous) / Math.abs(previous)
  return { kind: 'change', text: formatDelta(delta), tone: deltaTone(delta, lowerIsBetter) }
}

/**
 * Changes smaller than this read as noise, not as better or worse: a 0.9%
 * latency rise in red pulls the eye to nothing.
 */
export const DELTA_SIGNAL = 0.02

export function deltaTone(delta: number, lowerIsBetter: boolean | null): DeltaTone {
  if (lowerIsBetter === null || Math.abs(delta) < DELTA_SIGNAL) return 'neutral'
  const rose = delta > 0
  return rose === lowerIsBetter ? 'bad' : 'good'
}

export function formatDelta(delta: number): string {
  const pct = delta * 100
  if (Math.abs(pct) < 0.05) return '0%'
  const sign = pct > 0 ? '+' : ''
  const digits = Math.abs(pct) >= 100 ? 0 : 1
  return `${sign}${pct.toFixed(digits)}%`
}

/** Tailwind classes per tone, shared by tiles, KPI cards and rankings. */
export const DELTA_TONE_CLASS: Record<DeltaTone | 'new', string> = {
  good: 'border-success-border bg-success-surface text-success',
  bad: 'border-danger-border bg-danger-surface text-danger',
  neutral:
    'border-white/10 bg-white/5 text-white/45 light:border-black/10 light:bg-black/5 light:text-black/45',
  new: 'border-white/10 bg-white/5 text-white/45 light:border-black/10 light:bg-black/5 light:text-black/45',
}

/** Text-only tone, for deltas inside table cells where a pill is too loud. */
export const DELTA_TONE_TEXT_CLASS: Record<DeltaTone, string> = {
  good: 'text-success',
  bad: 'text-danger',
  neutral: 'text-white/40 light:text-black/40',
}
