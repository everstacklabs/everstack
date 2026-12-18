// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { DeploymentsAnswered, DeploymentsPersonal, DeploymentsSettled } from '@/lib/hosting-redesign'
import type { DeploymentsOverview, ServerPlace, ServerPlaces } from '@/server/hosting-deployments'
// The gateway's own answers: a Go route test keeps this file true.
import answers from './places-answers.json'

// The page's own address is its gateway, as in the embedded console.
const identity = [window.location.origin, 'org-1', 'user-1'] as const
/** Who the browser's cookie belongs to now; another tab can change it. */
let session: { person: string; org: string; authenticated: boolean; reads: number; fails?: boolean; hangs?: boolean }
vi.mock('@/server/auth', async (load) => ({
  ...await load<object>(),
  getSession: async () => {
    session.reads++
    if (session.fails) throw new Error('offline')
    if (session.hangs && session.reads > 1) await new Promise(() => {})
    return { authenticated: session.authenticated, user: { user: { id: session.person }, organizations: [{ id: session.org }] } }
  },
}))
vi.mock('@/hooks/use-hosting-capabilities', async (load) => ({
  ...await load<typeof import('@/hooks/use-hosting-capabilities')>(),
  useHostingIdentity: () => identity,
}))

const places = await import('./places')
const { importLocalPlaces, placesKey, recordRecent, setProjectPin, setServerProjectPin, useProjectStars, usePlaces, RecentRecorder } = places

const PLACES = 'deployments-places:' + JSON.stringify(identity)
const STARS = 'hosting-favourites:' + JSON.stringify(identity)
const PAGES = 'deployments-place-pages:' + JSON.stringify(identity)
const SHAPE = 'deployments-places-shape:' + JSON.stringify(identity)

type Answer = keyof typeof answers
/** A gateway: its lists, its capability, and how it answers each write. */
let gateway: {
  lists: ServerPlaces
  personal: boolean
  read: () => Answer | undefined
  write: (method: string, list: string, ref: string) => Answer | undefined
  writes: string[]
}
let storage: Map<string, string>
let client: QueryClient

function reply(name: Answer) {
  const a = answers[name]
  const headers: Record<string, string> = {}
  if (a.contentType) headers['Content-Type'] = a.contentType
  if (a.cacheControl) headers['Cache-Control'] = a.cacheControl
  return new Response(a.status === 204 ? null : a.body, { status: a.status, headers })
}

function named(ref: string): ServerPlace {
  const [kind, id] = ref.split('/') as [ServerPlace['kind'], string]
  return { kind, id, name: id, project: kind === 'project' ? { id, slug: id.replace(/^p-/, ''), name: id } : undefined }
}

async function serve(url: string, init: RequestInit = {}) {
  const path = new URL(url, 'https://gw.test').pathname
  const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' } })
  if (path === '/v1/hosting/capabilities') {
    return json({ enabled: true, hosting_redesign: true, deployments_nav: true, deployments_personal: gateway.personal })
  }
  if (path === '/v1/hosting/scopes/places') {
    const refused = gateway.read()
    return refused ? reply(refused) : json(gateway.lists)
  }
  const [, list, kind, id] = path.match(/\/scopes\/places\/(pins|recents)\/([^/]+)\/([^/]+)$/) ?? []
  if (!list) throw new Error('unexpected ' + path)
  const ref = kind + '/' + id
  const method = init.method ?? 'GET'
  gateway.writes.push(`${method} ${list} ${ref}`)
  const answer = gateway.write(method, list, ref)
  if (answer && answer !== 'stored') return reply(answer)
  const key = list as 'pins' | 'recents'
  const rest = gateway.lists[key].filter((p) => p.kind + '/' + p.id !== ref)
  if (method === 'DELETE') gateway.lists = { ...gateway.lists, [key]: rest }
  else if (key === 'pins') {
    if (rest.length === gateway.lists.pins.length && rest.length >= 12) return reply('full')
    if (rest.length === gateway.lists.pins.length) gateway.lists = { ...gateway.lists, pins: [...rest, named(ref)] }
  } else if (method === 'POST') gateway.lists = { ...gateway.lists, recents: [named(ref), ...rest].slice(0, 8) }
  else if (rest.length === gateway.lists.recents.length && rest.length < 8) gateway.lists = { ...gateway.lists, recents: [...rest, named(ref)] }
  return reply('stored')
}

