// The Settings page's Lifecycle rows show presets instead of raw minutes.
// The API still takes minutes: auto-stop and auto-archive use 0 for "never",
// auto-delete uses -1 for "never" and 0 for "as soon as it stops".

export type IntervalKind = 'stop' | 'archive' | 'delete'

export interface IntervalOption {
  /** Minutes as the API takes them. */
  minutes: number
  label: string
}

const HOUR = 60
const DAY = 24 * HOUR

const PRESETS: Record<IntervalKind, IntervalOption[]> = {
  stop: [
    { minutes: 5, label: 'After 5 min idle' },
    { minutes: 15, label: 'After 15 min idle' },
    { minutes: 30, label: 'After 30 min idle' },
    { minutes: HOUR, label: 'After 1 hour idle' },
    { minutes: 4 * HOUR, label: 'After 4 hours idle' },
    { minutes: DAY, label: 'After 1 day idle' },
    { minutes: 0, label: 'Never' },
  ],
  archive: [
    { minutes: DAY, label: '1 day after it stops' },
    { minutes: 7 * DAY, label: '7 days after it stops' },
    { minutes: 30 * DAY, label: '30 days after it stops' },
    { minutes: 0, label: 'Never' },
  ],
  delete: [
    { minutes: 0, label: 'As soon as it stops' },
    { minutes: DAY, label: '1 day after it stops' },
    { minutes: 7 * DAY, label: '7 days after it stops' },
    { minutes: 30 * DAY, label: '30 days after it stops' },
    { minutes: -1, label: 'Never' },
  ],
}

/** "15 min", "4 hours", "7 days". */
export function durationLabel(minutes: number): string {
  if (minutes >= DAY && minutes % DAY === 0) return plural(minutes / DAY, 'day')
  if (minutes >= HOUR && minutes % HOUR === 0) return plural(minutes / HOUR, 'hour')
  return `${minutes} min`
}

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`
}

/**
 * The choices for one row. A saved value that is not a preset (set through
 * the API or an older version of this page) stays selectable as "Custom",
 * so opening the page never changes it.
 */
export function intervalOptions(kind: IntervalKind, current: number | undefined): IntervalOption[] {
  const presets = PRESETS[kind]
  if (current === undefined || presets.some((option) => option.minutes === current)) return presets
  const custom = { minutes: current, label: `Custom: ${customWords(kind, current)}` }
  return [...presets, custom]
}

function customWords(kind: IntervalKind, minutes: number): string {
  if (minutes < 0 || (minutes === 0 && kind !== 'delete')) return 'never'
  return kind === 'stop' ? `after ${durationLabel(minutes)} idle` : `${durationLabel(minutes)} after it stops`
}

/** What the chosen value means, in one sentence. */
export function intervalConsequence(kind: IntervalKind, minutes: number | undefined): string {
  if (minutes === undefined) return 'Uses the default for this deployment.'
  if (kind === 'stop') {
    return minutes > 0
      ? `With no shell input, commands or preview traffic for ${durationLabel(minutes)}, it tries to save /workspace and stop. Running processes end when it stops.`
      : 'It keeps running, and keeps billing, until you stop it.'
  }
  if (kind === 'archive') {
    return minutes > 0
      ? `After ${durationLabel(minutes)} stopped it is archived. An archived sandbox takes longer to start again.`
      : 'A stopped sandbox stays ready to start.'
  }
  if (minutes < 0) return 'It stays until you delete it.'
  if (minutes === 0) return 'It is deleted with its files as soon as it stops.'
  return `It is deleted with its files ${durationLabel(minutes)} after it stops.`
}
