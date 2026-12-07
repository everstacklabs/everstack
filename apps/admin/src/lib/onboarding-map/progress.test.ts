import { describe, expect, it } from 'vitest'
import {
  agentClientLabel,
  allLit,
  buildProgress,
  clockLabel,
  countLit,
  elapsedMs,
  formatClock,
  nextStep,
  suggestTrack,
  trackOf,
} from './progress'

const STEPS = ['agent_connected', 'r1', 'r2', 'r3', 't1', 't2', 't3', 's1', 's2', 's3', 'a1', 'a2', 'a3']
const T0 = 1_800_000_000_000

const at = (id: string, seconds: number, extra: { backfilled?: boolean; client?: string } = {}) => ({
  id,
  firstAtMs: T0 + seconds * 1000,
  backfilled: extra.backfilled ?? false,
  client: extra.client ?? '',
})

describe('buildProgress', () => {
  it('groups the server steps into four tracks and keeps agent_connected out of them', () => {
    const p = buildProgress({ steps: STEPS, milestones: [] })
    expect(p.steps).toHaveLength(12)
    expect(p.steps).not.toContain('agent_connected')
    expect(p.tracks.map((t) => t.id)).toEqual(['route', 'trace', 'sand', 'agent'])
    expect(p.tracks.map((t) => t.name)).toEqual(['Route calls', 'Trace your app', 'Run code', 'Build an agent'])
    expect(p.tracks.map((t) => t.steps)).toEqual([
      ['r1', 'r2', 'r3'],
      ['t1', 't2', 't3'],
      ['s1', 's2', 's3'],
      ['a1', 'a2', 'a3'],
    ])
  })

  it('follows the server when an edition drops a step', () => {
    const p = buildProgress({ steps: STEPS.filter((s) => s !== 't3'), milestones: [] })
    expect(p.steps).toHaveLength(11)
    expect(p.tracks.find((t) => t.id === 'trace')?.steps).toEqual(['t1', 't2'])
  })

  it('ignores step ids it has no track for', () => {
    const p = buildProgress({ steps: [...STEPS, 'x9', 'billing'], milestones: [] })
    expect(p.steps).toHaveLength(12)
    expect(trackOf('x9')).toBeNull()
  })

  it('reads milestones: done, backfilled, times and the agent client', () => {
    const p = buildProgress({
      steps: STEPS,
      milestones: [
        at('r1', 0),
        at('s1', 30, { backfilled: true }),
        at('agent_connected', 40, { client: 'claude-code' }),
        { id: 'a1', backfilled: false, client: '' },
      ],
    })
    expect([...p.done].sort()).toEqual(['a1', 'agent_connected', 'r1', 's1'])
    expect([...p.backfilled]).toEqual(['s1'])
    expect(p.firstAt.r1).toBe(T0)
    expect(p.firstAt.a1).toBeUndefined()
    expect(p.agentClient).toBe('claude-code')
  })
})

describe('what the map shows from progress', () => {
  const p = buildProgress({ steps: STEPS, milestones: [at('r1', 0), at('r2', 61), at('s1', 95)] })

  it('counts lit steps, never agent_connected', () => {
    const lit = new Set([...p.done, 'agent_connected'])
    expect(countLit(p.steps, lit)).toBe(3)
    expect(allLit(p, lit)).toBe(false)
    expect(allLit(p, new Set(p.steps))).toBe(true)
  })

  it('is not complete while there are no steps at all', () => {
    expect(allLit(buildProgress({ steps: [], milestones: [] }), new Set())).toBe(false)
  })

  it('finds the next step of a track', () => {
    expect(nextStep(p.tracks[0], p.done)).toBe('r3')
    expect(nextStep(p.tracks[2], p.done)).toBe('s2')
    expect(nextStep(p.tracks[0], new Set(['r1', 'r2', 'r3']))).toBeNull()
  })

  it('suggests the first unfinished track that is not locked', () => {
    const lit = new Set(['r1', 'r2', 'r3', 't1', 't2', 't3', 's1', 's2', 's3'])
    expect(suggestTrack(p, p.done)).toBe('route')
    expect(suggestTrack(p, lit)).toBe('agent')
    expect(suggestTrack(p, new Set(['r1', 'r2', 'r3']), new Set(['trace'] as const))).toBe('sand')
    expect(suggestTrack(p, new Set(p.steps))).toBeNull()
  })
})

describe('the clock', () => {
  it('formats m:ss', () => {
    expect(formatClock(0)).toBe('0:00')
    expect(formatClock(61_900)).toBe('1:01')
    expect(formatClock(-5)).toBe('0:00')
    expect(formatClock(754_000)).toBe('12:34')
  })

  it('measures from the first lit step to the latest, on server times', () => {
    const p = buildProgress({ steps: STEPS, milestones: [at('s1', 95), at('r1', 0), at('r2', 61)] })
    expect(elapsedMs(p, p.done)).toBe(95_000)
    expect(clockLabel(p, p.done)).toBe('1:35')
    expect(clockLabel(p, p.done, 'r2')).toBe('1:01')
  })

  it('only counts what is lit on screen, not what is still queued', () => {
    const p = buildProgress({ steps: STEPS, milestones: [at('r1', 0), at('r2', 61), at('s1', 95)] })
    expect(clockLabel(p, new Set(['r1', 'r2']))).toBe('1:01')
    expect(clockLabel(p, new Set(['r1', 'r2']), 's1')).toBeNull()
  })

  it('has no answer when a lit step was backfilled or has no time', () => {
    const backfilled = buildProgress({
      steps: STEPS,
      milestones: [at('r1', 0, { backfilled: true }), at('r2', 61)],
    })
    expect(clockLabel(backfilled, backfilled.done)).toBeNull()
    const untimed = buildProgress({
      steps: STEPS,
      milestones: [at('r1', 0), { id: 'r2', backfilled: false, client: '' }],
    })
    expect(clockLabel(untimed, untimed.done)).toBeNull()
  })

  it('has no answer for nothing lit or a span of hours', () => {
    const p = buildProgress({ steps: STEPS, milestones: [at('r1', 0), at('r2', 3 * 3600)] })
    expect(clockLabel(p, new Set())).toBeNull()
    expect(clockLabel(p, p.done)).toBeNull()
  })

  it('does not let agent_connected move the clock', () => {
    const p = buildProgress({
      steps: STEPS,
      milestones: [at('agent_connected', -500), at('r1', 0), at('r2', 10)],
    })
    expect(clockLabel(p, p.done)).toBe('0:10')
  })
})

describe('agentClientLabel', () => {
  it('names the common clients and passes others through', () => {
    expect(agentClientLabel('claude-code')).toBe('Claude Code')
    expect(agentClientLabel('codex-mcp-client')).toBe('Codex')
    expect(agentClientLabel('Cursor')).toBe('Cursor')
    expect(agentClientLabel('claude-ai')).toBe('Claude')
    expect(agentClientLabel('zed')).toBe('zed')
    expect(agentClientLabel('  ')).toBe('Your coding agent')
    expect(agentClientLabel('x'.repeat(60)).length).toBe(28)
  })
})