const wrap = (personal: boolean, settled = true, answered = settled) => ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={client}>
    <DeploymentsSettled value={settled}><DeploymentsAnswered value={answered}><DeploymentsPersonal value={personal}>{children}</DeploymentsPersonal></DeploymentsAnswered></DeploymentsSettled>
  </QueryClientProvider>
)

/** A new page load: nothing but the browser's storage is left. */
function reload() {
  cleanup()
  places.forgetImports()
  client = new QueryClient()
}

beforeEach(() => {
  storage = new Map()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  gateway = { lists: { pins: [], recents: [] }, personal: true, read: () => undefined, write: () => undefined, writes: [] }
  vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => serve(String(url), init)))
  session = { person: 'user-1', org: 'org-1', authenticated: true, reads: 0 }
  setActiveOrgId('org-1')
  places.forgetImports()
  client = new QueryClient()
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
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

function seedStars(ids: string[]) {
  storage.set(STARS, JSON.stringify(ids))
  storage.set(PLACES, JSON.stringify({ recents: [], pins: ids.map((id) => ({ kind: 'project', id, name: id, to: `/hosting/${id}/production` })) }))
}

/** The sidebar's lists, with the recorder that imports, as the console mounts them. */
function console_(personal = true, pathname = '/') {
  const Wrapper = wrap(personal)
  return renderHook(() => usePlaces(), {
    wrapper: ({ children }) => <Wrapper><RecentRecorder pathname={pathname} />{children}</Wrapper>,
  })
}
const ids = (list: { id: string }[]) => list.map((p) => p.id)
/** One more read of the lists, told to the page (the cache notifies on a timer). */
const read = () => act(async () => {
  await client.refetchQueries({ queryKey: placesKey(identity) })
  await new Promise((r) => setTimeout(r, 10))
})
/** Reads until every try is used, then some more: a read during a run starts none. */
async function readPast(used: () => number, tries: number) {
  for (let i = 0; i < 40 && used() < tries; i++) await read()
  for (let i = 0; i < 4; i++) await read()
}
const local = () => [storage.get(PLACES), storage.get(STARS)]

