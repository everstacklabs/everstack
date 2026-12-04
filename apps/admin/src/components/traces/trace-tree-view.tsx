/**
 * The span tree with an inline waterfall. One flat, virtualized list for every
 * trace size: each row is one CSS grid (name column, then the timing lane),
 * shared with the time ruler above it, at one fixed height, so the tree cell,
 * its bar and the ruler ticks line up by construction. Depth is an indent of
 * SPAN_INDENT per level; indent guides run through the centre of each
 * ancestor's chevron slot, so guides and chevrons share one x per level.
 */
import { forwardRef, useEffect, useImperativeHandle, useMemo, useRef, useState, type CSSProperties } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ChevronDown, ChevronRight, Loader2 } from 'lucide-react'
import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { cn } from '@everstack/utils/functions/cn'
import { getTraceTree } from '@/server/traces'
import { Route } from '@/routes/observability/traces'
import { replayMask } from '@/lib/replay-privacy'
import { isSpanError } from '@/utils/span-status'
import { flattenSpanTree } from '@/utils/trace-tree-flatten'
import { collectSearchMatches } from '@/utils/trace-search'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { TONE_CLASS, kindStyle, traceKindStyle, type KindStyle, type KindTone } from '@/utils/trace-kind-style'
import { fmtDuration } from './trace-grid'
import { DETAIL_GUTTER, RULER_H, SPAN_BAR_H, SPAN_INDENT, SPAN_NAME_COL, SPAN_ROW_H } from './trace-detail-layout'

export interface TraceTreeViewRef {
    expandAll: () => void
    collapseAll: () => void
    isAllExpanded: () => boolean
}

interface TraceTreeViewProps {
    traceId: string
    /** In-trace search: filters to matching spans plus their ancestors. */
    searchQuery?: string
    /** Told whenever the tree moves between fully expanded and not. */
    onAllExpandedChange?: (allExpanded: boolean) => void
}

// During a search every node is force-expanded so a match is never hidden
// behind a collapsed ancestor. Module-level for a stable reference.
const NO_COLLAPSE: Map<string, boolean> = new Map()

/** Bar fill per tone; failed spans are always red. */
const BAR_TONE: Record<KindTone, string> = {
    model: 'bg-brand-secondary-500/80',
    action: 'bg-amber-400/65 light:bg-amber-500/70',
    data: 'bg-teal-400/65 light:bg-teal-500/70',
    check: 'bg-emerald-400/65 light:bg-emerald-500/70',
    plain: 'bg-brand-main-400/70',
}

const ROW_GRID: CSSProperties = { gridTemplateColumns: `${SPAN_NAME_COL}px minmax(0, 1fr)` }

const toNum = (v: number | bigint | undefined | null) => (v == null ? 0 : typeof v === 'bigint' ? safeBigIntToNumber(v) : v)

function spanStartMs(span: Span): number {
    const ts = span.timestamp
    if (!ts) return 0
    return toNum(ts.seconds) * 1000 + Number(ts.nanos || 0) / 1_000_000
}

const spanMs = (span: Span) => toNum(span.duration) / 1_000_000

/** Earliest start and latest end over every span in the tree. */
function traceWindow(root: SpanTreeNode | null | undefined): { start: number; total: number } {
    let start = Infinity
    let end = 0
    const walk = (node: SpanTreeNode) => {
        if (node.span?.spanId) {
            const s = spanStartMs(node.span)
            if (s > 0) {
                start = Math.min(start, s)
                end = Math.max(end, s + spanMs(node.span))
            }
        }
        for (const child of node.children ?? []) walk(child)
    }
    if (root) walk(root)
    return start === Infinity ? { start: 0, total: 0 } : { start, total: Math.max(0, end - start) }
}

/** Round tick step: 1, 2 or 5 times a power of ten, about four per lane. */
function tickStep(total: number): number {
    if (total <= 0) return 1
    const raw = total / 4
    const pow = 10 ** Math.floor(Math.log10(raw))
    for (const m of [1, 2, 5, 10]) if (m * pow >= raw) return m * pow
    return 10 * pow
}

