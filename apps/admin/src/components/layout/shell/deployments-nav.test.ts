import { describe, expect, it } from 'vitest'
import { activeTab, buildProducts, holdFrom, productForPath, rememberedSlot, slotValue } from './products'
import { deploymentsPageCount } from './deployments-counts'

const flags = { guardrails: true, customDomain: true, catalog: true, canManageBilling: true, badges: {} }
const serialise = (value: unknown) => JSON.stringify(value, (_key, v) => (typeof v === 'function' || v?.$$typeof ? 'fn' : v))

describe('Deployments nav', () => {
  it('leaves the console untouched without the switch', () => {
    for (const hostingRedesign of [false, true]) {
      const unset = buildProducts({ ...flags, hostingRedesign })
      expect(serialise(buildProducts({ ...flags, hostingRedesign, deploymentsNav: false }))).toBe(serialise(unset))
      expect(unset.products.map((p) => p.id)).toEqual([
        'observability', 'gateway', 'evaluations', 'agents', ...(hostingRedesign ? ['hosting'] : []),
        'sandboxes', 'functions', 'memory',
      ])
      const all = [...unset.products, unset.settings]
      for (const [path, owner] of [
        ['/deployments/projects', 'agents'], ['/deployments', 'agents'], ['/storage/overview', 'sandboxes'],
        ['/sites/docs', 'sandboxes'], ['/deployments/functions', 'functions'],
        ['/hosting/shop/production', hostingRedesign ? 'hosting' : null],
      ] as const) {
        expect(productForPath(all, path)?.id ?? null, path).toBe(owner)
      }
    }
  })

  it('makes Deployments one product with equal items', () => {
    const { products, settings } = buildProducts({ ...flags, hostingRedesign: true, deploymentsNav: true })
    expect(products.map((p) => p.id)).toEqual(['observability', 'gateway', 'evaluations', 'agents', 'deployments', 'memory'])
    const deployments = products.find((p) => p.id === 'deployments')!
    expect(deployments.pages.map((p) => [p.label, p.href])).toEqual([
      ['Live', '/deployments'], ['Projects', '/deployments/projects'], ['Sandboxes', '/deployments/sandboxes'],
      ['Functions', '/deployments/functions'], ['Sites', '/sites'], ['Storage', '/storage/overview'],
    ])
    const all = [...products, settings]
    for (const [path, tab] of [
      ['/deployments', '/deployments'],
      ['/deployments/projects', '/deployments/projects'],
      ['/hosting/shop/production', null],
      ['/hosting/apps/box-1', null],
      ['/deployments/sandboxes/box-1/logs', '/deployments/sandboxes'],
      ['/storage/overview', '/storage/overview'],
      ['/sites/docs', '/sites'],
    ] as const) {
      const product = productForPath(all, path)
      expect(product?.id, path).toBe('deployments')
      expect(activeTab(product, path)?.href ?? null, path).toBe(tab)
    }
    // Studio and the agent pages stay with Agents.
    expect(productForPath(all, '/deployments/studio')?.id).toBe('agents')
    expect(productForPath(all, '/deployments/agents/a-1')?.id).toBe('agents')
  })

  it('shows Needs you first, then the count, and nothing for an unreadable kind', () => {
    const counts = { items: { projects: { count: 2, needs_you: 1 }, sandboxes: { count: 4, needs_you: 0 }, storage: { count: 0 } }, needs_you: 1 }
    expect(deploymentsPageCount('/deployments', counts)).toEqual({ n: 1, needsYou: true })
    expect(deploymentsPageCount('/deployments/projects', counts)).toEqual({ n: 1, needsYou: true })
    expect(deploymentsPageCount('/deployments/sandboxes', counts)).toEqual({ n: 4, needsYou: false })
    expect(deploymentsPageCount('/storage/overview', counts)).toBeUndefined()
    expect(deploymentsPageCount('/sites', counts)).toBeUndefined()
    expect(deploymentsPageCount('/deployments/functions', counts)).toBeUndefined()
    expect(deploymentsPageCount('/deployments', { items: {}, needs_you: 0 })).toBeUndefined()
    expect(deploymentsPageCount('/deployments/projects', undefined)).toBeUndefined()
  })

  it('holds every row from the first one the nav would replace, only until it is known', () => {
    for (const hostingRedesign of [false, true]) {
      const { products } = buildProducts({ ...flags, hostingRedesign })
      const from = holdFrom(products, undefined)
      expect(products.slice(0, from).map((p) => p.id)).toEqual(['observability', 'gateway', 'evaluations', 'agents'])
      // Rows above the hold are the same rows, at the same places, either way.
      const on = buildProducts({ ...flags, hostingRedesign: true, deploymentsNav: true }).products
      expect(on.slice(0, from).map((p) => p.id)).toEqual(products.slice(0, from).map((p) => p.id))
      expect(holdFrom(products, 'none')).toBeUndefined()
      expect(holdFrom(products, 'hosting')).toBeUndefined()
      expect(holdFrom(on, 'deployments')).toBeUndefined()
    }
    expect(holdFrom([{ id: 'observability' }], undefined)).toBeUndefined()
  })

  it('holds at least as many rows as either answer draws, when drawn from the longest list', () => {
    const longest = buildProducts({ ...flags, hostingRedesign: true }).products
    const held = longest.length - holdFrom(longest, undefined)!
    for (const f of [{}, { hostingRedesign: true }, { hostingRedesign: true, deploymentsNav: true }]) {
      const { products } = buildProducts({ ...flags, ...f })
      expect(products.length - holdFrom(longest, undefined)!).toBeLessThanOrEqual(held)
    }
  })

  it('reads the remembered answer, and nothing else, as known', () => {
    expect(rememberedSlot('1')).toBe('deployments')
    expect(rememberedSlot('h')).toBe('hosting')
    expect(rememberedSlot('0')).toBe('none')
    for (const raw of [null, '', 'true', '2']) expect(rememberedSlot(raw)).toBeUndefined()
    for (const slot of ['deployments', 'hosting', 'none'] as const) expect(rememberedSlot(slotValue(slot))).toBe(slot)
  })
})
