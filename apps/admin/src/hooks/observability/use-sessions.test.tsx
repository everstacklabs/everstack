// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { PropsWithChildren } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { listTraceSessions } from '@/server/observability'
import { useTraceSessions } from './use-sessions'

vi.mock('@/server/observability', () => ({ listTraceSessions: vi.fn(), getTraceSession: vi.fn() }))
afterEach(() => { cleanup(); vi.resetAllMocks() })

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
    expect(listTraceSessions).toHaveBeenNthCalledWith(1, { limit: 2, offset: 0 })
    expect(listTraceSessions).toHaveBeenNthCalledWith(2, { limit: 2, offset: 2 })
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
    await waitFor(() => expect(listTraceSessions).toHaveBeenLastCalledWith({ limit: 5, offset: 0 }))
  })
})
