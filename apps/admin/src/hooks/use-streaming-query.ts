import { useMemo, useState, useEffect, useCallback, useRef } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'

export interface UseStreamingQueryOptions<T> {
    /**
     * Base query key prefix (e.g., 'logs' or 'traces')
     */
    queryKeyPrefix: string

    /**
     * Start time (ISO string)
     */
    from: string

    /**
     * End time (ISO string)
     */
    to: string

    /**
     * Whether in live mode (streaming) or paused mode (historical)
     */
    isLiveMode: boolean

    /**
     * Streaming function that yields items
     */
    streamFn: (signal?: AbortSignal, offset?: number, limit?: number) => AsyncGenerator<T, void, unknown>

    /**
     * Function to extract unique ID from item
     */
    getItemId: (item: T) => string

    /**
     * Function to extract timestamp from item (in milliseconds)
     */
    getItemTimestamp: (item: T) => number

    /**
     * Enable infinite scroll pagination
     */
    enableInfiniteScroll?: boolean

    /**
     * Page size for pagination (default: 500)
     */
    pageSize?: number

    /**
     * Extra values to include in query key (triggers re-fetch on change)
     */
    queryKeyExtra?: Record<string, unknown>

    /**
     * Additional query options
     */
    queryOptions?: {
        staleTime?: number
        gcTime?: number
    }
}

interface StreamPage<T> {
    rows: T[]
    nextOffset: number | null
}

export function useStreamingQuery<T>({
    queryKeyPrefix,
    from,
    to,
    isLiveMode,
    streamFn,
    getItemId,
    getItemTimestamp,
    enableInfiniteScroll = false,
    pageSize = 500,
    queryKeyExtra,
    queryOptions = {},
}: UseStreamingQueryOptions<T>) {
    const qc = useQueryClient()

    // Stable serialization of extra key for memoization
    const extraKeyStr = JSON.stringify(queryKeyExtra ?? {})

    // Build query key directly from props (no debouncing to avoid cache misses)
    // Include isLiveMode to prevent cache reuse when switching between live/paused modes
    const queryKey = useMemo(
        () => [queryKeyPrefix, { from, to, live: isLiveMode, pageSize }, extraKeyStr],
        [queryKeyPrefix, from, to, isLiveMode, pageSize, extraKeyStr],
    )

    const inFlight = useRef<AbortController | null>(null)
    const [isFetchingMore, setIsFetchingMore] = useState(false)
    const [pageError, setPageError] = useState<Error | null>(null)

    useEffect(() => {
        setIsFetchingMore(false)
        setPageError(null)
        return () => {
            inFlight.current?.abort()
            inFlight.current = null
        }
    }, [queryKey])

    const query = useQuery<StreamPage<T>>({
        queryKey,
        queryFn: async ({ signal }) => {
            const end = Date.parse(to)
            const limit = enableInfiniteScroll ? pageSize : undefined
            let received = 0
            for await (const item of streamFn(signal, 0, limit)) {
                signal.throwIfAborted()
                received++
                const id = getItemId(item)
                if (!id || (!isLiveMode && getItemTimestamp(item) > end)) continue

                // The tail and historical reads can finish in either order.
                // Always merge into the current cache, including on refetch.
                qc.setQueryData<StreamPage<T>>(queryKey, (current) => {
                    const rows = current?.rows.slice() ?? []
                    const index = rows.findIndex((row) => getItemId(row) === id)
                    if (index === -1) rows.unshift(item)
                    else rows[index] = item
                    if (!enableInfiniteScroll && rows.length > 500) rows.pop()
                    return {
                        rows,
                        nextOffset: current ? current.nextOffset : pageSize,
                    }
                })
            }

            signal.throwIfAborted()
            const current = qc.getQueryData<StreamPage<T>>(queryKey)
            if (!current) return { rows: [], nextOffset: null }
            return received < pageSize ? { ...current, nextOffset: null } : current
        },
        refetchOnMount: isLiveMode,
        staleTime: queryOptions.staleTime ?? Infinity,
        gcTime: queryOptions.gcTime ?? 30 * 60 * 1000,
        // A live stream with zero matches never completes. Carrying previous
        // results across a filter change would display unrelated rows forever.
        placeholderData: (previous, previousQuery) => {
            if (
                previousQuery?.queryKey[0] === queryKeyPrefix &&
                previousQuery.queryKey[2] === extraKeyStr
            ) return previous
        },
    })

    const hasMore =
        enableInfiniteScroll &&
        !query.isPlaceholderData &&
        query.data?.nextOffset != null &&
        query.data.rows.length >= pageSize

    const fetchNextPage = useCallback(async () => {
        if (!hasMore || inFlight.current) return
        const offset = qc.getQueryData<StreamPage<T>>(queryKey)?.nextOffset
        if (offset == null) return

        const controller = new AbortController()
        inFlight.current = controller
        setIsFetchingMore(true)
        setPageError(null)
        const timeout = setTimeout(() => controller.abort(), 30000)
        try {
            const page: T[] = []
            const end = Date.parse(to)
            let received = 0
            for await (const item of streamFn(controller.signal, offset, pageSize)) {
                controller.signal.throwIfAborted()
                received++
                if (getItemId(item) && (isLiveMode || getItemTimestamp(item) <= end)) page.push(item)
            }
            controller.signal.throwIfAborted()
            qc.setQueryData<StreamPage<T>>(queryKey, (current) => {
                if (!current || current.nextOffset !== offset) return current
                const seen = new Set(current.rows.map(getItemId))
                const rows = current.rows.slice()
                for (const item of page) {
                    const id = getItemId(item)
                    if (seen.has(id)) continue // Prefer a newer live version.
                    seen.add(id)
                    rows.push(item)
                }
                // Live inserts can push already-seen rows onto the next page.
                // Only a short server response indicates the end of history.
                return { rows, nextOffset: received < pageSize ? null : offset + pageSize }
            })
        } catch (error) {
            if (inFlight.current === controller) {
                setPageError(error instanceof Error ? error : new Error('Could not load older rows'))
            }
        } finally {
            clearTimeout(timeout)
            if (inFlight.current === controller) {
                inFlight.current = null
                setIsFetchingMore(false)
            }
        }
    }, [hasMore, pageSize, streamFn, getItemId, getItemTimestamp, to, isLiveMode, qc, queryKey])

    return {
        ...query,
        data: query.data?.rows,
        fetchNextPage,
        pageError,
        hasMore,
        isFetchingMore,
    }
}
