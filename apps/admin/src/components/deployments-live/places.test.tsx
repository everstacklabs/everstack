// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DeploymentCard, DeploymentsOverview } from '@/server/hosting-deployments'

const identity = ['https://gw.test', 'org-1', 'user-1'] as const
vi.mock('@/hooks/use-hosting-capabilities', () => ({ useHostingIdentity: () => identity }))

const { placeFor, projectPlace, RecentRecorder, recordRecent, setProjectPin, setThingPin, thingPlace, useOpened, usePlaces, useThingPinned, PINS_MAX, RECENTS_MAX } = await import('./places')
const { DeploymentsPages } = await import('@/lib/hosting-redesign')

const PLACES = 'deployments-places:' + JSON.stringify(identity)
const STARS = 'hosting-favourites:' + JSON.stringify(identity)
const shop = { id: 'p-shop', slug: 'shop', name: 'shop' }
const storefront: DeploymentCard = { group: 'needs_you', rule: 'failing', thing: { kind: 'app', id: 'sf', name: 'Storefront', project: shop, image: 'node', framework: 'next' } }
const orders: DeploymentCard = { group: 'quiet', status: 'ready', thing: { kind: 'postgres', id: 'orders', name: 'orders', project: shop } }
const hidden: DeploymentCard = { group: 'quiet', restricted: true, thing: { kind: 'sandbox', id: 'private-box', name: 'private-box' } }
const overview = (cards: DeploymentCard[]): DeploymentsOverview => ({ now: '2026-12-18T14:00:00Z', since: '2026-12-17T14:00:00Z', cards })

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>

beforeEach(() => {
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
  })
  client = new QueryClient()
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('placeFor', () => {
  it('names the thing a page belongs to, with the fixed page word', () => {
    expect(placeFor('/hosting/apps/sf', [storefront])).toMatchObject({ kind: 'app', id: 'sf', name: 'Storefront', to: '/hosting/apps/sf', suffix: undefined })
    expect(placeFor('/hosting/apps/sf/logs', [storefront])?.suffix).toBe('Logs')
    expect(placeFor('/deployments/sandboxes/sf/terminal', [storefront])).toMatchObject({ id: 'sf', suffix: 'Terminal' })
    expect(placeFor('/hosting/apps/sf/anything', [storefront])?.suffix).toBeUndefined()
  })

  it('opens a project from its pages and borrows its app logo', () => {
    expect(placeFor('/hosting/shop/production/logs', [orders, storefront])).toEqual({
      kind: 'project', id: 'p-shop', name: 'shop', to: '/hosting/shop/production', mark: { kind: 'app', image: 'node', framework: 'next' },
    })
  })

  it('records nothing for a private machine, a list page or an unknown thing', () => {
    expect(placeFor('/deployments/sandboxes/private-box', [hidden])).toBeUndefined()
    expect(placeFor('/hosting/apps', [storefront])).toBeUndefined()
    expect(placeFor('/hosting/apps/other', [storefront])).toBeUndefined()
    expect(placeFor('/hosting/elsewhere', [storefront])).toBeUndefined()
  })
})

describe('Recent', () => {
  it('puts the newest first, once, and keeps the last few', () => {
    for (let i = 0; i < RECENTS_MAX + 3; i++) recordRecent(identity, { kind: 'sandbox', id: 's' + i, name: 's' + i, to: '/deployments/sandboxes/s' + i })
    recordRecent(identity, { kind: 'sandbox', id: 's5', name: 's5', to: '/deployments/sandboxes/s5', suffix: 'Logs' })
    const { result } = renderHook(() => usePlaces(), { wrapper })
    expect(result.current.recents.map((p) => p.id)).toEqual(['s5', 's10', 's9', 's8', 's7', 's6', 's4', 's3'])
    expect(result.current.recents[0].suffix).toBe('Logs')
  })

  it('drops stored entries that would leave the console', () => {
    localStorage.setItem(PLACES, JSON.stringify({ recents: [
      { kind: 'app', id: 'a', name: 'a', to: '//evil.test/x' },
      { kind: 'app', id: 'b', name: 'b', to: 'https://evil.test' },
      { kind: 'app', id: 'c', name: 'c', to: '/hosting/apps/c' },
    ], pins: 'nope' }))
    const { result } = renderHook(() => usePlaces(), { wrapper })
    expect(result.current.recents.map((p) => p.id)).toEqual(['c'])
    expect(result.current.pins).toEqual([])
  })
})

