/**
 * The body of the trace detail overlay: a split view. Left, the trace as a
 * Waterfall (span tree with inline timing), a Graph, or its Logs; right, the
 * selected span (or, with none selected, the trace summary with scores,
 * annotations and the cost breakdown).
 *
 * The left view lives in the URL as before (`graph=true`, `logs=true`), so
 * old links keep working; `timeline=true` opens the waterfall, which now
 * carries the timeline inline.
 */
import { lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Search, SlidersHorizontal, X } from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { cn } from '@everstack/utils/functions/cn'
import { Route } from '@/routes/observability/traces'
import { getTraceByID } from '@/server/traces'
import { reportTraceOpened } from '@/lib/onboarding-map/trace-opened'
import { spanMatchesQuery } from '@/utils/trace-search'
import { TraceTreeView, type TraceTreeViewRef } from './trace-tree-view'
import { TraceSheetSkeleton } from './trace-sheet-skeleton'
import { DETAIL_GUTTER, PANE_BAR_H } from './trace-detail-layout'
import { Segmented } from './trace-detail-parts'
import { useTracesStore } from '@/stores/traces-store'

const { ResizablePanel, ResizablePanelGroup, ResizableHandle, Switch, Popover, PopoverContent, PopoverTrigger } = ui

const AgentGraph = lazy(() => import('./agent-graph').then((module) => ({ default: module.AgentGraph })))
const TraceOverview = lazy(() => import('./trace-overview').then((module) => ({ default: module.TraceOverview })))
const TraceLogs = lazy(() => import('./trace-logs').then((module) => ({ default: module.TraceLogs })))

type LeftView = 'waterfall' | 'graph' | 'logs'

const VIEWS = [
    { value: 'waterfall', label: 'Waterfall' },
    { value: 'graph', label: 'Graph' },
    { value: 'logs', label: 'Logs' },
] as const

interface TraceSheetProps {
    trace: Trace
    traces: Trace[]
}

/** Two frames after the trace changes, so the overlay paints before the spans. */
function useDeferredSheetReady(key: string): boolean {
    const [ready, setReady] = useState(false)
    useEffect(() => {
        setReady(false)
        if (typeof window === 'undefined') {
            setReady(true)
            return
        }
        let secondFrame = 0
        const firstFrame = window.requestAnimationFrame(() => {
            secondFrame = window.requestAnimationFrame(() => setReady(true))
        })
        return () => {
            window.cancelAnimationFrame(firstFrame)
            if (secondFrame) window.cancelAnimationFrame(secondFrame)
        }
    }, [key])
    return ready
}

function PaneLoading({ label, variant = 'detail' }: { label: string; variant?: 'tree' | 'detail' }) {
    return <TraceSheetSkeleton variant={variant} label={label} className='h-full' />
}

