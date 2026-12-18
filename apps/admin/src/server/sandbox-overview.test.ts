import { afterEach, expect, it, vi } from 'vitest'
import { getSandboxOverview } from './sandbox'

afterEach(() => vi.unstubAllGlobals())

it('keeps compute availability separate from a measured zero and decodes protobuf seconds', async () => {
  const responses = vi.fn()
    .mockResolvedValueOnce(Response.json({ overview: { healthy: true, computeUnavailable: true } }))
    .mockResolvedValueOnce(Response.json({ overview: { healthy: true } }))
    .mockResolvedValueOnce(Response.json({ overview: { lifetimeComputeSeconds: '3210', activeComputeSeconds: '17', lifetimeCostUsd: 1.015 } }))
  vi.stubGlobal('fetch', responses)
  expect(await getSandboxOverview('a')).toMatchObject({ healthy: true, computeUnavailable: true })
  expect(await getSandboxOverview('a')).toMatchObject({ computeUnavailable: false, lifetimeComputeSeconds: 0 })
  expect(await getSandboxOverview('a')).toMatchObject({ lifetimeComputeSeconds: 3210, activeComputeSeconds: 17, lifetimeCostUsd: 1.015 })
})
