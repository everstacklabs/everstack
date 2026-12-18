// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DeploymentsPersonal, DeploymentsSettled } from '@/lib/hosting-redesign'
import type { ServerPlaces } from '@/server/hosting-deployments'

const identity = ['https://gw.test', 'org-1', 'user-1'] as const
vi.mock('@/hooks/use-hosting-capabilities', () => ({ useHostingIdentity: () => identity }))
const api = vi.hoisted(() => ({
  places: vi.fn<() => Promise<ServerPlaces>>(),
  write: vi.fn<(signal: AbortSignal, write: string, kind: string, id: string) => Promise<'ok' | 'gone' | 'full'>>(),
}))
vi.mock('@/server/hosting-deployments', async (load) => ({
  ...await load<typeof import('@/server/hosting-deployments')>(),
  deploymentsPlaces: () => api.places(),
  writePlace: (signal: AbortSignal, write: string, kind: string, id: string) => api.write(signal, write, kind, id),
}))

const { importLocalPlaces, recordRecent, usePlaces, placesKey } = await import('./places')

const PLACES = 'deployments-places:' + JSON.stringify(identity)
const STARS = 'hosting-favourites:' + JSON.stringify(identity)
const PAGES = 'deployments-place-pages:' + JSON.stringify(identity)
const SHAPE = 'deployments-places-shape:' + JSON.stringify(identity)

let storage: Map<string, string>
let client: QueryClient
const wrap = (personal: boolean, settled = true) => ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={client}>
    <DeploymentsSettled value={settled}><DeploymentsPersonal value={personal}>{children}</DeploymentsPersonal></DeploymentsSettled>
  </QueryClientProvider>
)