function tickLabel(ms: number): string {
    if (ms === 0) return '0s'
    if (ms < 1000) return `${Math.round(ms)}ms`
    const s = ms / 1000
    return `${Number.isInteger(s) ? s : s.toFixed(1)}s`
}

function spanKind(span: Span, isRoot: boolean): KindStyle {
    const { category } = getSpanDisplayConfig(span)
    if (isRoot && (category === 'internal' || category === 'gateway')) return traceKindStyle(span.spanName)
    return kindStyle(category)
}

/** The model a model call ran on, when the span name does not already say it. */
function modelSuffix(span: Span): string | undefined {
    const cfg = getSpanDisplayConfig(span)
    if (cfg.category !== 'provider' || !cfg.subtitle) return undefined
    return span.spanName.includes(cfg.subtitle) ? undefined : cfg.subtitle
}

// ---- ruler ------------------------------------------------------------------

function Ruler({ total }: { total: number }) {
    const step = tickStep(total)
    const ticks: number[] = []
    for (let t = 0; t <= total * 0.8; t += step) ticks.push(t)
    return (
        <div
            data-slot='span-ruler'
            className='sticky top-0 z-10 grid items-end border-b border-[var(--es-edge)] bg-[var(--es-sheet-bg)] text-[11px] text-brand-main-450 tabular-nums'
            style={{ ...ROW_GRID, height: RULER_H }}
        >
            <span className='pb-1.5' style={{ paddingLeft: DETAIL_GUTTER }}>
                Span
            </span>
            <div data-slot='span-lane' className='relative h-full' style={{ marginRight: DETAIL_GUTTER }}>
                {total > 0 &&
                    ticks.map((t) => (
                        <span
                            key={t}
                            className='absolute bottom-1.5'
                            style={{ left: `${(t / total) * 100}%`, transform: t === 0 ? undefined : 'translateX(-50%)' }}
                        >
                            {tickLabel(t)}
                        </span>
                    ))}
                {total > 0 && <span className='absolute right-0 bottom-1.5'>{fmtDuration(total)}</span>}
            </div>
        </div>
    )
}

// ---- row --------------------------------------------------------------------

