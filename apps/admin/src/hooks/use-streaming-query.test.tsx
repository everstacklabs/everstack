// @vitest-environment jsdom

import type { PropsWithChildren } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { expect, it } from 'vitest'
import { useStreamingQuery } from './use-streaming-query'

it('keeps existing rows during refetch and until a new time range starts streaming', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  let releaseNewRange!: () => void
  const newRangeReady = new Promise<void>((resolve) => { releaseNewRange = resolve })
  let calls = 0
  async function* firstRange(): AsyncGenerator<string> {
    if (++calls === 1) {
      yield 'a'
      yield 'b'
    } else {
      yield 'c'
    }
  }
  async function* secondRange(): AsyncGenerator<string> {
    await newRangeReady
    yield 'x'
  }

  const { result, rerender, unmount } = renderHook(({ from, streamFn }) => useStreamingQuery({
    queryKeyPrefix: 'logs',
    from,
    to: '2026-01-03',
    isLiveMode: true,
    getItemId: (row) => row,
    getItemTimestamp: () => 0,
    streamFn,
  }), { wrapper, initialProps: { from: '2026-01-01', streamFn: firstRange } })

  try {
    await waitFor(() => expect(result.current.data).toEqual(['b', 'a']))
    await act(async () => { await result.current.refetch() })
    await waitFor(() => expect(result.current.data).toEqual(['c', 'b', 'a']))

    rerender({ from: '2026-01-02', streamFn: secondRange })
    expect(result.current.data).toEqual(['c', 'b', 'a'])
    releaseNewRange()
    await waitFor(() => expect(result.current.data).toEqual(['x']))
  } finally {
    releaseNewRange()
    unmount()
    client.clear()
  }
})
