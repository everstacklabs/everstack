import { beforeEach, describe, expect, it } from 'vitest'
import { PLAYED_KEY_PREFIX, planMoments, readPlayed, resetPlayedMemory, writePlayed } from './played'

function fakeStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial))
  return {
    data,
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => void data.set(k, v),
  }
}

const throwing = {
  getItem: () => {
    throw new Error('blocked')
  },
  setItem: () => {
    throw new Error('blocked')
  },
}

const input = (done: string[], backfilled: string[] = [], firstAt: Record<string, number> = {}) => ({
  done: new Set(done),
  backfilled: new Set(backfilled),
  firstAt,
})

beforeEach(() => resetPlayedMemory())

describe('planMoments', () => {
  it('plays nothing on a browser with no record, and records what it saw', () => {
    const plan = planMoments(input(['r1', 'r2', 's1']), null)
    expect(plan.play).toEqual([])
    expect(plan.silent.sort()).toEqual(['r1', 'r2', 's1'])
    expect([...plan.played].sort()).toEqual(['r1', 'r2', 's1'])
  })

  it('plays a newly completed milestone once', () => {
    const first = planMoments(input(['r1', 'r2']), new Set(['r1']))
    expect(first.play).toEqual(['r2'])
    expect(first.silent).toEqual([])
    const again = planMoments(input(['r1', 'r2']), first.played)
    expect(again.play).toEqual([])
    expect(again.silent).toEqual([])
  })

  it('lights backfilled milestones without a moment', () => {
    const plan = planMoments(input(['r1', 's1', 'a1'], ['s1', 'a1']), new Set(['r1']))
    expect(plan.play).toEqual([])
    expect(plan.silent.sort()).toEqual(['a1', 's1'])
    expect(plan.played.has('s1')).toBe(true)
  })

  it('plays several in the order they happened', () => {
    const plan = planMoments(input(['a1', 't1', 's1'], [], { a1: 300, t1: 100, s1: 200 }), new Set())
    expect(plan.play).toEqual(['t1', 's1', 'a1'])
  })

  it('treats an empty record as a record: a brand new tenant plays its first step', () => {
    expect(planMoments(input(['r1']), new Set()).play).toEqual(['r1'])
  })
})

describe('the played record', () => {
  it('is kept per tenant', () => {
    const storage = fakeStorage()
    writePlayed('org_a', new Set(['r2', 'r1']), storage)
    resetPlayedMemory()
    expect(storage.data.get(PLAYED_KEY_PREFIX + 'org_a')).toBe('["r1","r2"]')
    expect([...(readPlayed('org_a', storage) ?? [])]).toEqual(['r1', 'r2'])
    expect(readPlayed('org_b', storage)).toBeNull()
  })

  it('survives storage that throws, for the life of the page', () => {
    expect(readPlayed('org_a', throwing)).toBeNull()
    expect(() => writePlayed('org_a', new Set(['r1']), throwing)).not.toThrow()
    expect([...(readPlayed('org_a', throwing) ?? [])]).toEqual(['r1'])
  })

  it('reads a damaged record as no record', () => {
    const storage = fakeStorage({ [PLAYED_KEY_PREFIX + 'org_a']: '{not json' })
    expect(readPlayed('org_a', storage)).toBeNull()
    const wrong = fakeStorage({ [PLAYED_KEY_PREFIX + 'org_a']: '{"r1":true}' })
    expect(readPlayed('org_a', wrong)).toBeNull()
  })

  it('works with no storage at all', () => {
    expect(readPlayed('org_a', null)).toBeNull()
    writePlayed('org_a', new Set(['t1']), null)
    expect([...(readPlayed('org_a', null) ?? [])]).toEqual(['t1'])
  })

  it('a full round trip plays a milestone exactly once across reloads', () => {
    const storage = fakeStorage()
    // First visit: nothing done yet, so an empty record is written.
    writePlayed('org_a', planMoments(input([]), readPlayed('org_a', storage)).played, storage)
    // r1 lands.
    const plan = planMoments(input(['r1']), readPlayed('org_a', storage))
    expect(plan.play).toEqual(['r1'])
    writePlayed('org_a', plan.played, storage)
    // Reload.
    resetPlayedMemory()
    expect(planMoments(input(['r1']), readPlayed('org_a', storage)).play).toEqual([])
  })
})
