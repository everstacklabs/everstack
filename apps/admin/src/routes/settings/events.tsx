import { createFileRoute } from '@tanstack/react-router'
import { useMemo } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { streamEvents } from '@/server/events'
import type { Event } from '@everstack/proto/everstack/events/v1/events_service_pb'
import { EventsTable } from '@/components/events/events-table'
import { EventsControls } from '@/components/events/events-controls'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'

// URL search params schema
const eventsSearchSchema = z.object({
    range: z.enum(Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]]).optional().default('24h'),
    from: z.string().optional(),
    to: z.string().optional(),
    query: z.string().optional(),
})

export const Route = createFileRoute('/settings/events')({
    component: Events,
    validateSearch: eventsSearchSchema,
})

function Events() {
    const qc = useQueryClient()
    const search = Route.useSearch()
    const timeRange = (search.range || '24h') as TimeRangePreset

    const customRange = useMemo(() => {
        if (search.from && search.to) {
            return {
                start: new Date(search.from),
                end: new Date(search.to)
            }
        }
        return null
    }, [search.from, search.to])

    // Calculate time range
    const { stableFrom, stableTo } = useMemo(() => {
        if (customRange) {
            return {
                stableFrom: customRange.start.toISOString(),
                stableTo: customRange.end.toISOString()
            }
        }

        const now = new Date()
        const result = calculateTimeRange(timeRange, null)

        return {
            stableFrom: result.from,
            stableTo: now.toISOString()
        }
    }, [timeRange, customRange])

    const queryKey = useMemo(() => ['events', { from: stableFrom, to: stableTo }], [stableFrom, stableTo])

    // Fetch events — stream never closes (server keeps connection open),
    // so we push data into the cache progressively as it arrives.
    const { data: events = [], refetch, error } = useQuery<Event[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: Event[] = []
            const seen = new Set<string>()
            try {
                for await (const ev of streamEvents({
                    pageSize: 500,
                    from: stableFrom,
                    to: stableTo,
                }, { signal })) {
                    if (!ev.id || seen.has(ev.id)) continue
                    seen.add(ev.id)
                    acc.push(ev)
                    qc.setQueryData(queryKey, acc.slice())
                }
            } catch (err) {
                if (err instanceof Error && err.name === 'AbortError') return acc
                throw err
            }
            return acc
        },
        refetchOnWindowFocus: false,
        refetchOnMount: true,
        staleTime: 30000,
    })

    // Client-side sorting (newest first)
    const sortedEvents = useMemo(() => {
        return [...events]
            .sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
    }, [events])

    const showLoading = events.length === 0 && !error

    return (
        <div className="flex flex-col h-screen w-full overflow-hidden">
            <EventsControls isLoading={showLoading} onRefresh={() => {
                refetch({ cancelRefetch: false })
            }} />
            <div className="flex-1 min-h-0 overflow-hidden flex flex-col">
                <EventsTable
                    pageEvents={sortedEvents}
                    isLoading={showLoading}
                    error={error}
                />
            </div>
        </div>
    )
}
