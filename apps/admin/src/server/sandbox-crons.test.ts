import { afterEach, expect, it, vi } from 'vitest'
import { deleteCron, listCrons, updateCron } from './sandbox'

// Proto JSON encodes int64 as a decimal string, including IDs too large for Number.
const id = '9007199254740993'
const tenantId = 'org-1'

function captureRequest(response: object = {}) {
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => Response.json(response))
  vi.stubGlobal('fetch', fetch)
  return () => {
    const [url, init] = fetch.mock.calls[0]
    return [new URL(url).pathname.split('/').pop(), JSON.parse(String(init.body))]
  }
}

afterEach(() => vi.unstubAllGlobals())

it.each([false, true])('updates the selected cron with enabled=%s', async (enabled) => {
  const request = captureRequest()
  await updateCron({ tenantId, cronId: id, enabled })
  expect(request()).toEqual(['UpdateCron', { tenantId, id, enabled }])
})

it('deletes the selected cron by its exact int64 ID', async () => {
  const request = captureRequest()
  await deleteCron(tenantId, id)
  expect(request()).toEqual(['DeleteCron', { tenantId, id }])
})

it('requests jobs for the open sandbox', async () => {
  const request = captureRequest()
  await listCrons(tenantId, 'session-1', 'sandbox-1')
  expect(request()).toEqual(['ListCrons', { tenantId, sandboxId: 'sandbox-1' }])
})

it('shows only the requested session for an agent that has no selected sandbox', async () => {
  const own = { id, sessionId: 'session-1' }
  const request = captureRequest({ crons: [own, { id: '2', sessionId: 'session-2' }] })
  expect((await listCrons(tenantId, own.sessionId)).crons).toEqual([own])
  expect(request()).toEqual(['ListCrons', { tenantId }])
})
