// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { PropsWithChildren } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { listTraceSessions } from '@/server/observability'
import { useTraceSessions } from './use-sessions'

vi.mock('@/server/observability', () => ({ listTraceSessions: vi.fn(), getTraceSession: vi.fn() }))
afterEach(() => { cleanup(); vi.resetAllMocks(); vi.useRealTimers() })

function wrapper() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return ({ children }: PropsWithChildren) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

function page(ids: string[], totalCount: number) {
  return { sessions: ids.map((sessionId) => ({ sessionId })), totalCount } as Awaited<ReturnType<typeof listTraceSessions>>
}

describe('session list pagination', () => {
  it('loads subsequent offsets and stops at totalCount', async () => {
    vi.mocked(listTraceSessions).mockResolvedValueOnce(page(['a', 'b'], 3)).mockResolvedValueOnce(page(['c'], 3))
    const { result } = renderHook(() => useTraceSessions(2), { wrapper: wrapper() })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.totalCount).toBe(3)
    expect(result.current.hasNextPage).toBe(true)
    await act(async () => { await result.current.fetchNextPage() })
    await waitFor(() => expect(result.current.sessions.map((s) => s.sessionId)).toEqual(['a', 'b', 'c']))
    const { startTime, endTime } = vi.mocked(listTraceSessions).mock.calls[0][0]!
    expect(startTime).toBeInstanceOf(Date)
    expect(endTime).toBeInstanceOf(Date)
    expect(endTime!.getTime() - startTime!.getTime()).toBe(24 * 60 * 60 * 1000)
    expect(listTraceSessions).toHaveBeenNthCalledWith(1, { limit: 2, offset: 0, startTime, endTime })
    expect(listTraceSessions).toHaveBeenNthCalledWith(2, { limit: 2, offset: 2, startTime, endTime })
    expect(result.current.hasNextPage).toBe(false)
  })

  it('does not loop on an empty page even when the count is stale', async () => {
    vi.mocked(listTraceSessions).mockResolvedValueOnce(page([], 10))
    const { result } = renderHook(() => useTraceSessions(5), { wrapper: wrapper() })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasNextPage).toBe(false)
    expect(result.current.sessions).toEqual([])
  })

  it('starts a separate first page when page size changes', async () => {
    vi.mocked(listTraceSessions).mockResolvedValue(page(['a'], 1))
    const { result, rerender } = renderHook(({ size }) => useTraceSessions(size), { wrapper: wrapper(), initialProps: { size: 2 } })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    rerender({ size: 5 })
    await waitFor(() => expect(listTraceSessions).toHaveBeenLastCalledWith({ limit: 5, offset: 0, startTime: expect.any(Date), endTime: expect.any(Date) }))
  })
  it('keeps the first window after time advances and renews it on refetch', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    const firstEnd = new Date('2026-12-02T10:00:00Z')
    vi.setSystemTime(firstEnd)
    vi.mocked(listTraceSessions).mockResolvedValue(page(['a', 'b'], 4))
    const { result } = renderHook(() => useTraceSessions(2), { wrapper: wrapper() })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    const firstWindow = { startTime: new Date('2026-12-01T10:00:00Z'), endTime: firstEnd }
    expect(listTraceSessions).toHaveBeenLastCalledWith({ limit: 2, offset: 0, ...firstWindow })
    const nextEnd = new Date('2026-12-02T11:00:00Z')
    vi.setSystemTime(nextEnd)
    await act(async () => { await result.current.fetchNextPage() })
    expect(listTraceSessions).toHaveBeenLastCalledWith({ limit: 2, offset: 2, ...firstWindow })
    await act(async () => { await result.current.refetch() })
    const nextWindow = { startTime: new Date('2026-12-01T11:00:00Z'), endTime: nextEnd }
    expect(listTraceSessions).toHaveBeenNthCalledWith(3, { limit: 2, offset: 0, ...nextWindow })
    expect(listTraceSessions).toHaveBeenNthCalledWith(4, { limit: 2, offset: 2, ...nextWindow })
  })

})