beforeEach(() => {
  storage = new Map()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  api.places.mockReset()
  api.write.mockReset()
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function seedLocal() {
  storage.set(STARS, JSON.stringify(['p-shop']))
  storage.set(PLACES, JSON.stringify({
    pins: [{ kind: 'project', id: 'p-shop', name: 'shop', to: '/hosting/shop/production' }, { kind: 'sandbox', id: 'box', name: 'box', to: '/deployments/sandboxes/box' }],
    recents: [
      { kind: 'app', id: 'sf', name: 'Storefront', to: '/hosting/apps/sf', suffix: 'Logs' },
      { kind: 'postgres', id: 'orders', name: 'orders', to: '/hosting/databases/orders' },
    ],
  }))
}

describe('the one-time import', () => {
  it('moves stars, pins and recents (oldest first), then clears the local copy', async () => {
    seedLocal()
    api.write.mockResolvedValue('ok')
    await expect(importLocalPlaces(client, identity)).resolves.toBe(true)
    expect(api.write.mock.calls.map((c) => c.slice(1).join(' '))).toEqual([
      'pin project p-shop', 'pin sandbox box', 'recent postgres orders', 'recent app sf',
    ])
    expect(storage.has(PLACES)).toBe(false)
    expect(storage.has(STARS)).toBe(false)
    // Only the fixed page word stays in the browser, never a name.
    expect(JSON.parse(storage.get(PAGES)!)).toEqual({ 'app/sf': 'Logs' })
    // Nothing is left, so a later load writes nothing.
    api.write.mockClear()
    await expect(importLocalPlaces(client, identity)).resolves.toBe(true)
    expect(api.write).not.toHaveBeenCalled()
  })

  it('counts a gone thing and a full pin list as answered', async () => {
    seedLocal()
    api.write.mockImplementation(async (_s, write, kind) => (kind === 'sandbox' ? 'full' : write === 'recent' ? 'gone' : 'ok'))
    await expect(importLocalPlaces(client, identity)).resolves.toBe(true)
    expect(storage.has(PLACES)).toBe(false)
    expect(storage.has(STARS)).toBe(false)
  })

  it('keeps every local entry when the server fails, and tries again later', async () => {
    seedLocal()
    const before = [storage.get(PLACES), storage.get(STARS)]
    api.write.mockResolvedValueOnce('ok').mockRejectedValueOnce(new Error('503'))
    await expect(importLocalPlaces(client, identity)).resolves.toBe(false)
    expect([storage.get(PLACES), storage.get(STARS)]).toEqual(before)
    api.write.mockResolvedValue('ok')
    await expect(importLocalPlaces(client, identity)).resolves.toBe(true)
    expect(storage.has(PLACES)).toBe(false)
  })

  it('runs once when two parts of the console ask at the same time', async () => {
    seedLocal()
    let release!: () => void
    const gate = new Promise<void>((r) => { release = r })
    api.write.mockImplementation(async () => { await gate; return 'ok' })
    const a = importLocalPlaces(client, identity)
    const b = importLocalPlaces(client, identity)
    expect(b).toBe(a)
    release()
    await a
    expect(api.write).toHaveBeenCalledTimes(4)
  })
})

describe('server lists', () => {
  it('without the capability, reads and writes this browser only, as before', async () => {
    recordRecent(identity, { kind: 'sandbox', id: 's1', name: 's1', to: '/deployments/sandboxes/s1' })
    const { result } = renderHook(() => usePlaces(), { wrapper: wrap(false) })
    expect(result.current.recents.map((p) => p.id)).toEqual(['s1'])
    expect(result.current.hold).toBeUndefined()
    expect(api.places).not.toHaveBeenCalled()
    expect(api.write).not.toHaveBeenCalled()
  })

  it('draws the server names with the page word, and holds the last height while loading', async () => {
    storage.set(SHAPE, JSON.stringify({ pins: 1, recents: 2 }))
    storage.set(PAGES, JSON.stringify({ 'app/sf': 'Logs', 'app/evil': 'javascript:alert(1)' }))
    let answer!: (v: ServerPlaces) => void
    api.places.mockReturnValue(new Promise((r) => { answer = r }))
    const { result } = renderHook(() => usePlaces(), { wrapper: wrap(true) })
    expect(result.current.hold).toEqual({ pins: 1, recents: 2 })
    answer({
      pins: [{ kind: 'project', id: 'p-shop', name: 'Shop', project: { id: 'p-shop', slug: 'shop', name: 'Shop' }, mark: { kind: 'app', framework: 'next' } }],
      recents: [{ kind: 'app', id: 'sf', name: 'Storefront' }, { kind: 'app', id: 'evil', name: 'evil' }],
    })
    await waitFor(() => expect(result.current.hold).toBeUndefined())
    expect(result.current.pins).toMatchObject([{ kind: 'project', name: 'Shop', to: '/hosting/shop/production', mark: { framework: 'next' } }])
    expect(result.current.recents).toMatchObject([{ id: 'sf', name: 'Storefront', to: '/hosting/apps/sf', suffix: 'Logs' }, { id: 'evil', suffix: undefined }])
    await waitFor(() => expect(JSON.parse(storage.get(SHAPE)!)).toEqual({ pins: 1, recents: 2 }))
  })

  it('holds the last server height before the capability is known, and drops it once confirmed off', async () => {
    storage.set(SHAPE, JSON.stringify({ pins: 2, recents: 1 }))
    const waiting = renderHook(() => usePlaces(), { wrapper: wrap(false, false) })
    expect(waiting.result.current).toMatchObject({ ready: true, hold: { pins: 2, recents: 1 }, pins: [], recents: [] })
    waiting.unmount()
    expect(storage.has(SHAPE)).toBe(true)
    seedLocal()
    const off = renderHook(() => usePlaces(), { wrapper: wrap(false) })
    expect(off.result.current.hold).toBeUndefined()
    expect(off.result.current.pins.map((p) => p.id)).toEqual(['p-shop', 'box'])
    await waitFor(() => expect(storage.has(SHAPE)).toBe(false))
    expect(api.places).not.toHaveBeenCalled()
  })

  it('draws this browser at once before the capability is known, when it never drew the server', () => {
    seedLocal()
    const { result } = renderHook(() => usePlaces(), { wrapper: wrap(false, false) })
    expect(result.current.hold).toBeUndefined()
    expect(result.current.pins.map((p) => p.id)).toEqual(['p-shop', 'box'])
  })

  it('falls back to this browser when the server read fails', async () => {
    recordRecent(identity, { kind: 'sandbox', id: 's1', name: 's1', to: '/deployments/sandboxes/s1' })
    api.places.mockRejectedValue(new Error('503'))
    const { result } = renderHook(() => usePlaces(), { wrapper: wrap(true) })
    await waitFor(() => expect(result.current.hold).toBeUndefined())
    expect(result.current.recents.map((p) => p.id)).toEqual(['s1'])
    expect(client.getQueryData(placesKey(identity))).toBeUndefined()
  })
})
