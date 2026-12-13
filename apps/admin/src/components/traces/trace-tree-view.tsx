/**
 * The span tree with an inline waterfall. One flat, virtualized list for every
 * trace size: each row is one CSS grid (name column, then the timing lane),
 * shared with the time ruler above it, at one fixed height, so the tree cell,
 * its bar and the ruler ticks line up by construction. Depth is an indent of
 * SPAN_INDENT per level; connector lines run through the centre of each
 * ancestor's chevron slot and turn into each child with a rounded elbow.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Fragment, forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState, type CSSProperties } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ChevronDown, ChevronRight, Loader2, GitFork } from 'lucide-react'
import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { cn } from '@everstack/utils/functions/cn'
import { getActiveOrgId } from '@/lib/active-org'
import { getTraceTree } from '@/server/traces'
import { Route } from '@/routes/observability/traces'
import { replayMask } from '@/lib/replay-privacy'
import { canonicalSpanStatus, isSpanError } from '@/utils/span-status'
import { flattenSpanTree } from '@/utils/trace-tree-flatten'
import { collectSearchMatches } from '@/utils/trace-search'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { BAR_TONE_CLASS, TONE_CLASS, kindStyle, traceKindStyle, type KindStyle } from '@/utils/trace-kind-style'
import { getProviderName } from '@/utils/extract-provider-name'
import { getSpanCostUSD } from '@/utils/span-metrics'
import { categoryLabels } from '@/utils/span-display-helpers'
import { getAttr } from '@/utils/traces-common'
import { useTracesStore } from '@/stores/traces-store'
import { ui } from '@everstack/ui'
import { ProviderLogo } from './trace-detail-sections'
import { meaningTint } from './trace-viz'
import { fmtCost, fmtDuration } from './trace-grid'
import { DETAIL_GUTTER, RULER_H, SPAN_BAR_H, SPAN_INDENT, SPAN_NAME_COL, SPAN_ROW_H } from './trace-detail-layout'

const { Tooltip } = ui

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

/** Width of the cost column at the right of each row. */
const COST_COL = 58 + DETAIL_GUTTER

/** Tree connector stroke, its elbow radius, and the gap before the chevron/icon. */
const CONNECTOR = 'bg-[var(--es-edge-strong)]'
const CONNECTOR_RADIUS = 6
const CONNECTOR_GAP = 3
/** Where a 14px chevron's stroke starts and ends inside its 16px slot, so lines meet it. */
const CHEVRON_INSET = 4
const CHEVRON_TIP = 3

/** The name line's height, and the metadata line's under it. */
const NAME_LINE_H = SPAN_ROW_H - 8
const META_LINE_H = 16.5

/** Row height when "Show metadata" adds a second line under the name. */
const SPAN_ROW_H_META = 46

const ROW_GRID: CSSProperties = { gridTemplateColumns: `${SPAN_NAME_COL}px minmax(0, 1fr) ${COST_COL}px` }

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

/**
 * The muted text after a row's title: the model on model calls (unless the
 * title already says it), else the raw span name when it differs.
 */
function rowSubtitle(span: Span, title: string): string | undefined {
    const cfg = getSpanDisplayConfig(span)
    if (cfg.category === 'provider' && cfg.subtitle && !title.includes(cfg.subtitle)) return cfg.subtitle
    // The raw name stays in the row tooltip; repeat it only when the title hides it.
    if (span.spanName && !title.includes(span.spanName)) return span.spanName
    return cfg.subtitle && !title.includes(cfg.subtitle) ? cfg.subtitle : undefined
}

/** Own cost plus every descendant's, by span id. */
function rollUpCosts(root: SpanTreeNode | null | undefined): Map<string, number> {
    const out = new Map<string, number>()
    const walk = (node: SpanTreeNode): number => {
        let total = node.span ? getSpanCostUSD(node.span as Span) : 0
        for (const child of node.children ?? []) total += walk(child)
        if (node.span?.spanId) out.set(node.span.spanId, total)
        return total
    }
    if (root) walk(root)
    return out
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
            <div data-slot='span-lane' className='relative h-full'>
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
            <span className='pb-1.5 text-right' style={{ paddingRight: DETAIL_GUTTER }}>
                Cost
            </span>
        </div>
    )
}

// ---- row --------------------------------------------------------------------

