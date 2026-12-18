import { Code } from '@everstack/client'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { getHostingCapabilities, getSite, listAllSites, listSiteVersions } from './sites'

// Leave the generated gRPC-Web client and interceptors intact. A stalled
// request should release the dashboard and abort the underlying transfer.
const stalled = vi.fn((_url: RequestInfo | URL, init?: RequestInit) =>
  new Promise<Response>((_resolve, reject) => {
    const signal = init?.signal
    if (!signal) throw new Error('Expected a cancellable request')
    signal.throwIfAborted()
    signal.addEventListener('abort', () => reject(signal.reason), { once: true })
  }),
)

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('fetch', stalled)
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  stalled.mockClear()
})

it.each([
  { name: 'GetHostingCapabilities', ms: 6_000, load: getHostingCapabilities },
  { name: 'ListSites', ms: 15_000, load: listAllSites },
  { name: 'GetSite', ms: 15_000, load: () => getSite('demo') },
  { name: 'ListSiteVersions', ms: 15_000, load: () => listSiteVersions('demo', 0) },
])('cancels a stalled $name fetch after $ms ms', async ({ name, ms, load }) => {
  const request = expect(load()).rejects.toMatchObject({ code: Code.DeadlineExceeded })
  await vi.advanceTimersByTimeAsync(ms - 1)
  expect(stalled).toHaveBeenCalledTimes(1)
  const [url, init] = stalled.mock.calls[0]!
  expect(String(url)).toMatch(new RegExp('/' + name + '$'))
  expect(init?.credentials).toBe('include')
  expect(init?.signal?.aborted).toBe(false)
  await vi.advanceTimersByTimeAsync(1)
  expect(init?.signal?.aborted).toBe(true)
  await request
})

it('cancels an in-flight list request when leaving Sites', async () => {
  const controller = new AbortController()
  const request = expect(listAllSites(controller.signal)).rejects.toMatchObject({ code: Code.Canceled })
  await vi.advanceTimersByTimeAsync(0)
  controller.abort()
  await request
  expect(stalled.mock.calls[0]?.[1]?.signal?.aborted).toBe(true)
})
