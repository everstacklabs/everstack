import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useRef, useEffect } from 'react'
import { streamLogs } from '@/server/logs'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogsTable } from '@/components/logs/logs-table'
import { LogsControls } from '@/components/logs/logs-controls'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { useStreamingQuery } from '@/hooks/use-streaming-query'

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
    const search = Route.useSearch()

    const isLiveMode = search.live === 'true'
    const timeRange = (search.range || '15m') as TimeRangePreset

    const customRange = useMemo(() => {
        if (search.from && search.to) {
            return {
                start: new Date(search.from),
                end: new Date(search.to)
            }
        }
        return null
    }, [search.from, search.to])

    const timeRangeRef = useRef<{ key: string; from: string; to: string } | null>(null)

    const { stableFrom, stableTo } = useMemo(() => {
        // Create a cache key from the inputs
        const cacheKey = customRange
            ? `custom-${customRange.start.getTime()}-${customRange.end.getTime()}`
            : `preset-${timeRange}`

        // If cache key matches, reuse cached values
        if (timeRangeRef.current && timeRangeRef.current.key === cacheKey) {
            return {
                stableFrom: timeRangeRef.current.from,
                stableTo: timeRangeRef.current.to
            }
        }

        // Calculate new range and cache it
        const result = calculateTimeRange(timeRange, customRange)
        timeRangeRef.current = { key: cacheKey, from: result.from, to: result.to }

        return {
            stableFrom: result.from,
            stableTo: result.to
        }
    }, [timeRange, customRange])

    // Use streaming query hook
    const { data: logs = [], isLoading, isFetching, refetch, debouncedFrom, debouncedTo } = useStreamingQuery<RequestLog>({
        queryKeyPrefix: 'logs',
        from: stableFrom,
        to: stableTo,
        isLiveMode,
        streamFn: (signal) => streamLogs({
            pageSize: 100,
            from: stableFrom,
            to: stableTo,
        }, { signal }),
        getItemId: (log) => log.correlationId,
        getItemTimestamp: (log) => log.timestamp?.seconds ? Number(log.timestamp.seconds) * 1000 : 0,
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
    }, [debouncedFrom, debouncedTo, isLiveMode])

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

    const sortedLogs = useMemo(() => {
        const fromTime = new Date(debouncedFrom).getTime()
        const toTime = new Date(debouncedTo).getTime()

        return [...logs]
            .filter(log => {
                if (!log.timestamp?.seconds) return false
                const logTime = Number(log.timestamp.seconds) * 1000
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
    }, [logs, debouncedFrom, debouncedTo, isLiveMode])

    return (
        <div className="flex flex-col h-full w-full gap-">
            <LogsControls isLoading={isLoading || isFetching} onRefresh={() => {
                refetch({ cancelRefetch: false })
            }} />
            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <LogsTable
                    pageLogs={sortedLogs}
                    isFetching={!isLiveMode && isFetching}
                    isLiveMode={isLiveMode}
                    isLoading={(isLoading || isFetching) && !isLiveMode}
                    selectedLogId={search.log}
                />
            </div>
        </div>
    )
}
