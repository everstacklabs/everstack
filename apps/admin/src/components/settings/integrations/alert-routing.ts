// Where alerts go: a read-out of the alert rules joined to the destinations
// they list and the latest rule events. Pure, so the page and its tests share
// one answer. It mirrors the gateway's notifier (internal/alerts/notifier.go):
// a rule reaches a destination when the rule lists it, the destination is on,
// and the rule's severity meets the destination's minimum. What the console
// cannot see (plan limits on kinds and rule counts, email not configured on
// the server) is not modelled, so "routed" here means "listed, on and at or
// above the minimum", never "delivered".

/** The proto's AlertSeverity values. */
export const SEVERITY = { CRITICAL: 1, WARNING: 2, INFO: 3 } as const
/** The proto's NotificationTargetType for an agent channel. */
export const CHANNEL_TARGET_TYPE = 1

export type RoutingRule = {
  id: string
  name: string
  severity: number
  enabled: boolean
  targetIds: readonly string[]
}

export type RoutingTarget = {
  id: string
  name: string
  targetType: number
  minSeverity: number
  enabled: boolean
}

export type RoutingEvent = {
  alertRuleId: string
  alertRuleName?: string
  severity: number
  firedAt?: Date
}

// The enum counts down (CRITICAL is 1, INFO is 3) while the server ranks up
// (critical 3, info 1). An unknown value ranks 0, as on the server: an
// unknown minimum lets everything through.
const RANK: Record<number, number> = { [SEVERITY.CRITICAL]: 3, [SEVERITY.WARNING]: 2, [SEVERITY.INFO]: 1 }

/** The server's severityMeetsMin, on proto enum values. */
export function severityMeetsMin(severity: number, minSeverity: number): boolean {
  return (RANK[severity] ?? 0) >= (RANK[minSeverity] ?? 0)
}

/** The destination would take this rule's alerts: on, and the rule meets its minimum. */
export function delivers(target: RoutingTarget, rule: Pick<RoutingRule, 'severity'>): boolean {
  return target.enabled && severityMeetsMin(rule.severity, target.minSeverity)
}

/** Agent-channel destinations route alerts but are not managed on this page. */
export function isShownTarget(target: RoutingTarget): boolean {
  return target.targetType !== CHANNEL_TARGET_TYPE
}

export type Suggestion = {
  target: RoutingTarget
  /** Rules that already list it. */
  usedBy: number
  /** All rules. */
  ruleCount: number
}

export type Gap =
  /** Enabled rules at this severity that list no destination we know of. */
  | { kind: 'no-destination'; rules: RoutingRule[]; fix?: Suggestion }
  /** Every destination the rule lists is on but takes a higher severity only. */
  | { kind: 'below-minimum'; rule: RoutingRule; targets: RoutingTarget[]; fix?: Suggestion }
  /** Every destination the rule lists is off. */
  | { kind: 'destinations-off'; rule: RoutingRule; targets: RoutingTarget[]; turnOn?: RoutingTarget; fix?: Suggestion }
  /** Some are off, the rest take a higher severity only. */
  | { kind: 'mixed'; rule: RoutingRule; targets: RoutingTarget[]; fix?: Suggestion }

export type SeverityRow = {
  severity: number
  /** Enabled rules at this severity. */
  ruleCount: number
  /** Rules at this severity that are switched off (they never fire). */
  offRuleCount: number
  /** Shown destinations that take at least one enabled rule of this severity. */
  receivers: RoutingTarget[]
  /** Agent-channel destinations that take this severity (counted, not shown). */
  channelReceivers: number
  /** The newest event at this severity among the events read. */
  lastFiredAt?: Date
  gaps: Gap[]
}

export type Routing = {
  /** Destinations this page shows (agent channels left out). */
  destinations: RoutingTarget[]
  rows: SeverityRow[]
  /** Enabled rules that reach no destination. */
  unroutedCount: number
  /** Shown destinations no rule lists. */
  unused: RoutingTarget[]
  enabledRuleCount: number
}

function newest(dates: (Date | undefined)[]): Date | undefined {
  let best: Date | undefined
  for (const d of dates) if (d && !Number.isNaN(d.getTime()) && (!best || d > best)) best = d
  return best
}

/**
 * The destination to offer for rules at this severity: a shown destination
 * that would take them, preferring the one most rules already send to, so
 * the fix follows the team's own habit ("9 of your 12 rules already send
 * there"). Destinations the rule already lists are not offered.
 */
export function suggestDestination(
  rules: readonly RoutingRule[],
  targets: readonly RoutingTarget[],
  forRules: readonly RoutingRule[],
): Suggestion | undefined {
  if (forRules.length === 0) return undefined
  const listed = new Set(forRules.flatMap((r) => r.targetIds))
  const candidates = targets.filter(
    (t) => isShownTarget(t) && !listed.has(t.id) && forRules.every((r) => delivers(t, r)),
  )
  if (candidates.length === 0) return undefined
  const usedBy = (t: RoutingTarget) => rules.filter((r) => r.targetIds.includes(t.id)).length
  const best = [...candidates].sort((a, b) => usedBy(b) - usedBy(a) || a.name.localeCompare(b.name))[0]
  return { target: best, usedBy: usedBy(best), ruleCount: rules.length }
}

