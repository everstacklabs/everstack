import { captureEvent } from './posthog'

/**
 * The console half of the signup funnel. The names are declared in
 * apps/cloud/src/lib/events.ts (one taxonomy for both surfaces) and share the
 * organization group, so a funnel joins across the two apps.
 *
 * Nothing here carries a prompt, a reply, a key or an id. Analytics must
 * never break the flow it measures, so every capture is swallowed on error.
 */

type Capture = (event: string, props: Record<string, unknown>) => void

function safely(
  capture: Capture,
  event: string,
  props: Record<string, unknown>,
) {
  try {
    capture(event, props)
  } catch {
    // Intentionally ignored, see above.
  }
}

/**
 * The user arrived on the first-request screen straight from Cloud
 * onboarding (the /start entry), before doing anything on it.
 */
export function reportPlaygroundOpened(capture: Capture = captureEvent): void {
  safely(capture, 'playground_opened', { from: 'cloud_onboarding' })
}

/**
 * Tracks the first reply of each kind on this page load: one on free
 * requests, one on the organization's own provider key. Returns a reporter
 * that is true when it reported, so a caller (and a test) can tell.
 */
export function createFirstResponseReporter(capture: Capture = captureEvent) {
  const reported = { trial: false, ownKey: false }
  return (onFreeRequests: boolean): boolean => {
    const kind = onFreeRequests ? 'trial' : 'ownKey'
    if (reported[kind]) return false
    reported[kind] = true
    safely(
      capture,
      onFreeRequests ? 'trial_first_response' : 'first_own_key_response',
      {},
    )
    return true
  }
}

/** The page-wide reporter the playground uses. */
export const reportFirstResponse = createFirstResponseReporter()

/** A provider key of the user's own was saved from the inline card. */
export function reportOwnKeyAdded(
  provider: string,
  capture: Capture = captureEvent,
): void {
  safely(capture, 'own_key_added', { provider })
}

/** A plan prompt was visible or its billing action was selected. */
export function reportLimitPrompt(
  action: 'shown' | 'clicked',
  limit: string,
  plan: string,
  capture: Capture = captureEvent,
): void {
  safely(capture, `limit_prompt_${action}`, { limit, plan })
}
