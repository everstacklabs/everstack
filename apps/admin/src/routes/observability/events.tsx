import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { streamEvents } from '@/server/events'
import type { Event } from '@everstack/proto/everstack/events/v1/events_service_pb'
import { EventsTable } from '@/components/events/events-table'

export const Route = createFileRoute('/observability/events')({
    component: Events,
})

function Events() {
    const qc = useQueryClient()
    const queryKey = useMemo(() => ['events', { pageSize: 25 }], [])

    const { data: events = [] } = useQuery<Event[]>({
        queryKey,
        queryFn: async ({ signal }) => {
            const acc: Event[] = []
            const seen = new Set<string>()
            for await (const ev of streamEvents({ pageSize: 100 }, { signal })) {
                if (ev.id && seen.has(ev.id)) continue
                if (ev.id) seen.add(ev.id)
                acc.unshift(ev)
                if (acc.length > 500) acc.pop()
                qc.setQueryData(queryKey, acc.slice())
            }
            return acc
        },
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        refetchInterval: false,
    })

    // Track newly arrived ids to highlight for a short time
    const initializedRef = useRef(false)
    const seenRef = useRef<Set<string>>(new Set())
    const addedAtRef = useRef<Map<string, number>>(new Map())
    const now = Date.now()

    if (events.length > 0) {
        if (!initializedRef.current) {
            for (const e of events) {
                if (e.id) seenRef.current.add(e.id)
            }
            initializedRef.current = true
        } else {
            for (const e of events) {
                if (e.id && !seenRef.current.has(e.id)) {
                    seenRef.current.add(e.id)
                    addedAtRef.current.set(e.id, now)
                }
            }
        }
    }

    // Client-side sorting + incrementally reveal more ("Show more")
    const [visibleCount, setVisibleCount] = useState(25)
    const incrementBy = 100
    const sortedEvents = useMemo(() => {
        return [...events].sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
    }, [events])
    const total = sortedEvents.length
    const pageEvents = sortedEvents.slice(0, visibleCount)
    const hasMore = visibleCount < total

    return (
        <div className="flex flex-col h-full w-full">
            {/* Controls */}
            <div className="absolute z-10 bottom-5 left-1/2 -translate-x-1/2 flex items-center gap-2 rounded-md bg-brand-main-950 p-2 text-xs">
                <span className="text-white/70">{Math.min(visibleCount, total)} / {total}</span>
                {hasMore && (
                    <button
                        className="rounded-md border border-white/10 px-2 py-1 hover:bg-white/5"
                        onClick={() => setVisibleCount((c) => Math.min(c + incrementBy, total))}
                    >
                        Show more
                    </button>
                )}
            </div>
            <div className="flex-1 min-h-0 h-full rounded-md border border-brand-main-600 overflow-hidden flex flex-col">
                <EventsTable pageEvents={pageEvents} />
            </div>
        </div >
    )
}