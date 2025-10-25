import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useEffect, useRef } from 'react'
import { streamTraces } from '@/server/traces'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { TracesControls } from '@/components/traces/traces-controls'
import { TracesTable } from '@/components/traces/traces-table'
import { TIME_RANGE_LABELS, calculateTimeRange, shouldBeLiveMode } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { timestampFromDate, create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'

// URL search params schema
const tracesSearchSchema = z.object({
    live: z.string().optional().default('true'),
    range: z.enum(Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]]).optional().default('15m'),
    from: z.string().optional(),
    to: z.string().optional(),
    query: z.string().optional(),
    trace: z.string().optional(), // Selected trace ID
})

export const Route = createFileRoute('/observability/traces')({
    component: Traces,
    validateSearch: tracesSearchSchema,
})

function Traces() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    const isLiveMode = search.live === 'true'
    const timeRange = (search.range || '15m') as TimeRangePreset

    // Calculate custom range
    const customRange = useMemo(() => {
        if (search.from && search.to) {
            return {
                start: new Date(search.from),
                end: new Date(search.to)
            }
        }
        return null
    }, [search.from, search.to])

    // Auto-switch between live and paused mode based on time range
    // Only auto-switch when time range changes, not when user manually toggles
    const prevTimeRangeRef = useRef(timeRange)
    const prevCustomRangeRef = useRef(customRange)

    useEffect(() => {
        // Check if time range actually changed (not just mode toggle)
        const timeRangeChanged = prevTimeRangeRef.current !== timeRange
        const customRangeChanged = JSON.stringify(prevCustomRangeRef.current) !== JSON.stringify(customRange)

        if (timeRangeChanged || customRangeChanged) {
            const shouldBeLive = shouldBeLiveMode(timeRange, customRange)

            // Only navigate if there's a mismatch
            if (isLiveMode !== shouldBeLive) {
                navigate({
                    search: (prev) => ({
                        ...prev,
                        live: shouldBeLive ? 'true' : 'false'
                    }),
                    replace: true, // Use replace to avoid cluttering history
                })
            }

            // Update refs
            prevTimeRangeRef.current = timeRange
            prevCustomRangeRef.current = customRange
        }
    }, [timeRange, customRange, isLiveMode, navigate])

    // Calculate time range - for presets, round to nearest minute to ensure cache stability
    const { from, to } = useMemo(() => {
        if (customRange) {
            // Custom range: use exact timestamps from URL
            return {
                from: customRange.start.toISOString(),
                to: customRange.end.toISOString()
            }
        }

        // Preset range: round to nearest minute for cache stability across route switches
        const now = new Date()
        now.setSeconds(0, 0) // Round to minute
        const result = calculateTimeRange(timeRange, null)

        return {
            from: result.from,
            to: now.toISOString() // Use rounded 'now' for consistent cache key
        }
    }, [timeRange, customRange])

    // Check if instance has any historical data (for empty state messaging)
    const { hasInstanceData } = useInstanceHasData('traces')

    // Use streaming query hook
    const { data: traces = [], isLoading, isFetching, refetch } = useStreamingQuery<Trace>({
        queryKeyPrefix: 'traces',
        from,
        to,
        isLiveMode,
        streamFn: async function* (signal) {
            const fromTime = timestampFromDate(new Date(from))
            const toTimestamp = isLiveMode ? undefined : timestampFromDate(new Date(to))

            const request = create(ListTracesRequestSchema, {
                from: fromTime,
                to: toTimestamp,
                limit: 500,
                offset: 0,
                tenantId: '',
                model: '',
                provider: '',
                statusCode: '',
            })

            for await (const trace of streamTraces(request, { signal })) {
                yield trace
            }
        },
        getItemId: (trace) => trace.traceId,
        getItemTimestamp: (trace) => trace.startTime?.seconds ? Number(trace.startTime.seconds) * 1000 : 0,
        queryOptions: {
            staleTime: isLiveMode ? 0 : 30000,
        }
    })

    // Client-side sorting + time filtering
    const sortedTraces = useMemo(() => {
        const fromTime = new Date(from).getTime()
        const toTime = new Date(to).getTime()

        // Helper to convert Timestamp to milliseconds
        const timestampToMs = (ts: any): number => {
            if (!ts) return 0
            if (typeof ts.toDate === 'function') return ts.toDate().getTime()
            if (ts.seconds) return Number(ts.seconds) * 1000
            return new Date(ts).getTime()
        }

        return [...traces]
            .filter(trace => {
                if (!trace.startTime) return false
                const traceTime = timestampToMs(trace.startTime)

                // In live mode, only filter by 'from' to allow new traces to appear
                // In paused mode, filter by both 'from' and 'to' to prevent stale data
                if (isLiveMode) {
                    return traceTime >= fromTime
                } else {
                    return traceTime >= fromTime && traceTime <= toTime
                }
            })
            .sort((a, b) => {
                const aTime = timestampToMs(a.startTime)
                const bTime = timestampToMs(b.startTime)
                return bTime - aTime
            })
    }, [traces, from, to, isLiveMode])

    // Only show loading if we're fetching AND don't have any data (prevents flash with cached data)
    const showLoading = !isLiveMode && (isLoading || isFetching) && traces.length === 0

    return (
        <div className="flex flex-col h-full w-full gap-2">
            {/* Mode Controls */}
            <TracesControls isLoading={showLoading} onRefresh={() => {
                refetch({ cancelRefetch: false })
            }} />

            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <TracesTable
                    pageTraces={sortedTraces}
                    isLiveMode={isLiveMode}
                    isLoading={showLoading}
                    selectedTraceId={search.trace}
                    hasInstanceData={hasInstanceData}
                />
            </div>
        </div>
    )
}


