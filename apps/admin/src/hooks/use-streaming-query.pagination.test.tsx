// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'
import {
  useStreamingQuery,
  type UseStreamingQueryOptions,
} from './use-streaming-query'

function gate() {
  let open!: () => void
  const wait = new Promise<void>((resolve) => {
    open = resolve
  })
  return { wait, open }
}

function mount(
  streamFn: UseStreamingQueryOptions<string>['streamFn'],
  live = true,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return renderHook(
    (filter: string) =>
      useStreamingQuery({
        queryKeyExtra: { filter },
        queryKeyPrefix: 'logs',
        from: '2026-01-01T00:00:00Z',
        to: '2026-01-02T00:00:00Z',
        isLiveMode: live,
        enableInfiniteScroll: true,
        pageSize: 2,
        streamFn,
        getItemId: (row) => row.split(':')[0]!,
        getItemTimestamp: () => Date.parse('2026-01-01T12:00:00Z'),
      }),
    {
      initialProps: 'first',
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    },
  )
}

describe('streaming history', () => {
  it('keeps older pages when the live stream updates a row', async () => {
    const update = gate()
    const { result, unmount } = mount(async function* (_, offset) {
      if (offset) {
        yield 'c'
        return
      }
      yield 'a'
      yield 'b'
      await update.wait
      yield 'a:done'
    })
    await waitFor(() => expect(result.current.data).toHaveLength(2))
    await act(async () => {
      await result.current.fetchNextPage()
    })
    await waitFor(() => expect(result.current.data).toContain('c'))
    update.open()
    await waitFor(() => expect(result.current.data).toContain('a:done'))
    expect(result.current.data?.slice().sort()).toEqual(['a:done', 'b', 'c'])
    unmount()
  })

  it('keeps live inserts during a page read and continues past overlap', async () => {
    const update = gate()
    const page = gate()
    const { result, unmount } = mount(async function* (_, offset) {
      if (offset) {
        await page.wait
        yield 'b'
        yield 'c'
        return
      }
      yield 'a'
      yield 'b'
      await update.wait
      yield 'new'
    })
    await waitFor(() => expect(result.current.data).toHaveLength(2))
    let pending!: Promise<void>
    act(() => {
      pending = result.current.fetchNextPage()
    })
    update.open()
    await waitFor(() => expect(result.current.data).toContain('new'))
    page.open()
    await act(async () => {
      await pending
    })
    await waitFor(() => expect(result.current.data).toContain('c'))
    expect(result.current.data?.slice().sort()).toEqual(['a', 'b', 'c', 'new'])
    expect(result.current.hasMore).toBe(true)
    unmount()
  })

  it('does not carry previous results into an empty live filter or accept its stale page', async () => {
    const page = gate()
    const tail = gate()
    let pageSignal: AbortSignal | undefined
    let first = true
    const { result, rerender, unmount } = mount(
      async function* (signal, offset) {
        if (offset) {
          pageSignal = signal
          await page.wait
          yield 'stale'
        } else if (first) {
          first = false
          yield 'a'
          yield 'b'
        } else {
          await tail.wait
        }
      },
    )
    await waitFor(() => expect(result.current.data).toHaveLength(2))
    let pending!: Promise<void>
    act(() => {
      pending = result.current.fetchNextPage()
    })
    rerender('empty')
    expect(pageSignal?.aborted).toBe(true)
    expect(result.current.data).toBeUndefined()
    page.open()
    await act(async () => {
      await pending
    })
    expect(result.current.data).toBeUndefined()
    tail.open()
    unmount()
  })

  it('allows retrying a failed page at the same offset', async () => {
    const offsets: number[] = []
    const { result, unmount } = mount(async function* (_, offset = 0) {
      offsets.push(offset)
      if (!offset) {
        yield 'a'
        yield 'b'
        return
      }
      if (offsets.length === 2) throw new Error('timeout')
      yield 'c'
    }, false)
    await waitFor(() => expect(result.current.data).toHaveLength(2))
    await act(async () => {
      await result.current.fetchNextPage()
    })
    expect(result.current.pageError?.message).toBe('timeout')
    await act(async () => {
      await result.current.fetchNextPage()
    })
    await waitFor(() => expect(result.current.data).toContain('c'))
    expect(result.current.hasMore).toBe(false)
    expect(offsets).toEqual([0, 2, 2])
    unmount()
  })
})