describe('the one-time import', () => {
  it('moves stars, pins and recents once, and never deletes the browser copy', async () => {
    seedLocal()
    const before = local()
    const { result } = console_()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    expect(gateway.writes).toEqual([
      'PUT pins project/p-shop', 'PUT pins sandbox/box', 'PUT recents app/sf', 'PUT recents postgres/orders',
    ])
    await waitFor(() => expect(ids(result.current.recents)).toEqual(['sf', 'orders']))
    expect(ids(result.current.pins)).toEqual(['p-shop', 'box'])
    expect(local()).toEqual(before)
    expect(JSON.parse(storage.get(PAGES)!)).toEqual({ 'app/sf': 'Logs' })
    gateway.writes = []
    await read()
    reload()
    console_()
    await read()
    expect(gateway.writes).toEqual([])
  })

  it('never moves the lists while it runs: a place is drawn once, from one side or the other', async () => {
    seedLocal()
    const frames: string[] = []
    const Wrapper = wrap(true)
    renderHook(() => { const p = usePlaces(); frames.push(p.hold ? 'hold' : ids(p.pins) + '|' + ids(p.recents)) }, {
      wrapper: ({ children }) => <Wrapper><RecentRecorder pathname="/" />{children}</Wrapper>,
    })
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    await read()
    expect(new Set(frames)).toEqual(new Set(['p-shop,box|sf,orders']))
  })

  it('still shows every pin when the feature is switched off after the import', async () => {
    seedLocal()
    console_()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    // A star added while it was on is kept for then, too.
    await act(async () => { await setServerProjectPin(client, identity, { id: 'p-new', slug: 'new', name: 'new' }, true) })
    reload()
    gateway.personal = false
    const { result } = console_(false)
    expect(ids(result.current.pins)).toEqual(['p-shop', 'p-new', 'box'])
    expect(ids(result.current.recents)).toEqual(['sf', 'orders'])
  })

  it('never re-imports what the person unpinned on the server since', async () => {
    seedLocal()
    console_()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    // Unpinned from another browser.
    gateway.lists = { ...gateway.lists, pins: [] }
    gateway.writes = []
    reload()
    const { result } = console_()
    await waitFor(() => expect(result.current.hold).toBeUndefined())
    await read()
    expect(gateway.writes).toEqual([])
    expect(result.current.pins).toEqual([])
  })

  it('takes a pin the server already lists as confirmed, so unpinning it there sticks', async () => {
    seedStars(['p-a'])
    gateway.lists = { pins: [named('project/p-a')], recents: [] }
    console_()
    await read()
    expect(gateway.writes).toEqual([])
    gateway.lists = { pins: [], recents: [] }
    reload()
    const { result } = console_()
    await waitFor(() => expect(result.current.hold).toBeUndefined())
    await read()
    expect(gateway.writes).toEqual([])
    expect(result.current.pins).toEqual([])
  })

  // Every answer that is not "stored" keeps the pin pending and on screen.
  for (const answer of ['off', 'gone', 'unavailable', 'full'] as const) {
    it(`keeps showing local pins and the copy when a write answers ${answer}, and imports them later`, async () => {
      seedLocal()
      const before = local()
      gateway.write = () => answer
      const { result } = console_()
      await waitFor(() => expect(gateway.writes.length).toBeGreaterThan(0))
      await read()
      expect(ids(result.current.pins)).toEqual(['p-shop', 'box'])
      expect(ids(result.current.recents)).toEqual(['sf', 'orders'])
      expect(local()).toEqual(before)
      expect(gateway.lists.pins).toEqual([])
      gateway.write = () => undefined
      reload()
      console_()
      await waitFor(() => expect(ids(gateway.lists.pins)).toEqual(['p-shop', 'box']))
    })
  }

  it('stops at the first 404 that is not the handler’s own, as an old gateway answers', async () => {
    seedLocal()
    gateway.write = () => 'off'
    console_()
    await waitFor(() => expect(gateway.writes).toEqual(['PUT pins project/p-shop']))
    await new Promise((r) => setTimeout(r, 20))
    expect(gateway.writes).toHaveLength(1)
  })

  it('believes "gone" only while the capability is on, and asks about the rest', async () => {
    seedLocal()
    gateway.write = (_m, _l, ref) => (ref === 'project/p-shop' ? 'gone' : undefined)
    console_()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    expect(ids(gateway.lists.pins)).toEqual(['box'])
    // Not asked again on this load.
    gateway.writes = []
    await read()
    expect(gateway.writes).toEqual([])
    // Switched off in between: the same answer says nothing about the pin.
    reload()
    gateway.personal = false
    console_()
    await waitFor(() => expect(gateway.writes).toEqual(['PUT pins project/p-shop']))
    expect(storage.get(STARS)).toBe(JSON.stringify(['p-shop']))
  })

  it('retries on the next successful read, a few times only', async () => {
    seedLocal()
    let down = true
    gateway.write = () => (down ? 'unavailable' : undefined)
    const { result } = console_()
    await waitFor(() => expect(gateway.writes).toHaveLength(1))
    await read()
    await waitFor(() => expect(gateway.writes).toHaveLength(2))
    down = false
    await read()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    expect(ids(result.current.pins)).toEqual(['p-shop', 'box'])

    reload()
    gateway.lists = { pins: [], recents: [] }
    storage.clear()
    seedLocal()
    down = true
    gateway.writes = []
    console_()
    await readPast(() => gateway.writes.length, 5)
    expect(gateway.writes).toHaveLength(5)
  })

  it('shows the pins that did not fit, and moves them when there is room', async () => {
    const theirs = Array.from({ length: 8 }, (_, i) => 'p-t' + i)
    const mine = Array.from({ length: 8 }, (_, i) => 'p-m' + i)
    gateway.lists = { pins: theirs.map((id) => named('project/' + id)), recents: [] }
    seedStars(mine)
    const { result } = console_()
    await waitFor(() => expect(gateway.lists.pins).toHaveLength(12))
    await read()
    expect(ids(result.current.pins)).toEqual([...theirs, ...mine])
    const asked = gateway.writes.length
    await read()
    expect(gateway.writes).toHaveLength(asked)
    await act(async () => { await setServerProjectPin(client, identity, { id: 'p-t0', slug: 't0', name: 't0' }, false) })
    await waitFor(() => expect(ids(gateway.lists.pins)).toContain('p-m4'))
    expect(ids(result.current.pins).sort()).toEqual([...theirs.slice(1), ...mine].sort())
  })

  it('puts kept recents under the page being opened, and evicts none on the server', async () => {
    seedLocal()
    const theirs = Array.from({ length: 7 }, (_, i) => 'r' + i)
    gateway.lists = { pins: [], recents: theirs.map((id) => named('sandbox/' + id)) }
    client.setQueryData<DeploymentsOverview>(['deployments-overview', ...identity], {
      now: '2026-12-18T14:00:00Z', since: '2026-12-17T14:00:00Z', cards: [{ group: 'quiet', thing: { kind: 'sandbox', id: 'r0', name: 'r0' } }],
    })
    console_(true, '/deployments/sandboxes/r0')
    await waitFor(() => expect(gateway.writes).toContain('PUT recents postgres/orders'))
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(8))
    expect(ids(gateway.lists.recents)).toEqual([...theirs, 'sf'])
  })

  it('records the page being opened after the kept recents', async () => {
    seedLocal()
    client.setQueryData<DeploymentsOverview>(['deployments-overview', ...identity], {
      now: '2026-12-18T14:00:00Z', since: '2026-12-17T14:00:00Z', cards: [{ group: 'quiet', thing: { kind: 'sandbox', id: 'now', name: 'now' } }],
    })
    console_(true, '/deployments/sandboxes/now')
    await waitFor(() => expect(gateway.writes.at(-1)).toBe('POST recents sandbox/now'))
    expect(ids(gateway.lists.recents)).toEqual(['now', 'sf', 'orders'])
  })

  it('runs once when two parts of the console ask at the same time', async () => {
    seedLocal()
    const a = importLocalPlaces(client, identity)
    expect(importLocalPlaces(client, identity)).toBe(a)
    await a
    expect(gateway.writes).toHaveLength(4)
  })
})

