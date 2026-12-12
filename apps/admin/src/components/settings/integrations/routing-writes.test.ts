import { describe, expect, it, vi } from 'vitest'
import { attachDestination, attachToRules, RoutingChangedError } from './routing-writes'

/** A fake alert API whose update REPLACES the set, as the gateway's does. */
function fakeApi(initial: Record<string, string[]>) {
  const store = new Map(Object.entries(initial).map(([k, v]) => [k, [...v]]))
  const read = vi.fn(async (id: string) => [...(store.get(id) ?? [])])
  const write = vi.fn(async (id: string, ids: string[]) => {
    if (ids.length > 0) store.set(id, [...ids])
    return [...(store.get(id) ?? [])]
  })
  return { store, io: { read, write }, read, write }
}

describe('attachDestination', () => {
  it('keeps every existing target, hidden agent channels and unknown ids included', async () => {
    const api = fakeApi({ r1: ['slack', 'agent-channel', 'not-on-this-page'] })
    expect(await attachDestination('r1', 'new', api.io)).toBe('attached')
    expect(api.write).toHaveBeenCalledWith('r1', ['slack', 'agent-channel', 'not-on-this-page', 'new'])
    expect(api.store.get('r1')).toEqual(['slack', 'agent-channel', 'not-on-this-page', 'new'])
  })

  it('never sends just the new id when the rule has targets', async () => {
    const api = fakeApi({ r1: ['a'] })
    await attachDestination('r1', 'b', api.io)
    for (const [, ids] of api.write.mock.calls) expect(ids).toContain('a')
  })

  it('reads the rule fresh, not from what the page cached', async () => {
    const api = fakeApi({ r1: ['a', 'added-elsewhere'] })
    await attachDestination('r1', 'b', api.io, ['a'])
    expect(api.store.get('r1')).toEqual(['a', 'added-elsewhere', 'b'])
  })

  it('does not write when the rule already lists the destination', async () => {
    const api = fakeApi({ r1: ['a', 'b'] })
    expect(await attachDestination('r1', 'b', api.io)).toBe('already')
    expect(api.write).not.toHaveBeenCalled()
  })

  it('stops when the fresh read lost destinations the page showed', async () => {
    // A read that failed quietly comes back empty; writing [new] would wipe the rule.
    const api = fakeApi({ r1: [] })
    await expect(attachDestination('r1', 'new', api.io, ['a', 'b'])).rejects.toBeInstanceOf(RoutingChangedError)
    expect(api.write).not.toHaveBeenCalled()
  })

  it('fails when the saved rule does not hold the full set', async () => {
    const api = fakeApi({ r1: ['a'] })
    api.write.mockResolvedValueOnce(['new'])
    await expect(attachDestination('r1', 'new', api.io)).rejects.toBeInstanceOf(RoutingChangedError)
  })

  it('links a rule with no destination to just the new one', async () => {
    const api = fakeApi({ r1: [] })
    await attachDestination('r1', 'new', api.io, [])
    expect(api.store.get('r1')).toEqual(['new'])
  })
})

describe('attachToRules', () => {
  it('keeps going past a failed rule and reports each one', async () => {
    const api = fakeApi({ r1: ['a'], r2: ['b'] })
    api.write.mockImplementationOnce(async (id: string, ids: string[]) => {
      api.store.set(id, [...ids])
      return ids
    })
    api.write.mockRejectedValueOnce(new Error('[unavailable] down'))
    const results = await attachToRules(['r1', 'r2'], 'new', api.io)
    expect(results.map((r) => r.ok)).toEqual([true, false])
    expect(api.store.get('r1')).toEqual(['a', 'new'])
    expect(api.store.get('r2')).toEqual(['b'])
  })

  it('a retry re-reads the failed rule and leaves the others alone', async () => {
    const api = fakeApi({ r1: ['a'], r2: ['b'] })
    api.write.mockImplementationOnce(async (id: string, ids: string[]) => {
      api.store.set(id, [...ids])
      return ids
    })
    api.write.mockRejectedValueOnce(new Error('[unavailable] down'))
    const first = await attachToRules(['r1', 'r2'], 'new', api.io)
    const failed = first.filter((r) => !r.ok).map((r) => r.ruleId)
    // Someone else adds a destination to r2 between the failure and the retry.
    api.store.set('r2', ['b', 'c'])
    api.read.mockClear()
    api.write.mockClear()
    const retry = await attachToRules(failed, 'new', api.io)
    expect(retry).toEqual([{ ruleId: 'r2', ok: true, outcome: 'attached' }])
    expect(api.read).toHaveBeenCalledTimes(1)
    expect(api.read).toHaveBeenCalledWith('r2')
    expect(api.store.get('r2')).toEqual(['b', 'c', 'new'])
    expect(api.store.get('r1')).toEqual(['a', 'new'])
  })
})
