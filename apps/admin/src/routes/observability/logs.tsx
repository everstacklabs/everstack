import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useRef, useEffect } from 'react'
import { useQuery, useQueryClient, keepPreviousData } from '@tanstack/react-query'
import { streamLogs } from '@/server/logs'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogsTable } from '@/components/logs/logs-table'
import { LogsControls } from '@/components/logs/logs-controls'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'

// URL search params schema
const logsSearchSchema = z.object({
    live: z.string().optional().default('true'),
    range: z.enum(Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]]).optional().default('15m'),
    from: z.string().optional(),
    to: z.string().optional(),
    query: z.string().optional(),
    log: z.string().optional(), // Selected log correlation ID
})

export const Route = createFileRoute('/observability/logs')({
    component: Logs,
    validateSearch: logsSearchSchema,
})

function Logs() {
    const qc = useQueryClient()
    const search = Route.useSearch()

    // Parse URL params
    const isLiveMode = search.live === 'true'
    const timeRange = search.range as TimeRangePreset

    // Handle custom time range from URL params
    const customRange = search.from && search.to ? {
        start: new Date(search.from),
        end: new Date(search.to)
    } : null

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

    const { data: logs = [], isLoading, isFetching, refetch } = useQuery<RequestLog[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: RequestLog[] = []
            const seen = new Set<string>()

            // In historical mode, set a timeout to close the stream after initial batch
            // The backend sends all initial logs quickly, then waits before tailing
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
                // In historical mode, connect stream controller for inactivity-based abort
                if (!isLiveMode) {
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

    // Client-side sorting + time filtering
    // Filter logs to only show those within the current time range (handles keepPreviousData stale data)
    // const [visibleCount, setVisibleCount] = useState(25)
    // const incrementBy = 100
    const sortedLogs = useMemo(() => {
        // Parse from/to as timestamps for filtering
        const fromTime = new Date(from).getTime()
        const toTime = new Date(to).getTime()

        return [...logs]
            .filter(log => {
                if (!log.timestamp?.seconds) return false
                const logTime = Number(log.timestamp.seconds) * 1000
                // In live mode, only filter by 'from' to allow new logs to appear
                // In paused mode, filter by both 'from' and 'to' to prevent stale data
                if (isLiveMode) {
                    return logTime >= fromTime
                } else {
                    return logTime >= fromTime && logTime <= toTime
                }
            })
            .sort((a, b) => {
                const aTime = a.timestamp?.seconds ? Number(a.timestamp.seconds) * 1000 : 0
                const bTime = b.timestamp?.seconds ? Number(b.timestamp.seconds) * 1000 : 0
                return bTime - aTime
            })
    }, [logs, from, to, isLiveMode])

    return (
        <div className="flex flex-col h-full w-full gap-">
            {/* Mode Controls */}
            <LogsControls isLoading={isLoading || isFetching} onRefresh={() => {
                refetch({ cancelRefetch: false })
            }} />

            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <LogsTable
                    pageLogs={sortedLogs}
                    isLiveMode={isLiveMode}
                    isLoading={(isLoading || isFetching) && !isLiveMode}
                    selectedLogId={search.log}
                />
            </div>
        </div>
    )
}
