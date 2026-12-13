// @vitest-environment jsdom
import { renderHook, act } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { timestampMs, useObservabilityRange } from './use-observability-range'

afterEach(() => {
  vi.useRealTimers()
})

it('keeps the live RPC stable and captures the full current minute on pause and refresh', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-01T12:00:27.999Z'))
  const { result, rerender, unmount } = renderHook(
    (live) => useObservabilityRange('15m', live),
    {
      initialProps: true,
    },
  )
  act(() => vi.advanceTimersByTime(10_000))
  expect(result.current.from).toBe('2026-01-01T11:45:37.999Z')
  expect(result.current.stableFrom).toBe('2026-01-01T11:45:27.999Z')
  rerender(false)
  expect(result.current.stableTo).toBe('2026-01-01T12:00:37.999Z')
  act(() => vi.advanceTimersByTime(5000))
  expect(result.current.to).toBe('2026-01-01T12:00:37.999Z')
  act(() => result.current.refresh(vi.fn()))
  expect(result.current.to).toBe('2026-01-01T12:00:42.999Z')
  unmount()
})

it('distinguishes rows inside one second', () => {
  expect(timestampMs({ seconds: 1n, nanos: 750_000_000 })).toBe(1750)
})
