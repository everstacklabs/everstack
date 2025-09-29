import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { streamEvents } from '@/server/events'
import { ui } from '@everstack/ui'
import type { Event } from '@everstack/proto/everstack/events/v1/events_service_pb'

const { TableHeader, TableBody, TableRow, TableHead, TableCell } = ui

export const Route = createFileRoute('/observability/events')({
    component: Events,
})

function Events() {
    const qc = useQueryClient()
    const queryKey = useMemo(() => ['events', { pageSize: 100 }], [])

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

    // Client-side sorting + pagination
    const [page, setPage] = useState(1)
    const [pageSize, setPageSize] = useState(50)
    const sortedEvents = useMemo(() => {
        return [...events].sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
    }, [events])
    const total = sortedEvents.length
    const totalPages = Math.max(1, Math.ceil(total / pageSize))
    const currentPage = Math.min(page, totalPages)
    const start = (currentPage - 1) * pageSize
    const end = start + pageSize
    const pageEvents = sortedEvents.slice(start, end)

    return (
        <div className="flex flex-col h-full w-full">
            {/* Header */}
            <div className="absolute bottom-5 bg-brand-main-950 rounded-md p-2 left-1/2 -translate-x-1/2 flex-shrink-0 mb-3 flex items-center  text-xs justify-between gap-2">
                <div className="flex items-center gap-2 text-xsm">
                    <label className="text-white/70">Page size</label>
                    <select
                        className="rounded-md border border-white/10 bg-transparent px-2 py-0.5 text-sm"
                        value={pageSize}
                        onChange={(e) => {
                            const ps = Number(e.target.value) || 50
                            setPageSize(ps)
                            setPage(1)
                        }}
                    >
                        {[25, 50, 100, 200].map((n) => (
                            <option key={n} value={n} className="bg-black">{n}</option>
                        ))}
                    </select>
                    <div className="ml-2 flex items-center gap-2 text-white/70">
                        <button
                            className="rounded-md border border-white/10 px-2 py-1 hover:bg-white/5"
                            onClick={() => setPage((p) => Math.max(1, p - 1))}
                            disabled={currentPage <= 1}
                        >Prev</button>
                        <span>{currentPage} / {totalPages}</span>
                        <button
                            className="rounded-md border border-white/10 px-2 py-1 hover:bg-white/5"
                            onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                            disabled={currentPage >= totalPages}
                        >Next</button>
                    </div>
                </div>
            </div>

            {/* Table container */}
            <div className="flex-1 min-h-0 rounded-md border border-brand-main-600 flex flex-col overflow-hidden">
                {/* Fixed header */}
                <div className="flex-shrink-0 border-b border-brand-main-600 bg-brand-main-950">
                    <table className="w-full caption-bottom text-sm text-white/90">
                        <TableHeader>
                            <TableRow className="text-left border-b border-brand-main-600">
                                <TableHead className="w-2/5">ID</TableHead>
                                <TableHead className="w-1/5">Type</TableHead>
                                <TableHead className="w-1/5">API Key Hash</TableHead>
                                <TableHead className="w-1/5">Created At</TableHead>
                            </TableRow>
                        </TableHeader>
                    </table>
                </div>

                {/* Scrollable body */}
                <div className="flex-1 min-h-0 overflow-y-auto">
                    <table className="w-full caption-bottom text-sm text-white/90">
                        <TableBody className='text-sm border-b border-brand-main-600'>
                            {pageEvents.length === 0 ? (
                                <TableRow className='border-b border-brand-main-600'>
                                    <TableCell colSpan={4} className="text-sm text-white/70 p-3">
                                        No events.
                                    </TableCell>
                                </TableRow>
                            ) : (
                                pageEvents.map((e) => {
                                    const addedAt = e.id ? addedAtRef.current.get(e.id) : undefined
                                    const isNew = addedAt ? (now - addedAt) < 5000 : false
                                    return (
                                        <TableRow
                                            key={e.id}
                                            className={`${isNew ? 'bg-green-500/20' : ''} border-b border-white/5`}
                                        >
                                            <TableCell className="w-2/5 truncate">{e.id}</TableCell>
                                            <TableCell className="w-1/5 truncate">{e.type}</TableCell>
                                            <TableCell className="w-1/5 truncate">{e.apiKeyHash}</TableCell>
                                            <TableCell className="w-1/5 truncate text-white/70">{e.createdAt}</TableCell>
                                        </TableRow>
                                    )
                                })
                            )}
                        </TableBody>
                    </table>
                </div>
            </div>
        </div >
    )
}