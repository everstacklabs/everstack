import { useSyncExternalStore } from 'react'
import { toast } from '@everstack/ui/components'
import { cleanErrorMessage } from '@/lib/feature-gate-error'

/** The error code the alerts API uses for a refusal of this kind of write. */
export function isAlertPlanRefusal(error: unknown, operation: 'rule' | 'target'): boolean {
  if (!error || typeof error !== 'object') return false
  const code = (error as { code?: unknown }).code
  const expected = operation === 'rule' ? 8 : 9
  const name =
    operation === 'rule' ? 'resource_exhausted' : 'failed_precondition'
  return code === expected || code === name
}

/**
 * The server's explanation. The gateway sends it as "failed_precondition:
 * <message>" (the code is wrapped into the message once more on the way
 * out), so a leading code name is dropped.
 */
function serverMessage(error: unknown): string {
  const raw = (error as { rawMessage?: unknown }).rawMessage
  const text = typeof raw === 'string' ? raw : cleanErrorMessage(error)
  return text.replace(/^(?:failed_precondition|resource_exhausted):\s*/, '')
}

/** Alert limits are plan refusals, so preserve the server's explanation. */
export function showAlertPlanError(
  error: unknown,
  operation: 'rule' | 'target',
): boolean {
  if (!isAlertPlanRefusal(error, operation)) return false
  toast.error(serverMessage(error), {
    description: (
      <a href="/settings/billing" className="underline underline-offset-2">
        See plans
      </a>
    ),
  })
  return true
}

// ─── Target kinds the plan refused ──────────────────────────────────
//
// The console cannot see the alert plan: a managed gateway reports its
// license tier as "cloud", and the caps only apply there. So a kind is
// marked locked once the server refuses it, and stays marked for the
// session so the picker can badge it instead of letting it fail again.

/** The plan a locked kind needs, as the server's refusal names it. */
export const LOCKED_KIND_PLAN = 'Build'

const lockedKinds = new Set<number>()
let lockedSnapshot: ReadonlySet<number> = new Set()
const listeners = new Set<() => void>()

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/**
 * Records that the plan refused a target kind, if `error` is that refusal.
 * Email limits (recipients, target count) share the error code but refuse
 * the amount, not the kind, so only a refusal that names the plan for a
 * kind other than `emailKind` counts.
 */
export function noteRefusedTargetKind(
  error: unknown,
  kind: number,
  emailKind: number,
): boolean {
  if (kind === emailKind || !isAlertPlanRefusal(error, 'target')) return false
  if (!/\bplan\b/i.test(serverMessage(error))) return false
  if (!lockedKinds.has(kind)) {
    lockedKinds.add(kind)
    lockedSnapshot = new Set(lockedKinds)
    listeners.forEach((l) => l())
  }
  return true
}

/** Target kinds the plan refused this session. */
export function useLockedTargetKinds(): ReadonlySet<number> {
  return useSyncExternalStore(
    subscribe,
    () => lockedSnapshot,
    () => lockedSnapshot,
  )
}

/** Test hook: forget every refused kind. */
export function resetLockedTargetKinds() {
  lockedKinds.clear()
  lockedSnapshot = new Set()
  listeners.forEach((l) => l())
}