function SpanRow({
    span,
    depth,
    hasChildren,
    expanded,
    selected,
    dim,
    windowStart,
    windowTotal,
    onToggle,
    onSelect,
}: {
    span: Span
    depth: number
    hasChildren: boolean
    expanded: boolean
    selected: boolean
    dim: boolean
    windowStart: number
    windowTotal: number
    onToggle: () => void
    onSelect: () => void
}) {
    const failed = isSpanError(span.statusCode)
    const kind = spanKind(span, depth === 0)
    const Icon = kind.icon
    const suffix = modelSuffix(span)
    const ms = spanMs(span)

    const left = windowTotal > 0 ? Math.max(0, ((spanStartMs(span) - windowStart) / windowTotal) * 100) : 0
    const width = windowTotal > 0 ? Math.min(100 - left, (ms / windowTotal) * 100) : 0
    const labelAfter = left + width <= 80

    return (
        <div
            role='treeitem'
            aria-selected={selected}
            aria-level={depth + 1}
            aria-expanded={hasChildren ? expanded : undefined}
            data-span-row
            data-depth={depth}
            onClick={onSelect}
            className={cn(
                'relative grid cursor-pointer items-center transition-colors',
                selected
                    ? 'bg-white/[0.05] shadow-[inset_2px_0_0_var(--color-brand-secondary-500)] light:bg-black/[0.04]'
                    : 'hover:bg-[var(--es-hover)]',
                dim && !selected && 'opacity-50',
            )}
            style={{ ...ROW_GRID, height: SPAN_ROW_H }}
        >
            {/* Indent guides: one per ancestor level, through its chevron's centre. */}
            {Array.from({ length: depth }, (_, level) => (
                <span
                    key={level}
                    aria-hidden
                    data-guide
                    className='absolute inset-y-0 w-px bg-[var(--es-edge)]'
                    style={{ left: DETAIL_GUTTER + level * SPAN_INDENT + SPAN_INDENT / 2 }}
                />
            ))}

            <div
                data-slot='span-name'
                className='flex h-full min-w-0 items-center gap-1 whitespace-nowrap'
                style={{ paddingLeft: DETAIL_GUTTER + depth * SPAN_INDENT }}
                {...replayMask}
            >
                {hasChildren ? (
                    <button
                        type='button'
                        aria-label='Expand or collapse'
                        data-chevron
                        onClick={(e) => {
                            e.stopPropagation()
                            onToggle()
                        }}
                        className='grid h-full shrink-0 place-items-center text-brand-main-450 outline-none hover:text-brand-main-50 focus-visible:text-brand-main-50'
                        style={{ width: SPAN_INDENT }}
                    >
                        {expanded ? <ChevronDown className='size-3.5' /> : <ChevronRight className='size-3.5' />}
                    </button>
                ) : (
                    <span aria-hidden className='shrink-0' style={{ width: SPAN_INDENT }} />
                )}
                <span data-icon className={cn('grid size-[18px] shrink-0 place-items-center rounded-[5px]', TONE_CLASS[kind.tone])}>
                    <Icon className='size-[11px]' strokeWidth={2.2} aria-hidden />
                </span>
                <span className='ml-1 flex min-w-0 items-baseline gap-1.5 pr-3 text-[13px]'>
                    <span className={cn('truncate', failed ? 'text-danger' : selected ? 'text-brand-main-50' : 'text-brand-main-200')}>
                        {span.spanName || 'unnamed span'}
                    </span>
                    {suffix && <span className='shrink truncate font-mono text-[11.5px] text-brand-main-450'>{suffix}</span>}
                </span>
            </div>

            <div data-slot='span-lane' className='relative h-full' style={{ marginRight: DETAIL_GUTTER }}>
                {windowTotal > 0 && (
                    <>
                        <span
                            data-bar
                            className={cn(
                                'absolute top-1/2 -translate-y-1/2 rounded-[3px]',
                                failed ? 'bg-danger-solid/85' : BAR_TONE[kind.tone],
                            )}
                            style={{ left: `${left}%`, width: `max(2px, ${width}%)`, height: SPAN_BAR_H }}
                        />
                        {width < 96 && (
                            <span
                                className='absolute top-1/2 -translate-y-1/2 text-[11px] whitespace-nowrap text-brand-main-450 tabular-nums'
                                style={
                                    labelAfter
                                        ? { left: `calc(${left + width}% + 6px)` }
                                        : { right: `calc(${100 - left}% + 6px)` }
                                }
                            >
                                {fmtDuration(ms)}
                            </span>
                        )}
                    </>
                )}
            </div>
        </div>
    )
}

// ---- tree -------------------------------------------------------------------

function collectParentIds(node: SpanTreeNode | null | undefined, out: string[] = []): string[] {
    if (!node) return out
    if (node.span?.spanId && node.children?.length) out.push(node.span.spanId)
    for (const child of node.children ?? []) collectParentIds(child, out)
    return out
}

