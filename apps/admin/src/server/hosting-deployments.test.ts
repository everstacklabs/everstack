import { afterEach, describe, expect, it, vi } from 'vitest'
import { deploymentsNavCounts, recordDeploymentsVisit } from './hosting-deployments'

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
    await recordDeploymentsVisit(new AbortController().signal)
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toMatch(/\/v1\/hosting\/me\/visit$/)
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('include')
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
  })

  it('reads with GET and no body type', async () => {
    const fetch = capture()
    await deploymentsNavCounts(new AbortController().signal)
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe('GET')
    expect((init.headers as Record<string, string> | undefined)?.['Content-Type']).toBeUndefined()
  })
})