/** Why an enabled rule reaches nobody, or undefined when it reaches someone. */
function gapFor(
  rule: RoutingRule,
  byId: Map<string, RoutingTarget>,
): { kind: 'no-destination' } | { kind: 'below-minimum' | 'destinations-off' | 'mixed'; targets: RoutingTarget[] } | undefined {
  const listed = rule.targetIds.map((id) => byId.get(id)).filter((t): t is RoutingTarget => !!t)
  if (listed.some((t) => delivers(t, rule))) return undefined
  if (listed.length === 0) return { kind: 'no-destination' }
  const off = listed.filter((t) => !t.enabled)
  if (off.length === listed.length) return { kind: 'destinations-off', targets: listed }
  if (off.length === 0) return { kind: 'below-minimum', targets: listed }
  return { kind: 'mixed', targets: listed }
}

/** Is this enabled rule routed to at least one destination that would take it? */
export function isRouted(rule: RoutingRule, targets: readonly RoutingTarget[]): boolean {
  const byId = new Map(targets.map((t) => [t.id, t]))
  return !gapFor(rule, byId)
}

export function computeRouting(
  rules: readonly RoutingRule[],
  targets: readonly RoutingTarget[],
  events: readonly RoutingEvent[],
): Routing {
  const byId = new Map(targets.map((t) => [t.id, t]))
  const shown = targets.filter(isShownTarget)
  const enabledRules = rules.filter((r) => r.enabled)
  let unroutedCount = 0

  const rows = [SEVERITY.CRITICAL, SEVERITY.WARNING, SEVERITY.INFO].map((severity): SeverityRow => {
    const atLevel = rules.filter((r) => r.severity === severity)
    const on = atLevel.filter((r) => r.enabled)
    const receiving = new Map<string, RoutingTarget>()
    const noDestination: RoutingRule[] = []
    const gaps: Gap[] = []
    for (const rule of on) {
      for (const id of rule.targetIds) {
        const t = byId.get(id)
        if (t && delivers(t, rule)) receiving.set(t.id, t)
      }
      const gap = gapFor(rule, byId)
      if (!gap) continue
      unroutedCount++
      if (gap.kind === 'no-destination') {
        noDestination.push(rule)
        continue
      }
      const fix = suggestDestination(rules, targets, [rule])
      if (gap.kind === 'destinations-off') {
        // Turning one back on is the smallest fix when it would take the rule.
        const turnOn = gap.targets.find((t) => isShownTarget(t) && severityMeetsMin(rule.severity, t.minSeverity))
        gaps.push({ kind: 'destinations-off', rule, targets: gap.targets, turnOn, fix })
      } else {
        gaps.push({ kind: gap.kind, rule, targets: gap.targets, fix })
      }
    }
    if (noDestination.length > 0) {
      gaps.unshift({ kind: 'no-destination', rules: noDestination, fix: suggestDestination(rules, targets, noDestination) })
    }
    const all = [...receiving.values()]
    return {
      severity,
      ruleCount: on.length,
      offRuleCount: atLevel.length - on.length,
      receivers: all.filter(isShownTarget).sort((a, b) => a.name.localeCompare(b.name)),
      channelReceivers: all.filter((t) => !isShownTarget(t)).length,
      lastFiredAt: newest(events.filter((e) => e.severity === severity).map((e) => e.firedAt)),
      gaps,
    }
  })

  const listedAnywhere = new Set(rules.flatMap((r) => r.targetIds))
  return {
    destinations: shown,
    rows,
    unroutedCount,
    unused: shown.filter((t) => !listedAnywhere.has(t.id)),
    enabledRuleCount: enabledRules.length,
  }
}

export type DestinationDetail = {
  /** Rules that list this destination. */
  rules: RoutingRule[]
  /** Enabled rules that list it but sit under its minimum. */
  belowMinimum: RoutingRule[]
  /** The newest event among the rules that list it. */
  lastEvent?: { ruleName: string; firedAt: Date }
  /** Enabled rules for which this is the only destination that takes them. */
  onlyRouteFor: RoutingRule[]
}

/** What one destination is used for, for its inspect panel and delete check. */
export function destinationDetail(
  target: RoutingTarget,
  rules: readonly RoutingRule[],
  targets: readonly RoutingTarget[],
  events: readonly RoutingEvent[],
): DestinationDetail {
  const sending = rules.filter((r) => r.targetIds.includes(target.id))
  const ids = new Set(sending.map((r) => r.id))
  let lastEvent: DestinationDetail['lastEvent']
  for (const e of events) {
    if (!ids.has(e.alertRuleId) || !e.firedAt || Number.isNaN(e.firedAt.getTime())) continue
    if (!lastEvent || e.firedAt > lastEvent.firedAt) {
      const name = e.alertRuleName || sending.find((r) => r.id === e.alertRuleId)?.name || 'A rule'
      lastEvent = { ruleName: name, firedAt: e.firedAt }
    }
  }
  const others = targets.filter((t) => t.id !== target.id)
  return {
    rules: sending,
    belowMinimum: sending.filter((r) => r.enabled && !severityMeetsMin(r.severity, target.minSeverity)),
    lastEvent,
    onlyRouteFor: sending.filter((r) => r.enabled && delivers(target, r) && !isRouted(r, others)),
  }
}

/** Rules a new destination at this minimum would take, for the add panel. */
export function rulesForNewDestination(
  rules: readonly RoutingRule[],
  targets: readonly RoutingTarget[],
  minSeverity: number,
): { unrouted: RoutingRule[]; all: RoutingRule[] } {
  const takes = rules.filter((r) => severityMeetsMin(r.severity, minSeverity))
  return {
    unrouted: takes.filter((r) => r.enabled && !isRouted(r, targets)),
    all: takes,
  }
}
