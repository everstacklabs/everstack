// The server's onboarding progress, shaped for the map. Pure: no React, no
// proto types, no clock. Everything on screen that says "done" comes from
// here, and so only from milestones the server latched.

export type TrackId = 'route' | 'trace' | 'sand' | 'agent'

export const TRACK_ORDER: readonly TrackId[] = ['route', 'trace', 'sand', 'agent']

export const TRACK_NAMES: Record<TrackId, string> = {
  route: 'Route calls',
  trace: 'Trace your app',
  sand: 'Run code',
  agent: 'Build an agent',
}

// Step ids carry their track in the first letter (r1, t2, s3, a1).
const TRACK_BY_PREFIX: Record<string, TrackId> = {
  r: 'route',
  t: 'trace',
  s: 'sand',
  a: 'agent',
}

export const AGENT_CONNECTED = 'agent_connected'

export function trackOf(stepId: string): TrackId | null {
  if (!/^[rtsa]\d+$/.test(stepId)) return null
  return TRACK_BY_PREFIX[stepId[0]] ?? null
}

export interface ProgressMilestone {
  id: string
  // Milliseconds since the epoch, from the server's first_at.
  firstAtMs?: number
  backfilled: boolean
  client: string
}

export interface ProgressInput {
  steps: readonly string[]
  milestones: readonly ProgressMilestone[]
}

export interface MapTrack {
  id: TrackId
  name: string
  steps: string[]
}

export interface MapProgress {
  // The steps this edition shows, in the server's order.
  steps: string[]
  // The four tracks, minus any with no steps in this edition.
  tracks: MapTrack[]
  // Milestones the server has latched: step ids and agent_connected.
  done: ReadonlySet<string>
  backfilled: ReadonlySet<string>
  firstAt: Readonly<Record<string, number>>
  // The MCP client's own name for itself, as it connected. Empty until then.
  agentClient: string
}

export const EMPTY_PROGRESS: MapProgress = {
  steps: [],
  tracks: [],
  done: new Set(),
  backfilled: new Set(),
  firstAt: {},
  agentClient: '',
}

export function buildProgress(input: ProgressInput): MapProgress {
  const steps = input.steps.filter((id) => trackOf(id) !== null)
  const tracks = TRACK_ORDER.map((id) => ({
    id,
    name: TRACK_NAMES[id],
    steps: steps.filter((s) => trackOf(s) === id),
  })).filter((t) => t.steps.length > 0)

  const done = new Set<string>()
  const backfilled = new Set<string>()
  const firstAt: Record<string, number> = {}
  let agentClient = ''
  for (const m of input.milestones) {
    if (!m.id) continue
    done.add(m.id)
    if (m.backfilled) backfilled.add(m.id)
    if (typeof m.firstAtMs === 'number' && Number.isFinite(m.firstAtMs)) {
      firstAt[m.id] = m.firstAtMs
    }
    if (m.id === AGENT_CONNECTED) agentClient = m.client
  }
  return { steps, tracks, done, backfilled, firstAt, agentClient }
}

// How many of a set of step ids are in `lit`.
export function countLit(steps: readonly string[], lit: ReadonlySet<string>): number {
  return steps.reduce((n, id) => n + (lit.has(id) ? 1 : 0), 0)
}

export function trackComplete(track: MapTrack, lit: ReadonlySet<string>): boolean {
  return countLit(track.steps, lit) === track.steps.length
}

export function allLit(progress: MapProgress, lit: ReadonlySet<string>): boolean {
  return progress.steps.length > 0 && countLit(progress.steps, lit) === progress.steps.length
}

// The first step of a track that is not lit yet.
export function nextStep(track: MapTrack, lit: ReadonlySet<string>): string | null {
  return track.steps.find((id) => !lit.has(id)) ?? null
}

// The track to point at next: the first with work left that is not locked.
export function suggestTrack(
  progress: MapProgress,
  lit: ReadonlySet<string>,
  locked: ReadonlySet<TrackId> = new Set(),
): TrackId | null {
  const open = progress.tracks.filter((t) => !trackComplete(t, lit))
  return (open.find((t) => !locked.has(t.id)) ?? open[0])?.id ?? null
}

// ── The clock ────────────────────────────────────────────────────────────
// "Live in m:ss" is measured between milestones, on the server's timestamps:
// from the first step that lit to the latest. The browser's clock is never
// read. A backfilled step has no real time, so an instance that was already
// in use before the map existed shows no clock at all.

const CLOCK_LIMIT_MS = 100 * 60 * 1000

export function formatClock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

function stepTimes(progress: MapProgress, lit: ReadonlySet<string>): number[] | null {
  const times: number[] = []
  for (const id of progress.steps) {
    if (!lit.has(id)) continue
    if (progress.backfilled.has(id)) return null
    const at = progress.firstAt[id]
    if (at === undefined) return null
    times.push(at)
  }
  return times
}

// Time from the first lit step to `stepId`, or to the latest lit step when
// no id is given. Null when there is no honest answer.
export function elapsedMs(
  progress: MapProgress,
  lit: ReadonlySet<string>,
  stepId?: string,
): number | null {
  if (stepId !== undefined && !lit.has(stepId)) return null
  const times = stepTimes(progress, lit)
  if (!times || times.length === 0) return null
  const start = Math.min(...times)
  const end = stepId === undefined ? Math.max(...times) : progress.firstAt[stepId]
  if (end === undefined) return null
  const span = end - start
  return span >= 0 && span < CLOCK_LIMIT_MS ? span : null
}

export function clockLabel(
  progress: MapProgress,
  lit: ReadonlySet<string>,
  stepId?: string,
): string | null {
  const ms = elapsedMs(progress, lit, stepId)
  return ms === null ? null : formatClock(ms)
}

// ── The coding agent's name ──────────────────────────────────────────────
// MCP clients name themselves in `initialize`. The common ones get their
// product name; anything else is shown as it was sent.

const KNOWN_CLIENTS: readonly [RegExp, string][] = [
  [/claude[-_ ]?code/i, 'Claude Code'],
  [/codex/i, 'Codex'],
  [/cursor/i, 'Cursor'],
  [/claude/i, 'Claude'],
]

export function agentClientLabel(raw: string): string {
  const name = raw.trim()
  if (!name) return 'Your coding agent'
  for (const [pattern, label] of KNOWN_CLIENTS) {
    if (pattern.test(name)) return label
  }
  return name.length > 28 ? `${name.slice(0, 27)}…` : name
}
