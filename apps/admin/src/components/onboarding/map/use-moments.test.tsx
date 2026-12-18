// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { buildProgress } from '@/lib/onboarding-map/progress'
import { resetPlayedMemory } from '@/lib/onboarding-map/played'
import { useMoments, type MomentEnv } from './use-moments'
import type { MomentEngine } from './moments'

beforeEach(() => {
  const data = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => void data.set(key, value),
  })
  resetPlayedMemory()
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('plays the first live completion after an empty initial read, once across remounts', async () => {
  const play = vi.fn<MomentEngine['play']>(async (_id, _context, settle) => settle())
  const engineRef = { current: { play, burst: vi.fn(), ripple: vi.fn(), ambient: vi.fn(), dispose: vi.fn() } }
  const envRef = { current: { provider: 0, agentsLocked: false, locked: new Set() } as MomentEnv }
  const notify = vi.fn()
  const empty = buildProgress({ steps: ['r1', 'r2', 'r3'], milestones: [] })
  const completed = buildProgress({
    steps: empty.steps,
    milestones: [{ id: 'r1', firstAtMs: 1000, backfilled: false, client: '' }],
  })
  const props = { loaded: true, tenantId: 'new-org', engineRef, envRef, notify }
  const hook = renderHook(({ progress }) => useMoments({ ...props, progress }), {
    initialProps: { progress: empty },
  })
  expect(hook.result.current.ready).toBe(true)
  expect(play).not.toHaveBeenCalled()
  await act(async () => hook.rerender({ progress: completed }))
  await waitFor(() => expect(play).toHaveBeenCalledTimes(1))
  expect(play.mock.calls[0][0]).toBe('r1')
  expect(hook.result.current.lit.has('r1')).toBe(true)
  hook.unmount()
  resetPlayedMemory()
  renderHook(() => useMoments({ ...props, progress: completed }))
  expect(play).toHaveBeenCalledTimes(1)
})
