import { useMemo } from 'react'
import { useQuery, useQueryClient, keepPreviousData } from '@tanstack/react-query'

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
    streamFn: (signal?: AbortSignal) => AsyncGenerator<T, void, unknown>

    /**
     * Function to extract unique ID from item
     */
    getItemId: (item: T) => string

    /**
     * Function to extract timestamp from item (in milliseconds)
     */
    getItemTimestamp: (item: T) => number

    /**
     * Additional query options
     */
    queryOptions?: {
        staleTime?: number
        gcTime?: number
    }
}

export function useStreamingQuery<T>({
    queryKeyPrefix,
    from,
    to,
    isLiveMode,
    streamFn,
    getItemId,
    getItemTimestamp,
    queryOptions = {},
}: UseStreamingQueryOptions<T>) {
    const qc = useQueryClient()

    // Build query key directly from props (no debouncing to avoid cache misses)
    // Include isLiveMode to prevent cache reuse when switching between live/paused modes
    const queryKey = useMemo(
        () => [queryKeyPrefix, { from, to, live: isLiveMode }],
        [queryKeyPrefix, from, to, isLiveMode]
    )

    // Streaming query
    const query = useQuery<T[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: T[] = []
            const seen = new Set<string>()
            const toTime = new Date(to).getTime()

            try {
                for await (const item of streamFn(signal)) {
                    const itemId = getItemId(item)
                    if (!itemId) continue

                    // In paused mode, stop when we've received items beyond the 'to' time
                    if (!isLiveMode) {
                        const itemTime = getItemTimestamp(item)
                        if (itemTime > toTime) {
                            break
                        }
                    }

                    // Check if this item already exists (status update)
                    const existingIndex = acc.findIndex(
                        (i) => getItemId(i) === itemId
                    )
                    if (existingIndex >= 0) {
                        // Update existing item
                        acc[existingIndex] = item
                    } else {
                        // New item
                        seen.add(itemId)
                        acc.unshift(item)
                        if (acc.length > 500) acc.pop()
                    }

                    // Update cache immediately for real-time UI
                    qc.setQueryData(queryKey, acc.slice())
                }
            } catch (err) {
                // AbortError is expected when React Query cancels the request
                if (err instanceof Error && err.name !== 'AbortError') {
                    throw err
                }
            }

            return acc
        },
        refetchOnWindowFocus: false,
        refetchOnMount: false, // Don't refetch on mount - rely on cache
        enabled: true,
        // Data never goes stale - only refetch on manual refresh or query key change
        // This prevents expensive re-queries when switching routes
        staleTime: queryOptions.staleTime ?? Infinity,
        // Keep cache for 5 minutes to persist data across route switches
        gcTime: queryOptions.gcTime ?? 5 * 60 * 1000,
        // Always keep previous data to prevent flashing during route switches
        placeholderData: keepPreviousData,
    })

    return query
}