const LABEL_GAP = 6
/** Width of an 11px tabular duration label, slightly generous. */
const labelPx = (text: string) => text.length * 6.6 + 2

/**
 * Where a bar's duration fits: after the bar, else before it, else inside a
 * bar wide enough to hold it, else nowhere. Never over the name column.
 */
function labelPlacement(text: string, leftPct: number, widthPct: number, lane: number): 'after' | 'before' | 'inside' | null {
    // A bar spanning the lane is the whole window; the ruler already says how long.
    if (lane <= 0 || widthPct >= 96) return null
    const need = labelPx(text) + LABEL_GAP
    const start = (leftPct / 100) * lane
    const bar = (widthPct / 100) * lane
    if (lane - start - bar >= need) return 'after'
    if (start >= need) return 'before'
    if (bar >= need + LABEL_GAP) return 'inside'
    return null
}

function SpanRow({
    span,
    depth,
    hasChildren,
    expanded,
    selected,
    dim,
    windowStart,
    windowTotal,
    laneWidth,
    indent,
    continues,
    childrenBelow,
    cost,
    showDuration,
    showMetadata,
    rowHeight,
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
    /** Measured lane width in px, to place the duration label where it fits. */
    laneWidth: number
    /** Step per depth level; SPAN_INDENT unless the tree is too deep to fit. */
    indent: number
    /** continues[k]: a later visible row sits at depth k under the same ancestor. */
    continues: readonly boolean[]
    /** The next visible row is this span's child. */
    childrenBelow: boolean
    /** This span's cost plus its descendants'. */
    cost: number
    showDuration: boolean
    showMetadata: boolean
    rowHeight: number
    onToggle: () => void
    onSelect: () => void
}) {
    const failed = isSpanError(span.statusCode)
    const kind = spanKind(span, depth === 0)
    const Icon = kind.icon
    const cfg = getSpanDisplayConfig(span)
    const title = cfg.title || span.spanName || 'unnamed span'
    const subtitle = rowSubtitle(span, title)
    const provider = cfg.category === 'provider' || cfg.category === 'embedding' ? getProviderName(span) : undefined
    const ms = spanMs(span)

    const left = windowTotal > 0 ? Math.max(0, ((spanStartMs(span) - windowStart) / windowTotal) * 100) : 0
    const width = windowTotal > 0 ? Math.min(100 - left, (ms / windowTotal) * 100) : 0
    const label = fmtDuration(ms)
    const placement = showDuration ? labelPlacement(label, left, width, laneWidth) : null
    const sharePct = windowTotal > 0 ? Math.max(0.1, Math.round((ms / windowTotal) * 1000) / 10) : undefined
    const share = sharePct != null ? `${sharePct}% of trace` : undefined
    const kindLabel = kind.label
    const tipName = span.spanName || title
    // The tooltip already leads with the raw name, so skip a subtitle that only repeats it.
    const tipSubtitle = subtitle && subtitle !== tipName ? subtitle : undefined
    const errorText = failed ? span.statusMessage || getAttr(span, 'error.message') || 'Failed' : undefined
    // The name line's centre: the row's centre, or higher when a metadata line sits under it.
    const elbowY = showMetadata ? (rowHeight - NAME_LINE_H - META_LINE_H) / 2 + NAME_LINE_H / 2 : rowHeight / 2
    const nodeName = span.spanAttributes?.['span.node']
    const observationType = span.spanAttributes?.['observation.type']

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
                    ? 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)]'
                    : 'hover:bg-[var(--es-hover)]',
                dim && !selected && 'opacity-50',
            )}
            style={{ ...ROW_GRID, height: rowHeight }}
        >
            {/* Connectors: each ancestor level's line runs through its chevron's
                centre while that ancestor has more children below; the parent's
                line turns into this row with a rounded elbow. */}
            {Array.from({ length: depth }, (_, level) => {
                const x = DETAIL_GUTTER + level * indent + SPAN_INDENT / 2
                const below = continues[level + 1]
                if (level < depth - 1) {
                    return below ? <span key={level} aria-hidden data-guide className={cn('absolute inset-y-0 w-px', CONNECTOR)} style={{ left: x }} /> : null
                }
                // Into the chevron, or the icon when there is none.
                const end = DETAIL_GUTTER + depth * indent + (hasChildren ? CHEVRON_INSET : SPAN_INDENT + 4 - CONNECTOR_GAP)
                const reach = Math.max(4, end - x)
                const radius = Math.min(CONNECTOR_RADIUS, reach)
                return (
                    <Fragment key={level}>
                        <span
                            aria-hidden
                            data-elbow
                            className='absolute border-b border-l border-[var(--es-edge-strong)]'
                            // With a trunk under it, draw only the corner: the edge colour is
                            // translucent, so a full-height overlap would show a brighter line.
                            style={{ left: x, width: reach, top: below ? elbowY - radius : 0, height: below ? radius + 0.5 : elbowY + 0.5, borderBottomLeftRadius: radius }}
                        />
                        {/* A sibling follows: the trunk runs the full row, unbroken, and the
                            elbow peels off it. Starting it at the elbow left a gap where the
                            corner curves away. */}
                        {below && <span aria-hidden data-guide className={cn('absolute inset-y-0 w-px', CONNECTOR)} style={{ left: x }} />}
                    </Fragment>
                )
            })}
            {/* An open parent: its children's line starts at the chevron's tip. */}
            {childrenBelow && (
                <span
                    aria-hidden
                    data-guide
                    className={cn('absolute bottom-0 w-px', CONNECTOR)}
                    style={{ left: DETAIL_GUTTER + depth * indent + SPAN_INDENT / 2, top: elbowY + CHEVRON_TIP }}
                />
            )}

            <div
                data-slot='span-name'
                className='flex h-full min-w-0 flex-col justify-center overflow-hidden whitespace-nowrap'
                style={{ paddingLeft: DETAIL_GUTTER + depth * indent }}
                {...replayMask}
            >
                <div className='flex min-w-0 items-center gap-1' style={{ height: NAME_LINE_H }}>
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
                    <span data-icon className={cn('grid size-[18px] shrink-0 place-items-center self-center rounded-[5px]', TONE_CLASS[kind.tone])}>
                        <Icon className='size-[11px]' strokeWidth={2.2} aria-hidden />
                    </span>
                    {provider && <ProviderLogo provider={provider} className='ml-0.5' />}
                    <Tooltip
                        content={
                            // The kind's tile and label in its colour, a bar for its share
                            // of the trace, and a red line when it failed.
                            <span data-slot='span-tooltip' className='flex min-w-52 max-w-xs flex-col px-2.5 py-2 text-white light:text-brand-main-50'>
                                <span className='flex min-w-0 items-start gap-1.5'>
                                    <span className={cn('grid size-[18px] shrink-0 place-items-center rounded-[5px]', TONE_CLASS[kind.tone])}>
                                        <Icon className='size-[11px]' strokeWidth={2.2} aria-hidden />
                                    </span>
                                    {/* Wraps rather than truncates: the row already truncates, so hover is the only place to read the full name. */}
                                    <span className='min-w-0 pt-px font-mono text-[11.5px] leading-4 wrap-anywhere'>{tipName}</span>
                                </span>
                                <span className='mt-1.5 text-[11px]'>
                                    <span className={cn('font-medium', meaningTint[kind.tone].text)}>{kindLabel}</span>
                                    <span className='opacity-70'>
                                        {tipSubtitle ? ` · ${tipSubtitle}` : ''} · {label}
                                        {share ? ` · ${share}` : ''}
                                    </span>
                                </span>
                                {sharePct != null && (
                                    <span className='mt-1.5 h-1 overflow-hidden rounded-[2px] bg-[var(--es-control-bg)]'>
                                        <span
                                            className={cn('block h-full rounded-[2px]', BAR_TONE_CLASS[kind.tone])}
                                            style={{ width: `${Math.min(100, sharePct)}%` }}
                                        />
                                    </span>
                                )}
                                {errorText && (
                                    <span className={cn('mt-1.5 flex min-w-0 items-center gap-1.5 text-[11px]', meaningTint.error.text)}>
                                        <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', meaningTint.error.dot)} />
                                        <span className='line-clamp-2 break-words'>{errorText}</span>
                                    </span>
                                )}
                            </span>
                        }
                    >
                        <span className='ml-1 flex min-w-0 items-baseline gap-1.5 pr-3 text-[13px]'>
                            <span className={cn('max-w-full shrink-0 truncate', failed ? 'text-danger' : selected ? 'text-brand-main-50' : 'text-brand-main-200')}>
                                {title}
                            </span>
                            {subtitle && (
                                <span className='min-w-0 truncate font-mono text-[11.5px] text-brand-main-450'>{subtitle}</span>
                            )}
                        </span>
                    </Tooltip>
                </div>
                {showMetadata && (
                    <div
                        data-slot='span-meta'
                        className='min-w-0 truncate pr-3 text-[11px] text-brand-main-450 tabular-nums'
                        style={{ paddingLeft: SPAN_INDENT + 4 + 18 + 4 }}
                    >
                        {categoryLabels[cfg.category] ?? kind.label}
                        {nodeName && ` · ${nodeName}`}
                        {observationType && observationType.toLowerCase() !== String(categoryLabels[cfg.category] ?? kind.label).toLowerCase() && ` · ${observationType}`}
                        {' · '}
                        <span className={cn(failed && 'text-danger')}>{canonicalSpanStatus(span.statusCode)}</span>
                        {share && ` · ${share}`}
                    </div>
                )}
            </div>

            <div data-slot='span-lane' className='relative h-full overflow-hidden'>
                {windowTotal > 0 && (
                    <>
                        <span
                            data-bar
                            className={cn('absolute top-1/2 -translate-y-1/2 rounded-[3px]', failed ? meaningTint.error.bar : BAR_TONE_CLASS[kind.tone])}
                            style={{ left: `${left}%`, width: `max(3px, ${width}%)`, height: SPAN_BAR_H }}
                        />
                        {placement && (
                            <span
                                data-duration
                                className={cn(
                                    'absolute top-1/2 -translate-y-1/2 text-[11px] whitespace-nowrap tabular-nums',
                                    placement === 'inside' ? 'font-medium text-brand-main-50' : 'text-brand-main-450',
                                )}
                                style={
                                    placement === 'after'
                                        ? { left: `calc(${left + width}% + ${LABEL_GAP}px)` }
                                        : placement === 'before'
                                          ? { right: `calc(${100 - left}% + ${LABEL_GAP}px)` }
                                          : { right: `calc(${100 - left - width}% + ${LABEL_GAP}px)` }
                                }
                            >
                                {label}
                            </span>
                        )}
                    </>
                )}
            </div>

            <span
                data-slot='span-cost'
                className={cn('text-right text-[11.5px] tabular-nums', cost > 0 ? 'text-brand-main-300' : 'text-brand-main-500')}
                style={{ paddingRight: DETAIL_GUTTER }}
            >
                {cost > 0 ? fmtCost(cost) : '–'}
            </span>
        </div>
    )
}