describe('Pinned', () => {
  it('keeps a starred project on every page once the entry has named it', () => {
    localStorage.setItem(STARS, JSON.stringify(['p-shop']))
    client.setQueryData(['deployments-overview', ...identity, '24h'], overview([storefront, orders]))
    const first = renderHook(() => usePlaces(), { wrapper })
    expect(first.result.current.pins).toMatchObject([{ kind: 'project', id: 'p-shop', name: 'shop', tone: 'bad', mark: { framework: 'next' } }])
    first.unmount()

    // Another page, loaded fresh: no overview in the cache.
    client = new QueryClient()
    const later = renderHook(() => usePlaces(), { wrapper })
    expect(later.result.current.pins).toMatchObject([{ kind: 'project', id: 'p-shop', name: 'shop', to: '/hosting/shop/production', mark: { framework: 'next' } }])
    expect(later.result.current.pins[0].tone).toBeUndefined()
  })

  it('gives a project the logo its own page draws: its first app or worker by id, however they are doing', () => {
    const app = (id: string, framework: string, extra: Partial<DeploymentCard> = {}): DeploymentCard => ({ group: 'quiet', thing: { kind: 'app', id, name: id, project: shop, framework }, ...extra })
    const worker: DeploymentCard = { group: 'needs_you', rule: 'release_failed', thing: { kind: 'worker', id: 'a-worker', name: 'w', project: shop, framework: 'python' } }
    const first = app('b', 'vite')
    const served = app('c', 'astro', { release: { id: 'r', at: '2026-12-18T10:00:00Z' } })
    const broken = app('d', 'next', { group: 'needs_you', rule: 'failing' })
    const mark = (cards: DeploymentCard[]) => placeFor('/hosting/shop/production', cards)?.mark?.framework
    expect(mark([orders, broken, served, first, worker])).toBe('python')
    expect(mark([orders, broken, served, first])).toBe('vite')
    // The logo holds still while an app fails, recovers or goes live.
    expect(mark([orders, { ...first, group: 'needs_you', rule: 'failing' }, { ...broken, group: 'quiet', rule: undefined }])).toBe('vite')
    expect(placeFor('/hosting/shop/production', [orders])?.mark?.kind).toBe('postgres')
  })

  it('keeps a project logo while the order of its cards changes', () => {
    const docsApp: DeploymentCard = { group: 'changed', rule: 'shipped', thing: { kind: 'app', id: 'zz-docs', name: 'docs', project: shop, image: 'node', framework: 'vite' } }
    const busy = placeFor('/hosting/shop/production', [storefront, docsApp, orders])
    const calm = placeFor('/hosting/shop/production', [docsApp, orders, { ...storefront, group: 'quiet' }])
    expect(busy?.mark).toEqual({ kind: 'app', image: 'node', framework: 'next' })
    expect(calm?.mark).toEqual(busy?.mark)
  })

  it('shows a star the overview cannot name only once it was stored, and unpins with the star', () => {
    localStorage.setItem(STARS, JSON.stringify(['p-x']))
    const { result } = renderHook(() => usePlaces(), { wrapper })
    expect(result.current.pins).toEqual([])
    act(() => setProjectPin(identity, { id: 'p-x', slug: 'x', name: 'x' }, true))
    expect(result.current.pins.map((p) => p.name)).toEqual(['x'])
    act(() => setProjectPin(identity, { id: 'p-x', slug: 'x', name: 'x' }, false))
    expect(result.current.pins).toEqual([])
  })
})