export const TraceTreeView = forwardRef<TraceTreeViewRef, TraceTreeViewProps>(
    ({ traceId, searchQuery, onAllExpandedChange }, ref) => {
        const navigate = Route.useNavigate()
        const selectedSpanId = Route.useSearch({ select: (s) => s.span as string | undefined })
        const scrollRef = useRef<HTMLDivElement>(null)

        const { data: treeRoot, isLoading, error } = useQuery({
            queryKey: ['trace-tree', traceId],
            queryFn: () => getTraceTree(traceId),
            enabled: !!traceId,
        })

        // Collapsed state by span id; anything not in the map is expanded.
        const [expandedMap, setExpandedMap] = useState<Map<string, boolean>>(() => new Map())
        useEffect(() => setExpandedMap(new Map()), [traceId])

        const parentIds = useMemo(() => collectParentIds(treeRoot), [treeRoot])
        const allExpanded = parentIds.every((id) => expandedMap.get(id) !== false)
        useEffect(() => onAllExpandedChange?.(allExpanded), [allExpanded, onAllExpandedChange])

        useImperativeHandle(
            ref,
            () => ({
                expandAll: () => setExpandedMap(new Map()),
                collapseAll: () => setExpandedMap(new Map(parentIds.map((id) => [id, false]))),
                isAllExpanded: () => allExpanded,
            }),
            [parentIds, allExpanded],
        )

        const query = (searchQuery ?? '').trim()
        const searchActive = query.length > 0
        const { matchIds, visibleIds } = useMemo(() => collectSearchMatches(treeRoot, query), [treeRoot, query])
        const win = useMemo(() => traceWindow(treeRoot), [treeRoot])

        const rows = useMemo(() => {
            const all = flattenSpanTree(treeRoot, searchActive ? NO_COLLAPSE : expandedMap)
            return searchActive ? all.filter((r) => visibleIds.has(r.spanId)) : all
        }, [treeRoot, expandedMap, searchActive, visibleIds])

        const virtualizer = useVirtualizer({
            count: rows.length,
            getScrollElement: () => scrollRef.current,
            estimateSize: () => SPAN_ROW_H,
            overscan: 16,
            scrollMargin: RULER_H,
        })

        // Keep the selected span in view when it changes from elsewhere
        // (the graph, a tool-call link, a deep link).
        const selectedIndex = selectedSpanId ? rows.findIndex((r) => r.spanId === selectedSpanId) : -1
        useEffect(() => {
            if (selectedIndex >= 0) virtualizer.scrollToIndex(selectedIndex, { align: 'auto' })
            // eslint-disable-next-line react-hooks/exhaustive-deps
        }, [selectedIndex])

        if (isLoading) {
            return (
                <div className='flex h-64 items-center justify-center'>
                    <Loader2 className='size-5 animate-spin text-brand-main-400' />
                </div>
            )
        }
        if (error) {
            return (
                <div className='flex h-64 items-center justify-center px-6 text-center text-[13px] text-danger'>
                    Couldn’t load the span tree. {error instanceof Error ? error.message : ''}
                </div>
            )
        }
        if (!treeRoot || rows.length === 0) {
            return (
                <div className='flex h-64 flex-col items-center justify-center gap-1 px-6 text-center text-[13px] text-brand-main-400'>
                    {searchActive ? (
                        <>
                            <span>No spans match this search</span>
                            <span className='text-xs text-brand-main-450'>Searches span name, type, status and attributes.</span>
                        </>
                    ) : (
                        'No spans in this trace'
                    )}
                </div>
            )
        }

        return (
            <div ref={scrollRef} className='min-h-0 flex-1 overflow-auto scrollbar-macos' role='tree' aria-label='Spans'>
                <Ruler total={win.total} />
                <div className='relative w-full' style={{ height: virtualizer.getTotalSize() }}>
                    {virtualizer.getVirtualItems().map((item) => {
                        const row = rows[item.index]
                        const expanded = searchActive || expandedMap.get(row.spanId) !== false
                        return (
                            <div
                                key={row.spanId}
                                className='absolute inset-x-0 top-0'
                                style={{ transform: `translateY(${item.start - RULER_H}px)` }}
                            >
                                <SpanRow
                                    span={row.span as Span}
                                    depth={row.depth}
                                    hasChildren={row.hasChildren}
                                    expanded={expanded}
                                    selected={selectedSpanId === row.spanId}
                                    dim={searchActive && !matchIds.has(row.spanId)}
                                    windowStart={win.start}
                                    windowTotal={win.total}
                                    onToggle={() =>
                                        setExpandedMap((prev) => {
                                            const next = new Map(prev)
                                            next.set(row.spanId, prev.get(row.spanId) === false)
                                            return next
                                        })
                                    }
                                    onSelect={() => navigate({ search: (prev) => ({ ...prev, span: row.spanId }) })}
                                />
                            </div>
                        )
                    })}
                </div>
            </div>
        )
    },
)
TraceTreeView.displayName = 'TraceTreeView'