// ---- tree -------------------------------------------------------------------

/** Room the deepest row keeps for its chevron, icon, provider logo and some of its name. */
const MIN_NAME_ROOM = SPAN_INDENT + 4 + 18 + 2 + 14 + 4 + 72

/** Full indent until the deepest visible row would run out of name room. */
function indentFor(maxDepth: number): number {
    if (maxDepth <= 0) return SPAN_INDENT
    const fit = Math.floor((SPAN_NAME_COL - DETAIL_GUTTER - MIN_NAME_ROOM) / maxDepth)
    return Math.max(4, Math.min(SPAN_INDENT, fit))
}

/**
 * For each visible row, which depths still have a sibling below it: a later
 * row at depth k before any row shallower than k. Built from the visible rows,
 * so collapsed or search-filtered branches end their lines where they should.
 */
function connectorRuns(rows: readonly { depth: number }[]): boolean[][] {
    const out: boolean[][] = new Array(rows.length)
    const seen: boolean[] = []
    for (let i = rows.length - 1; i >= 0; i--) {
        const d = rows[i].depth
        out[i] = Array.from({ length: d + 1 }, (_, k) => k > 0 && !!seen[k])
        seen[d] = true
        seen.length = d + 1
    }
    return out
}

function collectParentIds(node: SpanTreeNode | null | undefined, out: string[] = []): string[] {
    if (!node) return out
    if (node.span?.spanId && node.children?.length) out.push(node.span.spanId)
    for (const child of node.children ?? []) collectParentIds(child, out)
    return out
}