describe('a browser that refuses to store anything', () => {
  const shop = { id: 'p-shop', slug: 'shop', name: 'shop' }
  /** The quota is full: what is there can be read, nothing can be written. */
  function fill() {
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: () => { throw new DOMException('full', 'QuotaExceededError') },
      removeItem: (key: string) => storage.delete(key),
    })
  }

  it('is sent each entry once, however often the lists are read', async () => {
    seedLocal()
    fill()
    const { result } = console_()
    await waitFor(() => expect(gateway.lists.recents).toHaveLength(2))
    // Each run ends in another read, which is another chance to run.
    await new Promise((r) => setTimeout(r, 150))
    for (let i = 0; i < 5; i++) await read()
    expect(gateway.writes).toEqual([
      'PUT pins project/p-shop', 'PUT pins sandbox/box', 'PUT recents app/sf', 'PUT recents postgres/orders',
    ])
    expect(ids(result.current.pins)).toEqual(['p-shop', 'box'])
    expect(ids(result.current.recents)).toEqual(['sf', 'orders'])
  })

  it('keeps an unpinned project unpinned for the rest of the page load', async () => {
    seedStars(['p-shop', 'p-b'])
    fill()
    const { result } = console_()
    const stars = renderHook(() => useProjectStars(), { wrapper: wrap(true) })
    await waitFor(() => expect(ids(gateway.lists.pins)).toEqual(['p-shop', 'p-b']))
    gateway.writes = []
    await act(async () => { await expect(setServerProjectPin(client, identity, shop, false)).resolves.toBe('ok') })
    for (let i = 0; i < 5; i++) await read()
    expect(gateway.writes).toEqual(['DELETE pins project/p-shop'])
    expect(ids(gateway.lists.pins)).toEqual(['p-b'])
    expect(ids(result.current.pins)).toEqual(['p-b'])
    expect([...stars.result.current!]).toEqual(['p-b'])
    // Starred again on purpose, it is pinned again.
    await act(async () => { await expect(setServerProjectPin(client, identity, shop, true)).resolves.toBe('ok') })
    await read()
    expect(ids(result.current.pins)).toEqual(['p-b', 'p-shop'])
  })

  it('keeps a project unpinned before the server ever took it', async () => {
    seedStars(['p-shop'])
    fill()
    gateway.write = (method) => (method === 'PUT' ? 'unavailable' : undefined)
    const { result } = console_()
    await waitFor(() => expect(gateway.writes).toHaveLength(1))
    await act(async () => { await setServerProjectPin(client, identity, shop, false) })
    gateway.write = () => undefined
    gateway.writes = []
    for (let i = 0; i < 3; i++) await read()
    expect(gateway.writes).toEqual([])
    expect(result.current.pins).toEqual([])
  })
})

