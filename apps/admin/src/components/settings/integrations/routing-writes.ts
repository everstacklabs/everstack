// Linking a destination to alert rules. UpdateAlertRule's target_ids REPLACES
// the rule's whole set (internal/alerts/postgres_store.go setRuleTargets),
// and an empty list leaves it untouched. So a link is always read, add one,
// write the full set: the rule's current ids (agent channels and any id this
// page does not show included) plus the new one. Sending only the new id
// would silently drop someone's alert routing.
//
// Removing a link is not offered here: the only way to clear a rule's last
// destination would be an empty list, which the server ignores.

export type RuleTargetsReader = (ruleId: string) => Promise<readonly string[]>
export type RuleTargetsWriter = (ruleId: string, targetIds: string[]) => Promise<readonly string[]>

export class RoutingChangedError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'RoutingChangedError'
  }
}

export type AttachOutcome = 'attached' | 'already'

/**
 * Adds one destination to one rule. Reads the rule fresh first, refuses when
 * the fresh read has lost destinations the page showed (a failed read can
 * come back empty, and writing then would replace the real set), writes the
 * union, and checks the server kept every id.
 */
export async function attachDestination(
  ruleId: string,
  targetId: string,
  io: { read: RuleTargetsReader; write: RuleTargetsWriter },
  shown?: readonly string[],
): Promise<AttachOutcome> {
  const current = await io.read(ruleId)
  if (shown && shown.some((id) => !current.includes(id))) {
    throw new RoutingChangedError('This rule’s destinations changed since the page loaded. Review it in Alerts.')
  }
  if (current.includes(targetId)) return 'already'
  const next = [...current, targetId]
  const saved = await io.write(ruleId, next)
  if (next.some((id) => !saved.includes(id))) {
    throw new RoutingChangedError('The rule saved with different destinations. Review it in Alerts.')
  }
  return 'attached'
}

export type RuleLinkResult = { ruleId: string; ok: true; outcome: AttachOutcome } | { ruleId: string; ok: false; error: Error }

/**
 * Links a destination to several rules, one at a time. Each rule stands
 * alone: one failure does not undo or stop the others, and a retry runs
 * attachDestination again, which re-reads that rule before writing.
 */
export async function attachToRules(
  ruleIds: readonly string[],
  targetId: string,
  io: { read: RuleTargetsReader; write: RuleTargetsWriter },
  shownFor?: (ruleId: string) => readonly string[] | undefined,
): Promise<RuleLinkResult[]> {
  const results: RuleLinkResult[] = []
  for (const ruleId of ruleIds) {
    try {
      const outcome = await attachDestination(ruleId, targetId, io, shownFor?.(ruleId))
      results.push({ ruleId, ok: true, outcome })
    } catch (error) {
      results.push({ ruleId, ok: false, error: error instanceof Error ? error : new Error(String(error)) })
    }
  }
  return results
}