export const TraceTreeView = forwardRef<TraceTreeViewRef, TraceTreeViewProps>(
    (props, ref) => {
        const navigate = Route.useNavigate()
        const selectedSpanId = Route.useSearch({ select: (s) => s.span as string | undefined })
        return (
            <TraceTree
                {...props}
                ref={ref}
                selectedSpanId={selectedSpanId}
                onSelectSpan={(span) => void navigate({ search: (prev) => ({ ...prev, span }) })}
            />
        )
    },
)

interface TraceTreeProps extends TraceTreeViewProps {
    selectedSpanId?: string
    onSelectSpan: (span: string) => void
}

// The tree can also be embedded in a review. Its parent owns selection
// so the review can inspect a span without changing its queue URL.
export const TraceTree = forwardRef<TraceTreeViewRef, TraceTreeProps>(
    ({ traceId, searchQuery, onAllExpandedChange, selectedSpanId, onSelectSpan }, ref) => {
        const scrollRef = useRef<HTMLDivElement | null>(null)
        const [laneWidth, setLaneWidth] = useState(0)
        const observerRef = useRef<ResizeObserver | null>(null)
        // Lane width = scroller width minus the name column and the right gutter.
        const setScroller = useCallback((el: HTMLDivElement | null) => {
            scrollRef.current = el
            observerRef.current?.disconnect()
            if (!el) return
            const measure = () => setLaneWidth(Math.max(0, el.clientWidth - SPAN_NAME_COL - COST_COL))
            measure()
            observerRef.current = new ResizeObserver(measure)
            observerRef.current.observe(el)
        }, [])
        useEffect(() => () => observerRef.current?.disconnect(), [])

        const { showMetadata, showDuration } = useTracesStore()
        const rowHeight = showMetadata ? SPAN_ROW_H_META : SPAN_ROW_H

        const { data: treeRoot, isLoading, error } = useQuery({
            queryKey: ['trace-tree', getActiveOrgId(), traceId],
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
        const costs = useMemo(() => rollUpCosts(treeRoot), [treeRoot])

        const rows = useMemo(() => {
            const all = flattenSpanTree(treeRoot, searchActive ? NO_COLLAPSE : expandedMap)
            return searchActive ? all.filter((r) => visibleIds.has(r.spanId)) : all
        }, [treeRoot, expandedMap, searchActive, visibleIds])

        const indent = useMemo(() => indentFor(rows.reduce((m, r) => Math.max(m, r.depth), 0)), [rows])
        const continues = useMemo(() => connectorRuns(rows), [rows])

        const virtualizer = useVirtualizer({
            count: rows.length,
            getScrollElement: () => scrollRef.current,
            estimateSize: () => rowHeight,
            overscan: 16,
            scrollMargin: RULER_H,
            // The ruler is sticky: keep scrolled-to rows below it.
            scrollPaddingStart: RULER_H,
        })

        // Row height changes with "Show metadata": re-measure every row.
        useEffect(() => {
            virtualizer.measure()
            // eslint-disable-next-line react-hooks/exhaustive-deps
        }, [rowHeight])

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
                <ListEmpty icon={GitFork} title={searchActive ? 'No matching spans' : 'No spans'}>
                    {searchActive ? 'Search by span name, type, status or attribute.' : 'This trace has no recorded spans.'}
                </ListEmpty>
            )
        }

        return (
            <div ref={setScroller} className='min-h-0 flex-1 overflow-auto scrollbar-macos' role='tree' aria-label='Spans' data-indent={indent}>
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
                                    laneWidth={laneWidth}
                                    indent={indent}
                                    continues={continues[item.index] ?? []}
                                    childrenBelow={(rows[item.index + 1]?.depth ?? -1) > row.depth}
                                    cost={costs.get(row.spanId) ?? 0}
                                    showDuration={showDuration}
                                    showMetadata={showMetadata}
                                    rowHeight={rowHeight}
                                    onToggle={() =>
                                        setExpandedMap((prev) => {
                                            const next = new Map(prev)
                                            next.set(row.spanId, prev.get(row.spanId) === false)
                                            return next
                                        })
                                    }
                                    onSelect={() => onSelectSpan(row.spanId)}
                                />
                            </div>
                        )
                    })}
                </div>
            </div>
        )
    },
)
TraceTree.displayName = 'TraceTree'
TraceTreeView.displayName = 'TraceTreeView'
