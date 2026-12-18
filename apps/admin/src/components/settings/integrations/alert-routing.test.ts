import { describe, expect, it } from 'vitest'
import {
  CHANNEL_TARGET_TYPE,
  SEVERITY,
  computeRouting,
  destinationDetail,
  rulesForNewDestination,
  severityMeetsMin,
  type RoutingRule,
  type RoutingTarget,
} from './alert-routing'

const { CRITICAL, WARNING, INFO } = SEVERITY
const SLACK = 4
const PAGERDUTY = 7
const WEBHOOK = 2

const target = (id: string, minSeverity: number, extra: Partial<RoutingTarget> = {}): RoutingTarget => ({
  id, name: id, targetType: SLACK, minSeverity, enabled: true, ...extra,
})
const rule = (id: string, severity: number, targetIds: string[], extra: Partial<RoutingRule> = {}): RoutingRule => ({
  id, name: id, severity, enabled: true, targetIds, ...extra,
})

describe('severityMeetsMin', () => {
  it('ranks critical above warning above info, though the enum counts the other way', () => {
    expect(severityMeetsMin(CRITICAL, WARNING)).toBe(true)
    expect(severityMeetsMin(WARNING, CRITICAL)).toBe(false)
    expect(severityMeetsMin(INFO, WARNING)).toBe(false)
    expect(severityMeetsMin(INFO, INFO)).toBe(true)
  })
  it('lets everything through an unknown minimum, as the server does', () => {
    expect(severityMeetsMin(INFO, 0)).toBe(true)
  })
})

describe('computeRouting', () => {
  const oncall = target('oncall', CRITICAL, { targetType: PAGERDUTY })
  const prod = target('prod', WARNING)
  const leads = target('leads', WARNING)
  const hook = target('hook', INFO, { targetType: WEBHOOK, enabled: false })
  const channel = target('channel', INFO, { targetType: CHANNEL_TARGET_TYPE })
  const targets = [oncall, prod, leads, hook, channel]

  const rules = [
    rule('down', CRITICAL, ['oncall', 'prod']),
    rule('errors', WARNING, ['prod', 'leads']),
    rule('errors2', WARNING, ['prod']),
    rule('eval', WARNING, []),
    rule('spend', WARNING, []),
    rule('p95', WARNING, ['oncall']),
    rule('quiet', WARNING, ['hook']),
    rule('mixed', WARNING, ['oncall', 'hook']),
    rule('bot', INFO, ['channel']),
    rule('off', CRITICAL, [], { enabled: false }),
  ]
  const r = computeRouting(rules, targets, [
    { alertRuleId: 'down', severity: CRITICAL, firedAt: new Date('2026-12-01T00:00:00Z') },
    { alertRuleId: 'down', severity: CRITICAL, firedAt: new Date('2026-12-05T00:00:00Z') },
    { alertRuleId: 'errors', severity: WARNING, firedAt: new Date('2026-12-10T00:00:00Z') },
  ])
  const [critical, warning, info] = r.rows

  it('draws one row per severity, info included even when only an agent channel takes it', () => {
    expect(r.rows.map((row) => row.severity)).toEqual([CRITICAL, WARNING, INFO])
    expect(info.receivers).toEqual([])
    expect(info.channelReceivers).toBe(1)
    expect(info.gaps).toEqual([])
  })

  it('counts enabled rules and leaves the switched-off ones aside', () => {
    expect(critical.ruleCount).toBe(1)
    expect(critical.offRuleCount).toBe(1)
    expect(critical.gaps).toEqual([])
  })

  it('lists who hears about each level', () => {
    expect(critical.receivers.map((t) => t.id)).toEqual(['oncall', 'prod'])
    expect(warning.receivers.map((t) => t.id)).toEqual(['leads', 'prod'])
  })

  it('takes the newest firing per level', () => {
    expect(critical.lastFiredAt?.toISOString()).toBe('2026-12-05T00:00:00.000Z')
    expect(info.lastFiredAt).toBeUndefined()
  })

  it('groups rules with no destination and suggests the destination most rules use', () => {
    const gap = warning.gaps[0]
    expect(gap.kind).toBe('no-destination')
    if (gap.kind !== 'no-destination') return
    expect(gap.rules.map((x) => x.id)).toEqual(['eval', 'spend'])
    expect(gap.fix?.target.id).toBe('prod')
    expect(gap.fix?.usedBy).toBe(3)
    expect(gap.fix?.ruleCount).toBe(rules.length)
  })

  it('names a rule under its only destination’s minimum, and never suggests a destination that would skip it', () => {
    const gap = warning.gaps.find((g) => g.kind === 'below-minimum')
    expect(gap && 'rule' in gap && gap.rule.id).toBe('p95')
    expect(gap?.fix?.target.id).toBe('prod')
    expect(gap?.fix?.target.id).not.toBe('oncall')
  })

  it('offers to turn a switched-off destination back on', () => {
    const gap = warning.gaps.find((g) => g.kind === 'destinations-off')
    expect(gap?.kind === 'destinations-off' && gap.turnOn?.id).toBe('hook')
  })

  it('reads off plus too-strict as mixed', () => {
    expect(warning.gaps.find((g) => g.kind === 'mixed' && g.rule.id === 'mixed')).toBeTruthy()
  })

  it('counts unrouted enabled rules once each', () => {
    expect(r.unroutedCount).toBe(5)
  })

  it('leaves agent channels out of the destinations shown and the unused list', () => {
    expect(r.destinations.map((t) => t.id)).toEqual(['oncall', 'prod', 'leads', 'hook'])
    expect(r.unused).toEqual([])
    const lonely = target('lonely', INFO)
    expect(computeRouting(rules, [...targets, lonely], []).unused.map((t) => t.id)).toEqual(['lonely'])
  })

  it('treats an id no destination matches as no destination', () => {
    const out = computeRouting([rule('ghost', WARNING, ['deleted'])], [prod], [])
    expect(out.rows[1].gaps[0].kind).toBe('no-destination')
  })

  it('offers no fix when nothing would take the rule', () => {
    const out = computeRouting([rule('a', INFO, [])], [oncall], [])
    const gap = out.rows[2].gaps[0]
    expect(gap.kind).toBe('no-destination')
    expect(gap.fix).toBeUndefined()
  })
})

