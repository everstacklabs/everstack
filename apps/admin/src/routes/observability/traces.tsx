import { createFileRoute } from '@tanstack/react-router'
import { useMemo } from 'react'
import { streamTraces } from '@/server/traces'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { TracesControls } from '@/components/traces/traces-controls'
import { TracesTable } from '@/components/traces/traces-table'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { timestampFromDate, create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { useStreamingQuery } from '@/hooks/use-streaming-query'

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

    const isLiveMode = search.live === 'true'

    // Calculate time range
    const { from, to } = useMemo(() => {
        if (search.from && search.to) {
            return {
                from: search.from,
                to: search.to,
            }
        }
        return calculateTimeRange(search.range || '15m')
    }, [search.from, search.to, search.range])

    // Use streaming query hook
    const { data: traces = [], isLoading, isFetching, refetch, debouncedFrom, debouncedTo } = useStreamingQuery<Trace>({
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
        const fromTime = new Date(debouncedFrom).getTime()
        const toTime = new Date(debouncedTo).getTime()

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
    }, [traces, debouncedFrom, debouncedTo, isLiveMode])

    return (
        <div className="flex flex-col h-full w-full gap-">
            {/* Mode Controls */}
            <TracesControls isLoading={isLoading || isFetching} onRefresh={() => {
                refetch({ cancelRefetch: false })
            }} />

            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <TracesTable
                    pageTraces={sortedTraces}
                    isLiveMode={isLiveMode}
                    isLoading={(isLoading || isFetching) && !isLiveMode}
                    selectedTraceId={search.trace}
                />
            </div>
        </div>
    )
}

