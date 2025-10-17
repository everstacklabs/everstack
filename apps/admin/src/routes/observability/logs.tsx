import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useRef, useEffect } from 'react'
import { useQuery, useQueryClient, keepPreviousData } from '@tanstack/react-query'
import { streamLogs } from '@/server/logs'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogsTable } from '@/components/logs/logs-table'
import { LogsControls } from '@/components/logs/logs-controls'
import { useLogsStore } from '@/stores/logs-store'
import { calculateTimeRange } from '@/lib/time-ranges'

export const Route = createFileRoute('/observability/logs')({
    component: Logs,
})

function Logs() {
    const qc = useQueryClient()
    const { isLiveMode, timeRange, customRange } = useLogsStore()

    // Calculate time range - always used as lookback window
    // In live mode: stream logs within this time window
    // In paused mode: fetch logs once for this time window
    const { from, to } = useMemo(() => {
        return calculateTimeRange(timeRange, customRange)
    }, [timeRange, customRange])

    const queryKey = useMemo(() =>
        ['logs', { pageSize: 100, isLive: isLiveMode, from, to }],
        [isLiveMode, from, to]
    )

    const { data: logs = [], isLoading, isFetching } = useQuery<RequestLog[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: RequestLog[] = []
            const seen = new Set<string>()

            // In historical mode, set a timeout to close the stream after initial batch
            // The backend sends all initial logs quickly, then waits 2s before tailing
            // We'll close after 1 second of inactivity to get all initial logs
            let inactivityTimeout: NodeJS.Timeout | null = null
            const streamController = new AbortController()

            const resetInactivityTimeout = () => {
                if (!isLiveMode && acc.length > 0) {
                    if (inactivityTimeout) clearTimeout(inactivityTimeout)

                    inactivityTimeout = setTimeout(() => {
                        // No logs for 1 second = initial batch complete
                        streamController.abort()
                    }, 1000)
                }
            }

            try {
                // In historical mode, connect abort signals
                if (!isLiveMode) {
                    signal?.addEventListener('abort', () => streamController.abort())
                    streamController.signal.addEventListener('abort', () => {
                        if (inactivityTimeout) clearTimeout(inactivityTimeout)
                    })
                }

                for await (const log of streamLogs({
                    pageSize: 100,
                    from,
                    to,
                }, { signal: isLiveMode ? signal : streamController.signal })) {
                    if (!log.correlationId) continue

                    // Check if this log already exists (status update)
                    const existingIndex = acc.findIndex(l => l.correlationId === log.correlationId)
                    if (existingIndex >= 0) {
                        // Update existing log
                        acc[existingIndex] = log
                    } else {
                        // New log
                        seen.add(log.correlationId)
                        acc.unshift(log)
                        if (acc.length > 500) acc.pop()
                    }
                    qc.setQueryData(queryKey, acc.slice())

                    // Reset inactivity timeout after each log in historical mode
                    resetInactivityTimeout()
                }
            } catch (err) {
                // AbortError is expected when we close the stream in historical mode
                if (err instanceof Error && err.name !== 'AbortError') {
                    throw err
                }
            } finally {
                if (inactivityTimeout) clearTimeout(inactivityTimeout)
            }

            return acc
        },
        refetchOnWindowFocus: false, // Don't refetch on focus to avoid interruptions
        refetchOnMount: true,
        staleTime: isLiveMode ? 0 : Infinity, // Always fresh in live mode, never stale in paused
        placeholderData: isLiveMode ? keepPreviousData : undefined, // Only keep previous data in live mode for smooth transitions
    })

    // Track newly arrived ids to highlight for a short time
    const initializedRef = useRef(false)
    const seenRef = useRef<Set<string>>(new Set())
    const addedAtRef = useRef<Map<string, number>>(new Map())
    const now = Date.now()

    // Reset tracking refs when time range or mode changes (prevents stale data)
    useEffect(() => {
        initializedRef.current = false
        seenRef.current.clear()
        addedAtRef.current.clear()
    }, [from, to, isLiveMode])

    if (logs.length > 0) {
        if (!initializedRef.current) {
            for (const log of logs) {
                if (log.correlationId) seenRef.current.add(log.correlationId)
            }
            initializedRef.current = true
        } else {
            for (const log of logs) {
                if (log.correlationId && !seenRef.current.has(log.correlationId)) {
                    seenRef.current.add(log.correlationId)
                    addedAtRef.current.set(log.correlationId, now)
                }
            }
        }
    }

    // Client-side sorting + incrementally reveal more ("Show more")
    // const [visibleCount, setVisibleCount] = useState(25)
    // const incrementBy = 100
    const sortedLogs = useMemo(() => {
        return [...logs].sort((a, b) => {
            const aTime = a.timestamp?.seconds ? Number(a.timestamp.seconds) * 1000 : 0
            const bTime = b.timestamp?.seconds ? Number(b.timestamp.seconds) * 1000 : 0
            return bTime - aTime
        })
    }, [logs])
    // const total = sortedLogs.length
    // const pageLogs = sortedLogs.slice(0, visibleCount)
    // const hasMore = visibleCount < total

    return (
        <div className="flex flex-col h-full w-full gap-">
            {/* Mode Controls */}
            <LogsControls isLoading={isLoading || isFetching} onRefresh={() => {
                qc.invalidateQueries({ queryKey: ['logs'] })
            }} />

            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <LogsTable pageLogs={sortedLogs} isLiveMode={isLiveMode} />
            </div>
        </div>
    )
}
