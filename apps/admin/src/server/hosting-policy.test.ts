import { afterEach, expect, it, vi } from 'vitest'
import { getActiveOrgId, setActiveOrgId } from '@/lib/active-org'
import { allows, hostingPolicy } from './hosting-policy'
import { inspectDatabase, probeDatabase } from './app-services'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://example.test' }))
const request = vi.fn()
const signal = new AbortController().signal
function serve(...results: Response[]) {
  vi.stubGlobal('fetch', request)
  setActiveOrgId('org')
  for (const result of results) request.mockResolvedValueOnce(result)
}
afterEach(() => {
  vi.unstubAllGlobals()
  request.mockReset()
  setActiveOrgId(null)
})

it('uses only explicitly unplaced machines and databases for a member with write access', async () => {
  serve(
    Response.json({ enabled: true, can_write: true, can_change_production: false }),
    Response.json({ resources: [{ kind: 'worker', id: 'one', name: 'private' }], next: 'after/two' }),
    Response.json({ resources: [{ kind: 'postgres', id: 'two' }] }),
  )
  const policy = await hostingPolicy(signal)
  expect(allows(policy, 'machine', 'one')).toBe(true)
  expect(allows(policy, 'database', 'one')).toBe(false)
  expect(allows(policy, 'database', 'two')).toBe(true)
  expect(allows(policy, 'machine', 'production')).toBe(false)
  expect(policy.remove).toBe(false)
  expect(request.mock.calls[2][0]).toMatch(/unplaced\?after=after%2Ftwo$/)
  expect(request.mock.calls.every(([, init]) => init.headers['x-org-id'] === getActiveOrgId())).toBe(true)
  expect(Array.from(policy.edit)).not.toContain('private')
})

it.each([
  [{ enabled: true, can_write: true, can_change_production: true, can_delete: true }, true],
  [{ enabled: true, can_write: false, can_change_production: true }, false],
  [{ enabled: false }, true],
] as const)('respects gateway policy %j without scanning the inventory', async (caps, allowed) => {
  serve(Response.json(caps))
  expect(allows(await hostingPolicy(signal), 'database', 'id')).toBe(allowed)
  expect(request).toHaveBeenCalledTimes(1)
})

it('fails closed on a broken placement check and does not retain a gateway error body', async () => {
  serve(Response.json({ enabled: true, can_write: true }), Response.json({ error: 'private' }, { status: 403 }))
  await expect(hostingPolicy(signal)).rejects.toThrow('Couldn’t check production access.')
  expect(allows(undefined, 'machine', 'any')).toBe(false)
})

it('reads rows and opaque Redis tokens only in POST bodies, preserving SQL null', async () => {
  serve(Response.json({ columns: ['Item'], rows: [[null]], secret: 'unexpected' }), Response.json({ ok: true }))
  expect(await inspectDatabase('id', { action: 'value', key: 'private' }, signal)).toEqual({
    columns: ['Item'], rows: [[null]], truncated: false,
  })
  await probeDatabase('id', signal)
  const [[url, init], [probe, check]] = request.mock.calls
  expect(url).toMatch(/id\/inspect$/)
  expect(init).toMatchObject({ method: 'POST', cache: 'no-store', redirect: 'error', headers: { 'x-org-id': 'org' } })
  expect(JSON.parse(init.body)).toEqual({ action: 'value', key: 'private' })
  expect(probe).toMatch(/id\/probe$/)
  expect(check.body).toBeUndefined()
})

it('drops malformed samples and never reflects a failed inspection body', async () => {
  serve(Response.json({ columns: ['key', 'token'], rows: [['private', null]] }),
    Response.json({ error: 'private' }, { status: 403 }))
  for (let i = 0; i < 2; i++) {
    await expect(inspectDatabase('id', { action: 'keys' }, signal)).rejects.toThrow('Couldn’t load database details.')
  }
})
