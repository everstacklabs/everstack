import { afterEach, describe, expect, it, vi } from 'vitest'
import { deploymentsNavCounts, deploymentsPlaces, OtherPersonError, recordDeploymentsVisit, writePlace } from './hosting-deployments'

afterEach(() => vi.unstubAllGlobals())

function capture() {
  const fetch = vi.fn(async () => new Response(JSON.stringify({ last_visit: null, items: {} }), { status: 200 }))
  vi.stubGlobal('fetch', fetch)
  return fetch
}

describe('Deployments requests', () => {
  // The gateway refuses a cookie POST that is not JSON (415), as it does
  // for every console write, so the visit must say it is JSON.
  it('sends the visit as JSON, with credentials and the active org', async () => {
    const fetch = capture()
    await recordDeploymentsVisit(new AbortController().signal, 'user-1')
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toMatch(/\/v1\/hosting\/me\/visit$/)
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('include')
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
    expect((init.headers as Record<string, string>)['X-Everstack-For']).toBe('user-1')
  })

  it('says who every write is for, and tells a refusal for someone else from a full list', async () => {
    const answer = (status: number, body: unknown) => vi.fn(async (_url: string, _init: RequestInit) =>
      new Response(JSON.stringify(body), { status, headers: { 'Cache-Control': 'no-store' } }))
    const other = answer(409, { error: 'signed in as another person' })
    vi.stubGlobal('fetch', other)
    const signal = new AbortController().signal
    await expect(recordDeploymentsVisit(signal, 'user-1')).rejects.toBeInstanceOf(OtherPersonError)
    for (const write of ['pin', 'unpin', 'recent', 'older'] as const) {
      await expect(writePlace(signal, write, 'app', 'a', 'user-1')).rejects.toBeInstanceOf(OtherPersonError)
    }
    expect(other.mock.calls.map(([, init]) => (init.headers as Record<string, string>)['X-Everstack-For'])).toEqual(Array(5).fill('user-1'))
    vi.stubGlobal('fetch', answer(409, { error: 'pins are full' }))
    await expect(writePlace(signal, 'pin', 'app', 'a', 'user-1')).resolves.toBe('full')
    // A 409 the handler did not give is neither.
    vi.stubGlobal('fetch', answer(409, { error: 'conflict' }))
    await expect(writePlace(signal, 'pin', 'app', 'a', 'user-1')).rejects.not.toBeInstanceOf(OtherPersonError)
  })

  it('drops lists that are someone else’s, or that do not say whose they are', async () => {
    const lists = { pins: [{ kind: 'app', id: 'a', name: 'a' }], recents: [] }
    const serve = (body: unknown) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body))))
    const signal = new AbortController().signal
    serve({ person: 'user-1', ...lists })
    await expect(deploymentsPlaces(signal, 'user-1')).resolves.toEqual(lists)
    const [, asked] = vi.mocked(fetch).mock.calls[0]
    expect((asked!.headers as Record<string, string>)['X-Everstack-For']).toBe('user-1')
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{"error":"signed in as another person"}', { status: 409 })))
    await expect(deploymentsPlaces(signal, 'user-1')).rejects.toBeInstanceOf(OtherPersonError)
    for (const body of [{ person: 'user-2', ...lists }, { person: '', ...lists }, lists]) {
      serve(body)
      await expect(deploymentsPlaces(signal, 'user-1')).rejects.toBeInstanceOf(OtherPersonError)
    }
    serve({ person: '', ...lists })
    await expect(deploymentsPlaces(signal, '')).rejects.toBeInstanceOf(OtherPersonError)
  })

  it('reads with GET and no body type', async () => {
    const fetch = capture()
    await deploymentsNavCounts(new AbortController().signal)
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe('GET')
    expect((init.headers as Record<string, string> | undefined)?.['Content-Type']).toBeUndefined()
  })
})