describe('old and new addresses', () => {
  const placed: DeploymentCard = { ...storefront, thing: { ...storefront.thing, environment_id: 'e1' } }
  const OLD = '/hosting/apps/sf', NEW = '/deployments/projects/shop/e1/services/sf'
  const on = (pages: boolean) => ({ children }: { children: ReactNode }) => wrapper({ children: <DeploymentsPages value={pages}>{children}</DeploymentsPages> })
  const recents = (pages: boolean) => renderHook(() => usePlaces(), { wrapper: on(pages) }).result.current.recents

  it('keeps one entry for a thing opened through both, at the word opened last', async () => {
    client.setQueryData(['deployments-overview', ...identity, '24h'], overview([placed]))
    renderHook(() => RecentRecorder({ pathname: OLD + '/logs' }), { wrapper: on(true) })
    await waitFor(() => expect(recents(true)).toMatchObject([{ id: 'sf', to: NEW, suffix: 'Logs' }]))
    renderHook(() => useOpened(thingPlace(placed, true, 'Metrics')), { wrapper: on(true) })
    await waitFor(() => expect(recents(true)).toMatchObject([{ id: 'sf', to: NEW, suffix: 'Metrics' }]))
    expect(recents(true)).toHaveLength(1)
    // And a project: its own page, then master's.
    renderHook(() => useOpened(projectPlace(shop, [placed], 'Logs')), { wrapper: on(true) })
    renderHook(() => RecentRecorder({ pathname: '/hosting/shop/production' }), { wrapper: on(true) })
    await waitFor(() => expect(recents(true).map((p) => [p.kind, p.to, p.suffix])).toEqual([
      ['project', '/deployments/projects/shop/production', undefined], ['app', NEW, 'Metrics'],
    ]))
  })

  it('a stored old address opens the new page once the switch is on, as soon as the thing is read', () => {
    localStorage.setItem(PLACES, JSON.stringify({ pins: [], recents: [
      { kind: 'app', id: 'sf', name: 'Storefront', to: OLD }, { kind: 'project', id: 'p-shop', name: 'shop', to: '/hosting/shop/production' },
    ] }))
    expect(recents(true).map((p) => p.to)).toEqual([OLD, '/deployments/projects/shop/production'])
    client.setQueryData(['deployments-overview', ...identity, '24h'], overview([placed]))
    expect(recents(true).map((p) => p.to)).toEqual([NEW, '/deployments/projects/shop/production'])
    expect(recents(false).map((p) => p.to)).toEqual([OLD, '/hosting/shop/production'])
  })

  it('a place stored on a new page opens master’s address once the switch is off', () => {
    recordRecent(identity, thingPlace(placed, true, 'Logs'))
    expect(setThingPin(identity, thingPlace(placed, true), true)).toBe('ok')
    expect(recents(true).map((p) => p.to)).toEqual([NEW])
    expect(recents(false).map((p) => p.to)).toEqual([OLD])
    const pins = renderHook(() => usePlaces(), { wrapper: on(false) }).result.current.pins
    expect(pins.map((p) => p.to)).toEqual([OLD])
  })

  it('stores with the switch off exactly what it did before there were new pages', () => {
    recordRecent(identity, placeFor(OLD + '/logs', [placed])!)
    expect(localStorage.getItem(PLACES)).toBe(JSON.stringify({
      recents: [{ kind: 'app', id: 'sf', name: 'Storefront', to: OLD, suffix: 'Logs', mark: { kind: 'app', image: 'node', framework: 'next' } }], pins: [],
    }))
  })

  it('drops a stored page that would leave the console', () => {
    localStorage.setItem(PLACES, JSON.stringify({ pins: [], recents: [{ kind: 'app', id: 'sf', name: 'x', to: OLD, page: '//evil.test' }] }))
    expect(recents(true)).toEqual([])
  })

  it('pins a thing beside the stars, once, up to the cap', () => {
    const thing = (id: string) => thingPlace({ group: 'quiet', thing: { kind: 'sandbox', id, name: id } }, true)
    for (let i = 0; i < PINS_MAX; i++) expect(setThingPin(identity, thing('s' + i), true)).toBe('ok')
    expect(setThingPin(identity, thing('s0'), true)).toBe('ok')
    expect(setThingPin(identity, thing('late'), true)).toBe('full')
    const { result } = renderHook(() => useThingPinned(thing('late')), { wrapper: on(true) })
    expect(result.current).toBe(false)
    act(() => { setThingPin(identity, thing('s3'), false); setThingPin(identity, thing('late'), true) })
    expect(result.current).toBe(true)
  })
})