it('counts a run that sent a write as a try, even when the server stored it', async () => {
  seedStars(['p-shop'])
  console_()
  // A browser that takes the note and then loses it, again and again.
  for (let i = 0; i < 12; i++) {
    await read()
    await new Promise((r) => setTimeout(r, 5))
    storage.delete('deployments-places-synced:' + JSON.stringify(identity))
    gateway.lists = { pins: [], recents: [] }
  }
  await read()
  expect(gateway.writes.length).toBeGreaterThan(1)
  expect(gateway.writes.length).toBeLessThanOrEqual(5)
})

describe('an account switch in another tab', () => {
  const SYNCED = 'deployments-places-synced:' + JSON.stringify(identity)

  for (const [what, change] of [
    ['person', () => { session.person = 'user-2' }],
    ['organization', () => { session.org = 'org-2' }],
    ['sign-in', () => { session.authenticated = false }],
    ['organization this page sends', () => setActiveOrgId('org-2')],
  ] as const) {
    it(`sends nothing and confirms nothing once the ${what} has changed`, async () => {
      seedLocal()
      const before = local()
      change()
      // The lists this page reads now are the other person's.
      gateway.lists = { pins: [named('sandbox/box')], recents: [] }
      const { result } = console_()
      await read()
      await read()
      expect(gateway.writes).toEqual([])
      expect(storage.get(SYNCED)).toBeUndefined()
      expect(local()).toEqual(before)
      expect(ids(result.current.pins)).toContain('p-shop')
      // The first person is back: their pins are still theirs to hand over.
      session = { person: 'user-1', org: 'org-1', authenticated: true, reads: 0 }
      setActiveOrgId('org-1')
      gateway.lists = { pins: [], recents: [] }
      reload()
      console_()
      await waitFor(() => expect(ids(gateway.lists.pins)).toEqual(['p-shop', 'box']))
    })
  }

  it('sends nothing to another instance than the page’s own', async () => {
    seedLocal()
    const other = ['https://other.test', 'org-1', 'user-1'] as const
    storage.set('hosting-favourites:' + JSON.stringify(other), JSON.stringify(['p-x']))
    client.setQueryData(placesKey(other), { pins: [], recents: [] })
    await importLocalPlaces(client, other)
    expect(gateway.writes).toEqual([])
  })

  it('stops between two writes, and keeps the rest for the first person', async () => {
    seedLocal()
    gateway.write = () => { session.person = 'user-2'; return undefined }
    console_()
    await waitFor(() => expect(gateway.writes).toHaveLength(1))
    await read()
    await read()
    expect(gateway.writes).toEqual(['PUT pins project/p-shop'])
    expect(JSON.parse(storage.get(SYNCED)!)).toEqual(['pin:project/p-shop'])
  })

  it('sends nothing when the session cannot be read, a few times only', async () => {
    seedLocal()
    session.fails = true
    const { result } = console_()
    await readPast(() => session.reads, 5)
    expect(gateway.writes).toEqual([])
    expect(session.reads).toBe(5)
    expect(ids(result.current.pins)).toEqual(['p-shop', 'box'])
  })

  it('does not hold up a star while the session read hangs', async () => {
    seedStars(['p-a'])
    const limit = vi.spyOn(AbortSignal, 'timeout').mockImplementation(() => {
      const c = new AbortController()
      setTimeout(() => c.abort(new Error('timed out')), 60)
      return c.signal
    })
    session.hangs = true
    console_()
    // The second read is the one right before the write, with the star behind it.
    await waitFor(() => expect(session.reads).toBe(2))
    await act(async () => { await expect(setServerProjectPin(client, identity, { id: 'p-b', slug: 'b', name: 'b' }, true)).resolves.toBe('ok') })
    expect(gateway.writes).toEqual(['PUT pins project/p-b'])
    // The import was given up, so the next read starts another.
    await read()
    expect(session.reads).toBeGreaterThan(2)
    // Let that run end here too, not in the next test.
    await new Promise((r) => setTimeout(r, 100))
    limit.mockRestore()
  })

  it('still notes what the server lists once the tries are used up', async () => {
    seedStars(['p-a'])
    gateway.write = () => 'unavailable'
    console_()
    await readPast(() => gateway.writes.length, 5)
    expect(gateway.writes).toHaveLength(5)
    // Another tab handed it over.
    gateway.lists = { pins: [named('project/p-a')], recents: [] }
    await read()
    await waitFor(() => expect(JSON.parse(storage.get(SYNCED) ?? '[]')).toEqual(['pin:project/p-a']))
    expect(gateway.writes).toHaveLength(5)
  })

  it('does not read the session when there is nothing to hand over', async () => {
    gateway.lists = { pins: [named('project/p-a')], recents: [] }
    console_()
    await read()
    await read()
    expect(session.reads).toBe(0)
  })
})

