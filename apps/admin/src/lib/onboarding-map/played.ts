// Which moments this browser has already played, per tenant. A milestone's
// moment plays once: the record is written when the moment is queued, so a
// reload in the middle of one does not replay it.
//
// The record lives in localStorage. Every access is wrapped: storage can be
// missing or throw (private mode, blocked site data), and then the record
// falls back to memory for the life of the page.

export const PLAYED_KEY_PREFIX = 'evs:onboarding-map:played:'

type PlayedStorage = Pick<Storage, 'getItem' | 'setItem'>

const memory = new Map<string, string[]>()

function browserStorage(): PlayedStorage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage
  } catch {
    return null
  }
}

// The ids already played for this tenant, or null when this browser has no
// record for it at all (a first visit, or cleared storage).
export function readPlayed(
  tenantId: string,
  storage: PlayedStorage | null = browserStorage(),
): Set<string> | null {
  const inMemory = memory.get(tenantId)
  try {
    const raw = storage?.getItem(PLAYED_KEY_PREFIX + tenantId)
    if (raw) {
      const parsed: unknown = JSON.parse(raw)
      if (Array.isArray(parsed)) {
        const ids = parsed.filter((x): x is string => typeof x === 'string')
        return new Set([...ids, ...(inMemory ?? [])])
      }
    }
  } catch {
    // Fall through to memory.
  }
  return inMemory ? new Set(inMemory) : null
}

export function writePlayed(
  tenantId: string,
  played: ReadonlySet<string>,
  storage: PlayedStorage | null = browserStorage(),
): void {
  const ids = [...played].sort()
  memory.set(tenantId, ids)
  try {
    storage?.setItem(PLAYED_KEY_PREFIX + tenantId, JSON.stringify(ids))
  } catch {
    // Memory already holds it.
  }
}

// Test seam: forget the in-memory fallback.
export function resetPlayedMemory(): void {
  memory.clear()
}

export interface MomentPlan {
  // Milestones whose moment should play now, oldest first.
  play: string[]
  // Milestones that light up without a moment.
  silent: string[]
  // The record to store: everything seen so far.
  played: Set<string>
}

export interface PlanInput {
  done: ReadonlySet<string>
  backfilled: ReadonlySet<string>
  firstAt: Readonly<Record<string, number>>
}

// Decides what a progress read means for the screen.
//  - No record for this tenant (a new browser): everything already done is
//    taken as seen. A returning user on a new device is not made to sit
//    through a queue of old moments.
//  - Backfilled milestones never play: they describe work from before the
//    map existed.
//  - Everything else that is new plays once, in the order it happened.
export function planMoments(input: PlanInput, played: ReadonlySet<string> | null): MomentPlan {
  const next = new Set(played ?? [])
  const play: string[] = []
  const silent: string[] = []
  for (const id of input.done) {
    if (next.has(id)) continue
    next.add(id)
    if (played === null || input.backfilled.has(id)) silent.push(id)
    else play.push(id)
  }
  play.sort((a, b) => (input.firstAt[a] ?? 0) - (input.firstAt[b] ?? 0))
  return { play, silent, played: next }
}