describe('destinationDetail', () => {
  const oncall = target('oncall', CRITICAL)
  const prod = target('prod', WARNING)
  const rules = [
    rule('down', CRITICAL, ['oncall']),
    rule('both', CRITICAL, ['oncall', 'prod']),
    rule('p95', WARNING, ['oncall']),
  ]
  it('counts the rules sending here and those under its minimum', () => {
    const d = destinationDetail(oncall, rules, [oncall, prod], [
      { alertRuleId: 'down', alertRuleName: 'Down', severity: CRITICAL, firedAt: new Date('2026-12-01T00:00:00Z') },
      { alertRuleId: 'other', severity: CRITICAL, firedAt: new Date('2026-12-09T00:00:00Z') },
    ])
    expect(d.rules.map((x) => x.id)).toEqual(['down', 'both', 'p95'])
    expect(d.belowMinimum.map((x) => x.id)).toEqual(['p95'])
    expect(d.lastEvent?.ruleName).toBe('Down')
  })
  it('names the rules that lose their only route if it goes', () => {
    expect(destinationDetail(oncall, rules, [oncall, prod], []).onlyRouteFor.map((x) => x.id)).toEqual(['down'])
  })
})

describe('rulesForNewDestination', () => {
  it('offers the unrouted rules the new destination would take', () => {
    const prod = target('prod', CRITICAL)
    const rules = [rule('a', WARNING, []), rule('b', INFO, []), rule('c', CRITICAL, ['prod']), rule('d', WARNING, [], { enabled: false })]
    const out = rulesForNewDestination(rules, [prod], WARNING)
    expect(out.unrouted.map((x) => x.id)).toEqual(['a'])
    expect(out.all.map((x) => x.id)).toEqual(['a', 'c', 'd'])
  })
})