describe('a kind the server could not check', () => {
  const bucket = { kind: 'bucket', id: 'bk', name: 'photos' } as ServerPlace
  const unchecked = (lists: ServerPlaces): ServerPlaces => ({ ...lists, unchecked: ['bucket'] })

  it('keeps its rows as last read, in place, and drops them only on a full answer', async () => {
    const a = named('project/p-a'), b = named('project/p-b')
    gateway.lists = { pins: [a, bucket, b], recents: [bucket, a] }
    const { result } = console_()
    await waitFor(() => expect(ids(result.current.pins)).toEqual(['p-a', 'bk', 'p-b']))
    gateway.lists = unchecked({ pins: [b], recents: [a] })
    await read()
    await read()
    // A project that left the list is gone; the bucket is only unknown.
    expect(ids(result.current.pins)).toEqual(['bk', 'p-b'])
    expect(ids(result.current.recents)).toEqual(['bk', 'p-a'])
    expect(gateway.writes).toEqual([])
    gateway.lists = { pins: [b], recents: [a] }
    await read()
    expect(ids(result.current.pins)).toEqual(['p-b'])
    expect(ids(result.current.recents)).toEqual(['p-a'])
  })

  it('is not imported or confirmed until it can be checked, and the rest is', async () => {
    storage.set(STARS, JSON.stringify(['p-shop']))
    storage.set(PLACES, JSON.stringify({ recents: [], pins: [
      { kind: 'bucket', id: 'bk', name: 'photos', to: '/deployments/buckets' },
      { kind: 'project', id: 'p-shop', name: 'shop', to: '/hosting/shop/production' },
    ] }))
    gateway.lists = unchecked({ pins: [], recents: [] })
    const { result } = console_()
    await waitFor(() => expect(gateway.lists.pins).toHaveLength(1))
    await read()
    await read()
    expect(gateway.writes).toEqual(['PUT pins project/p-shop'])
    expect(ids(result.current.pins)).toEqual(['p-shop', 'bk'])
    gateway.lists = { pins: gateway.lists.pins, recents: [] }
    await read()
    await waitFor(() => expect(gateway.writes).toEqual(['PUT pins project/p-shop', 'PUT pins bucket/bk']))
  })
})

describe('the project star', () => {
  const shop = { id: 'p-shop', slug: 'shop', name: 'shop' }
  it('shows a star the server has not taken yet, and unstars it for good', async () => {
    seedStars(['p-shop'])
    gateway.write = (method) => (method === 'PUT' ? 'unavailable' : undefined)
    console_()
    const { result } = renderHook(() => useProjectStars(), { wrapper: wrap(true) })
    await waitFor(() => expect(gateway.writes).toHaveLength(1))
    expect([...result.current!]).toEqual(['p-shop'])
    await act(async () => { await expect(setServerProjectPin(client, identity, shop, false)).resolves.toBe('ok') })
    expect([...result.current!]).toEqual([])
    gateway.write = () => undefined
    gateway.writes = []
    reload()
    console_()
    await read()
    expect(gateway.writes).toEqual([])
  })

  it('says a full list is full, and changes nothing', async () => {
    gateway.lists = { pins: Array.from({ length: 12 }, (_, i) => named('project/p-' + i)), recents: [] }
    console_()
    await read()
    await act(async () => { await expect(setServerProjectPin(client, identity, shop, true)).resolves.toBe('full') })
    expect(storage.get(STARS)).toBeUndefined()
  })

  it('imports a star made while the feature was off, even one unpinned before', async () => {
    seedStars(['p-shop'])
    console_()
    await waitFor(() => expect(gateway.lists.pins).toHaveLength(1))
    await act(async () => { await setServerProjectPin(client, identity, shop, false) })
    reload()
    // Off: the star writes this browser, as master does.
    storage.set(STARS, JSON.stringify(['p-shop']))
    setProjectPin(identity, shop, true)
    reload()
    console_()
    await waitFor(() => expect(ids(gateway.lists.pins)).toEqual(['p-shop']))
  })
})