export const TraceSheet = memo(function TraceSheet({ trace }: TraceSheetProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const body = useRef<HTMLDivElement>(null)
    const [stacked, setStacked] = useState(false)
    useLayoutEffect(() => {
        const el = body.current
        if (!el) return
        const update = (width: number) => setStacked(width < 920)
        update(el.clientWidth)
        const observer = new ResizeObserver(([entry]) => update(entry.contentRect.width))
        observer.observe(el)
        return () => observer.disconnect()
    }, [])
    const selectedSpanId = search.span as string | undefined
    const view: LeftView = search.graph === 'true' ? 'graph' : search.logs === 'true' ? 'logs' : 'waterfall'
    const treeViewRef = useRef<TraceTreeViewRef>(null)
    const [searchQuery, setSearchQuery] = useState('')
    const [allExpanded, setAllExpanded] = useState(true)
    const isContentReady = useDeferredSheetReady(trace.traceId)

    useEffect(() => setSearchQuery(''), [trace.traceId])
    // Opening a trace is an onboarding step only the console can see.
    useEffect(() => {
        if (trace.traceId) void reportTraceOpened()
    }, [trace.traceId])

    const { data: spans } = useQuery({
        queryKey: ['trace-spans', trace.traceId],
        queryFn: () => getTraceByID(trace.traceId),
        enabled: isContentReady && !!trace.traceId,
    })

    const selectedSpan = selectedSpanId ? spans?.find((s) => s.spanId === selectedSpanId) : undefined

    const searchMatchCount = useMemo(() => {
        const q = searchQuery.trim()
        if (!q || !spans) return 0
        let n = 0
        for (const s of spans) if (spanMatchesQuery(s, q)) n++
        return n
    }, [spans, searchQuery])

    // Session id for correlated logs (the fallback when log records carry no trace id).
    const sessionId = useMemo(() => {
        for (const s of spans ?? []) {
            const v = s.spanAttributes?.['session.id'] || s.spanAttributes?.['session_id']
            if (v) return v
        }
        return undefined
    }, [spans])

    const setView = (next: LeftView) =>
        navigate({
            search: (prev) => ({
                ...prev,
                graph: next === 'graph' ? 'true' : undefined,
                logs: next === 'logs' ? 'true' : undefined,
                timeline: undefined,
                view: undefined,
            }),
            replace: true,
        })

    const onAllExpandedChange = useCallback((v: boolean) => setAllExpanded(v), [])
    const selectSpan = useCallback(
        (id: string) => navigate({ search: (prev) => ({ ...prev, span: id }), replace: true }),
        [navigate],
    )

    return (
        <div ref={body} className='mt-3.5 min-h-0 flex-1 border-t border-[var(--es-edge)]'>
            <ResizablePanelGroup direction={stacked ? 'vertical' : 'horizontal'}>
                <ResizablePanel defaultSize={50} minSize={34} maxSize={72} className='@container/tree flex min-w-0 flex-col'>
                    <div
                        data-slot='trace-pane-bar'
                        className='flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-[var(--es-edge)] py-1'
                        style={{ minHeight: PANE_BAR_H, paddingLeft: DETAIL_GUTTER, paddingRight: DETAIL_GUTTER }}
                    >
                        <div className='@max-[32rem]/tree:basis-full'>
                            <Segmented label="View" value={view} options={VIEWS} onChange={setView} />
                        </div>
                        {view === 'waterfall' && (
                            <>
                                <label className='flex h-7 min-w-20 flex-1 items-center gap-1.5 rounded-[7px] px-2 text-[12.5px] text-brand-main-450 transition-colors focus-within:bg-[var(--es-control-bg)] hover:bg-[var(--es-hover)]'>
                                    <Search className='size-3.5 shrink-0' aria-hidden />
                                    <input
                                        value={searchQuery}
                                        onChange={(e) => setSearchQuery(e.target.value)}
                                        onKeyDown={(e) => e.key === 'Escape' && searchQuery && (e.stopPropagation(), setSearchQuery(''))}
                                        placeholder='Find a span'
                                        aria-label='Find a span'
                                        className='min-w-0 flex-1 bg-transparent text-brand-main-50 outline-none placeholder:text-brand-main-450'
                                    />
                                    {searchQuery.trim() && (
                                        <>
                                            <span className='shrink-0 text-[11.5px] whitespace-nowrap text-brand-main-400 tabular-nums'>
                                                {searchMatchCount} {searchMatchCount === 1 ? 'match' : 'matches'}
                                            </span>
                                            <button
                                                type='button'
                                                aria-label='Clear search'
                                                onClick={() => setSearchQuery('')}
                                                className='grid size-5 shrink-0 place-items-center rounded text-brand-main-400 hover:text-brand-main-50'
                                            >
                                                <X className='size-3' />
                                            </button>
                                        </>
                                    )}
                                </label>
                                <RowDetailsMenu />
                                <button
                                    type='button'
                                    onClick={() => (allExpanded ? treeViewRef.current?.collapseAll() : treeViewRef.current?.expandAll())}
                                    className='-mr-2 h-7 shrink-0 rounded-[7px] px-2 text-[12.5px] text-brand-main-300 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50'
                                >
                                    {allExpanded ? 'Collapse all' : 'Expand all'}
                                </button>
                            </>
                        )}
                    </div>

                    <div className={cn('flex min-h-0 flex-1 flex-col', view !== 'waterfall' && 'overflow-auto')}>
                        {!isContentReady ? (
                            <PaneLoading variant='tree' label='Preparing spans' />
                        ) : view === 'waterfall' ? (
                            <TraceTreeView
                                ref={treeViewRef}
                                traceId={trace.traceId}
                                searchQuery={searchQuery}
                                onAllExpandedChange={onAllExpandedChange}
                            />
                        ) : (
                            <Suspense fallback={<PaneLoading label='Loading view' />}>
                                {view === 'graph' ? (
                                    <div className='h-full w-full'>
                                        <AgentGraph spans={spans ?? []} selectedSpanId={selectedSpanId} onSelectSpan={selectSpan} />
                                    </div>
                                ) : (
                                    <TraceLogs traceId={trace.traceId} sessionId={sessionId} selectedSpanId={selectedSpanId} />
                                )}
                            </Suspense>
                        )}
                    </div>
                </ResizablePanel>
                <ResizableHandle className='bg-[var(--es-edge)] after:bg-[var(--es-edge-strong)]' />
                <ResizablePanel defaultSize={50} minSize={28} className='flex min-w-0 flex-col'>
                    {!isContentReady ? (
                        <PaneLoading label='Preparing trace' />
                    ) : (
                        <Suspense fallback={<PaneLoading label='Loading span' />}>
                            <TraceOverview trace={trace} selectedSpan={selectedSpan} allSpans={spans} />
                        </Suspense>
                    )}
                </ResizablePanel>
            </ResizablePanelGroup>
        </div>
    )
})

/** "Row details": master's per-row options (metadata line, duration label). */
function RowDetailsMenu() {
    const { showMetadata, showDuration, setShowMetadata, setShowDuration } = useTracesStore()
    return (
        <Popover>
            <PopoverTrigger asChild>
                <button
                    type='button'
                    className='flex h-7 shrink-0 items-center gap-1.5 rounded-[7px] px-2 text-[12.5px] text-brand-main-300 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50'
                >
                    <SlidersHorizontal className='size-3.5' aria-hidden />
                    Row details
                </button>
            </PopoverTrigger>
            <PopoverContent side='bottom' align='end' className='w-56 p-1'>
                {(
                    [
                        { id: 'row-details-metadata', label: 'Show metadata', hint: 'Kind, node, type, status, share', on: showMetadata, set: setShowMetadata },
                        { id: 'row-details-duration', label: 'Show duration', hint: 'Duration label beside each bar', on: showDuration, set: setShowDuration },
                    ] as const
                ).map((o) => (
                    <label key={o.id} htmlFor={o.id} className='flex cursor-pointer items-center gap-3 rounded-md px-2 py-1.5 hover:bg-[var(--es-hover)]'>
                        <span className='flex min-w-0 flex-1 flex-col'>
                            <span className='text-[12.5px] text-brand-main-50'>{o.label}</span>
                            <span className='text-[11px] text-brand-main-400'>{o.hint}</span>
                        </span>
                        <Switch id={o.id} checked={o.on} onCheckedChange={o.set} />
                    </label>
                ))}
            </PopoverContent>
        </Popover>
    )
}
