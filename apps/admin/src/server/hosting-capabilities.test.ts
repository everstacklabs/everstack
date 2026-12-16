import { afterEach, expect, it, vi } from 'vitest'
import { hostingFeatureKeys } from '@/lib/hosting-capabilities'
import { projectCapabilities } from './hosting-policy'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://example.test' }))
afterEach(() => vi.unstubAllGlobals())

const signal = new AbortController().signal
function serve(body: unknown) {
  vi.stubGlobal('fetch', async () => Response.json(body))
  return projectCapabilities(signal)
}

it('accepts only literal true for an enabled feature and keeps permission checks independent', async () => {
  const caps = await serve({ enabled: true, hosting_redesign: true, can_change_production: true,
    can_place: true, workers: true, usage: 'true', databases: 1, previews: {}, networking: [true], plans: null })
  expect(hostingFeatureKeys.filter(caps.feature)).toEqual(['workers'])
  expect(caps).toMatchObject({ redesign: true, enabled: true, write: false, production: false, place: false, remove: false })
})

it('keeps all extensions off on older or disabled gateways', async () => {
  for (const body of [{ enabled: true }, { hosting_redesign: true, enabled: false, workers: true }]) {
    expect(hostingFeatureKeys.some((await serve(body)).feature)).toBe(false)
  }
  vi.stubGlobal('fetch', async () => new Response(null, { status: 404 }))
  const legacy = await projectCapabilities(signal, true)
  expect(legacy.redesign).toBe(false)
  expect(legacy.feature('workers')).toBe(false)
})

it('preserves the fresh rollout decision rules when features are present', async () => {
  await expect(serve({ workers: true })).rejects.toThrow('Couldn’t check production access.')
  const first = await serve({ enabled: true, hosting_redesign: 'true' })
  expect(first.redesign).toBe(false)
  await expect(projectCapabilities(signal, true)).rejects.toThrow('Couldn’t check production access.')
  vi.stubGlobal('fetch', async () => Response.json({ hosting_redesign: false, workers: true }))
  const revoked = await projectCapabilities(signal, true)
  expect(revoked.feature('workers')).toBe(false)
})