describe('server lists', () => {
  it('without the capability, reads and writes this browser only, as before', async () => {
    recordRecent(identity, { kind: 'sandbox', id: 's1', name: 's1', to: '/deployments/sandboxes/s1' })
    const { result } = console_(false)
    expect(ids(result.current.recents)).toEqual(['s1'])
    expect(result.current.hold).toBeUndefined()
    expect([...storage.keys()]).toEqual([PLACES])
    expect(fetch).not.toHaveBeenCalled()
  })

  it('draws the server names with the page word, and holds the last height while loading', async () => {
    storage.set(SHAPE, JSON.stringify({ pins: 1, recents: 2, rail: 2 }))
    storage.set(PAGES, JSON.stringify({ 'app/sf': 'Logs', 'app/evil': 'javascript:alert(1)' }))
    gateway.lists = {
      pins: [{ kind: 'project', id: 'p-shop', name: 'Shop', project: { id: 'p-shop', slug: 'shop', name: 'Shop' }, mark: { kind: 'app', framework: 'next' } }],
      recents: [{ kind: 'app', id: 'sf', name: 'Storefront' }, { kind: 'app', id: 'evil', name: 'evil' }],
    }
    const { result } = renderHook(() => usePlaces(), { wrapper: wrap(true) })
    expect(result.current.hold).toEqual({ pins: 1, recents: 2, rail: 2 })
    await waitFor(() => expect(result.current.hold).toBeUndefined())
    expect(result.current.pins).toMatchObject([{ kind: 'project', name: 'Shop', to: '/hosting/shop/production', mark: { framework: 'next' } }])
    expect(result.current.recents).toMatchObject([{ id: 'sf', name: 'Storefront', to: '/hosting/apps/sf', suffix: 'Logs' }, { id: 'evil', suffix: undefined }])
    await waitFor(() => expect(JSON.parse(storage.get(SHAPE)!)).toEqual({ pins: 1, recents: 2, rail: 3 }))
  })

  it('holds the collapsed rail at what it draws: a recent that is also pinned counts once', async () => {
    const shop = named('project/p-shop')
    gateway.lists = { pins: [shop], recents: [shop, named('sandbox/s1')] }
    const { result } = console_()
    await waitFor(() => expect(JSON.parse(storage.get(SHAPE) ?? '{}')).toEqual({ pins: 1, recents: 2, rail: 2 }))
    expect(places.railPlaces(result.current.pins, result.current.recents)).toHaveLength(2)
  })

  it('holds the last server height before the capability is known, and drops it once confirmed off', async () => {
    storage.set(SHAPE, JSON.stringify({ pins: 2, recents: 1, rail: 3 }))
    const waiting = renderHook(() => usePlaces(), { wrapper: wrap(false, false) })
    expect(waiting.result.current).toMatchObject({ ready: true, hold: { pins: 2, recents: 1, rail: 3 }, pins: [], recents: [] })
    waiting.unmount()
    // A failed capability read is not an answer: the height is kept.
    renderHook(() => usePlaces(), { wrapper: wrap(false, true, false) }).unmount()
    expect(storage.has(SHAPE)).toBe(true)
    seedLocal()
    const off = renderHook(() => usePlaces(), { wrapper: wrap(false) })
    expect(off.result.current.hold).toBeUndefined()
    expect(ids(off.result.current.pins)).toEqual(['p-shop', 'box'])
    await waitFor(() => expect(storage.has(SHAPE)).toBe(false))
  })

  it('falls back to this browser when the server read fails', async () => {
    recordRecent(identity, { kind: 'sandbox', id: 's1', name: 's1', to: '/deployments/sandboxes/s1' })
    gateway.read = () => 'unavailable'
    const { result } = console_()
    await waitFor(() => expect(client.getQueryState(placesKey(identity))?.status).toBe('error'))
    expect(ids(result.current.recents)).toEqual(['s1'])
    expect(gateway.writes).toEqual([])
  })
})

