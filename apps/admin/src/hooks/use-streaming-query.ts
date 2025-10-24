import { useState, useEffect, useMemo } from 'react'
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
     * Debounce delay in milliseconds (default: 500)
     */
    debounceMs?: number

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
    debounceMs = 500,
    queryOptions = {},
}: UseStreamingQueryOptions<T>) {
    const qc = useQueryClient()

    // Debounce the time range to prevent rapid query cancellations
    const [debouncedFrom, setDebouncedFrom] = useState(from)
    const [debouncedTo, setDebouncedTo] = useState(to)

    useEffect(() => {
        const timer = setTimeout(() => {
            setDebouncedFrom(from)
            setDebouncedTo(to)
        }, debounceMs)

        return () => clearTimeout(timer)
    }, [from, to, debounceMs])

    // Build query key with debounced values
    const queryKey = useMemo(
        () => [queryKeyPrefix, { from: debouncedFrom, to: debouncedTo }],
        [queryKeyPrefix, debouncedFrom, debouncedTo]
    )

    // Streaming query
    const query = useQuery<T[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: T[] = []
            const seen = new Set<string>()
            const toTime = new Date(debouncedTo).getTime()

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
        refetchOnMount: false,
        enabled: true,
        staleTime: queryOptions.staleTime ?? 0,
        gcTime: queryOptions.gcTime ?? (isLiveMode ? 0 : 5 * 60 * 1000),
        placeholderData: keepPreviousData,
    })

    return {
        ...query,
        debouncedFrom,
        debouncedTo,
    }
}

