import { afterEach, expect, it, vi } from 'vitest'
import { sandboxApp, sandboxRelease } from './sandbox-app'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
afterEach(() => vi.unstubAllGlobals())

it('allows release and history fields into queries without accepting variable values or credentials', async () => {
  const extra = { variables: { API_KEY: 'unexpected' }, password: 'unexpected' }
  const release = { id: 'current', kind: 'github', start: 'npm start', variable_changes: ['API_KEY'] }
  const app = {
    published: true, active_release: release.id, history: [{ ...release, ...extra }], ...extra,
    preview: { release_id: release.id, ready: true, ...extra }, targets: [{ id: 'one', wanted: true, ...extra }],
  }
  vi.stubGlobal('fetch', vi.fn(async (url: string) =>
    Response.json(url.endsWith('/app') ? app : { ...release, ...extra })))
  const page = await sandboxApp('one')
  expect(page).toEqual({
    published: true, active_release: release.id, history: [release],
    preview: { release_id: release.id, ready: true }, targets: [{ id: 'one', wanted: true }],
  })
  expect(await sandboxRelease('one', release.id)).toEqual(release)
})

it('keeps reflected response bodies out of query errors', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({ error: 'unexpected' }, { status: 503 })))
  await expect(sandboxApp('one')).rejects.toMatchObject({ status: 503, message: expect.not.stringContaining('unexpected') })
  await expect(sandboxRelease('one', 'current')).rejects.toMatchObject({ status: 503, message: expect.not.stringContaining('unexpected') })
})
