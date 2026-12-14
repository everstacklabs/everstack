import { formatTraceCost } from '@/utils/trace-cost'
import { replayBlock } from '@/lib/replay-privacy'
import { TABLE_HEADER_BAND, TABLE_HEADER_CELL } from '@/ui/table-styles'
/**
 * The traces list: one CSS grid template, built once from the column list
 * and shared by the header and every row, so cells line up by construction.
 * Tracks are fixed pixel widths except the trace name, which takes the rest;
 * nothing in a row wraps, and the row height is one constant used for both
 * the virtualizer and the CSS.
 *
 * Totals in the header (count, p50, spend) are over the rows loaded so far.
 */
import { useEffect, useMemo, useRef, type CSSProperties, type ReactNode } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import dayjs from 'dayjs'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import type { CustomColumnDef } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { cn } from '@everstack/utils/functions/cn'
import { isSpanError } from '@/utils/span-status'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { traceModelName } from '@/utils/extract-provider-name'
import { inferProviderFromModel } from '@/utils/infer-provider-from-model'
import { PRESETS } from '@/utils/esql'
import { TONE_CLASS, traceKindStyle } from '@/utils/trace-kind-style'
import { ProviderDisplay } from '../providers/provider-icon'

export const TRACE_ROW_H = 44
const HEADER_H = 36
/** Left and right page gutter: matches the filter row and the summary line. */
const GUTTER = 16
const COL_GAP = 16

/** The Slow quick filter's threshold, so amber durations and the filter agree. */
const SLOW_MS = (() => {
    const node = PRESETS.slow.expand()[0]
    return node.kind === 'predicate' && typeof node.value === 'number' ? node.value : 30_000
})()

// Reserved custom-column keys the backend injects (see withDerivedColumns in
// the traces gRPC server): the trace's display name and, for coding agents,
// the client key whose logo stands in for the kind icon.
export const RESERVED_CLIENT_KEY = '__everstack_client'
export const RESERVED_TRACE_NAME_KEY = '__everstack_trace_name'

export const CLIENT_TO_PROVIDER: Record<string, string> = {
    'claude-code': 'claude',
    codex: 'openai',
    'gemini-cli': 'google',
    glm: 'zhipu',
    kimi: 'moonshot',
    cursor: 'cursor',
    'github-copilot': 'github-copilot',
}

// ---- values -----------------------------------------------------------------

const toNum = (v: number | bigint | undefined | null) =>
    v == null ? 0 : typeof v === 'bigint' ? safeBigIntToNumber(v) : v

export function traceStartMs(trace: Trace): number {
    const ts = trace.startTime
    if (!ts) return 0
    return toNum(ts.seconds) * 1000 + Math.floor(Number(ts.nanos || 0) / 1_000_000)
}

export const durationMs = (trace: Trace) => toNum(trace.totalDuration) / 1_000_000

function metaNumber(trace: Trace, keys: string[]): number | undefined {
    for (const key of keys) {
        const raw = trace.customColumns?.[key] || trace.metadata?.[key]
        if (raw !== undefined && raw !== '') {
            const n = Number(raw)
            if (Number.isFinite(n)) return n
        }
    }
    return undefined
}

/** Time in model calls, when the app reports it (metadata), in ms. */
export function llmMs(trace: Trace): number | undefined {
    const ns = metaNumber(trace, ['llm_duration_ns', 'llm.duration_ns', 'llm.duration', 'llm.latency_ns'])
    if (ns !== undefined) return ns / 1_000_000
    return metaNumber(trace, ['llm_duration_ms', 'llm.duration_ms', 'llm.latency_ms'])
}

export const llmCalls = (t: Trace) => metaNumber(t, ['llm_calls', 'llm.calls', 'llm_call_count', 'llm.call_count'])
export const toolCalls = (t: Trace) =>
    metaNumber(t, ['tool_calls', 'tool_call_count', 'agent.total_tool_calls', 'agent.turn.tool_calls'])

export const modelOf = traceModelName

export function fmtDuration(ms: number): string {
    if (ms <= 0) return '-'
    if (ms < 1000) return `${Math.round(ms)}ms`
    if (ms < 10_000) return `${(ms / 1000).toFixed(2)}s`
    if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
    const m = Math.floor(ms / 60_000)
    const s = Math.round((ms % 60_000) / 1000)
    return `${m}m ${String(s).padStart(2, '0')}s`
}

export function fmtTokens(n: number): string {
    if (n <= 0) return '-'
    if (n < 1000) return String(n)
    if (n < 1_000_000) return `${(n / 1000).toFixed(1)}k`
    return `${(n / 1_000_000).toFixed(1)}M`
}

export function fmtCost(v: number): string {
    if (!v || v <= 0) return '-'
    return formatTraceCost(v)
}

function fmtCustom(raw: string | undefined, valueType: string): string {
    if (raw === undefined || raw === '') return '-'
    if (valueType === 'number') {
        const n = Number(raw)
        return Number.isFinite(n) ? n.toLocaleString(undefined, { maximumFractionDigits: 4 }) : raw
    }
    if (valueType === 'bool') return raw === 'true' ? 'Yes' : raw === 'false' ? 'No' : raw
    if (valueType === 'date') {
        const d = dayjs(raw)
        return d.isValid() ? d.format('MMM D, HH:mm') : raw
    }
    return raw
}

// ---- columns ----------------------------------------------------------------

type Ctx = { maxMs: number; multiDay: boolean }

type Column = {
    id: string
    label: string
    /** Track width in px; null takes the remaining space. */
    width: number | null
    align?: 'right'
    /** Inline total next to the label. */
    total?: string
    cell: (trace: Trace, ctx: Ctx) => ReactNode
}

const MUTED = 'text-brand-main-450'
const DASH = <span className={MUTED}>-</span>

function NameCell({ trace }: { trace: Trace }) {
    const client = trace.customColumns?.[RESERVED_CLIENT_KEY]
    const name = trace.customColumns?.[RESERVED_TRACE_NAME_KEY] || client || ''
    const kind = traceKindStyle(name, trace.traceKinds)
    const Icon = kind.icon
    return (
        <span className='flex min-w-0 items-baseline gap-2.5'>
            {client ? (
                <span className={cn('grid size-5 shrink-0 place-items-center self-center rounded-md', TONE_CLASS.neutral)}>
                    <ProviderDisplay providerName={CLIENT_TO_PROVIDER[client] ?? client} isActive={false} useImage size='sm' />
                </span>
            ) : (
                <span title={kind.label} className={cn('grid size-5 shrink-0 place-items-center self-center rounded-md', TONE_CLASS[kind.tone])}>
                    <Icon className='size-3' strokeWidth={2} aria-hidden />
                </span>
            )}
            {name ? (
                <span className='truncate text-brand-main-50'>{name}</span>
            ) : (
                <span className={cn('truncate italic', MUTED)}>Unnamed trace</span>
            )}
        </span>
    )
}

function DurationCell({ trace, maxMs }: { trace: Trace; maxMs: number }) {
    const ms = durationMs(trace)
    const llm = llmMs(trace)
    const fill = ms > 0 && maxMs > 0 ? Math.max(2, Math.round((ms / maxMs) * 48)) : 0
    const llmPart = llm !== undefined && ms > 0 ? Math.round(fill * Math.min(1, llm / ms)) : 0
    return (
        <span className='flex items-baseline justify-end gap-2.5'>
            <span
                aria-hidden
                className='relative h-1 w-12 shrink-0 self-center overflow-hidden rounded-full bg-[var(--es-edge)]'
                title={llm !== undefined ? `${fmtDuration(llm)} in model calls` : undefined}
            >
                <span className='absolute inset-y-0 left-0 rounded-full bg-brand-main-400/70' style={{ width: fill }} />
                {llmPart > 0 && (
                    <span className='absolute inset-y-0 left-0 rounded-full bg-brand-secondary-500' style={{ width: llmPart }} />
                )}
            </span>
            <span className={cn('w-14 shrink-0 text-right', ms >= SLOW_MS ? 'text-warning' : 'text-brand-main-100')}>
                {fmtDuration(ms)}
            </span>
        </span>
    )
}

function CallsCell({ trace }: { trace: Trace }) {
    const llm = llmCalls(trace)
    const tools = toolCalls(trace)
    if (llm === undefined && tools === undefined) {
        return trace.spanCount > 0 ? (
            <span className={MUTED}>
                <span className='text-brand-main-200'>{trace.spanCount}</span> {trace.spanCount === 1 ? 'span' : 'spans'}
            </span>
        ) : (
            DASH
        )
    }
    return (
        <span className='inline-flex gap-2.5'>
            {llm !== undefined && (
                <span className={MUTED}>
                    <span className='text-brand-main-100'>{llm}</span> llm
                </span>
            )}
            {tools !== undefined && (
                <span className={MUTED}>
                    <span className='text-brand-main-100'>{tools}</span> {tools === 1 ? 'tool' : 'tools'}
                </span>
            )}
        </span>
    )
}

function ModelCell({ trace }: { trace: Trace }) {
    const model = modelOf(trace)
    const provider = trace.provider || inferProviderFromModel(model)
    return (
        <span className='flex min-w-0 items-baseline gap-2'>
            <span className='grid size-[18px] shrink-0 place-items-center self-center overflow-hidden rounded-[5px]'>
                {model && provider ? <ProviderDisplay providerName={provider} isActive={false} useImage size='sm' /> : null}
            </span>
            {model ? <span className='truncate font-mono text-[12.5px] text-brand-main-100'>{model}</span> : DASH}
        </span>
    )
}

function buildColumns(rows: Trace[], custom: CustomColumnDef[], multiDay: boolean): Column[] {
    const durations = rows.map(durationMs).filter((v) => v > 0).sort((a, b) => a - b)
    const p50 = durations.length ? durations[Math.floor((durations.length - 1) / 2)] : 0
    const spent = rows.reduce((sum, t) => sum + (t.totalCost || 0), 0)
    const partial = rows.some((t) => t.unpricedSpanCount > 0)
    const hasPrice = rows.some((t) => t.pricedSpanCount > 0 || t.totalCost > 0)

    const columns: Column[] = [
        {
            id: 'time',
            label: 'Time',
            width: multiDay ? 124 : 92,
            cell: (t, ctx) => {
                const failed = isSpanError(t.status)
                return (
                    <span className='flex items-baseline gap-2.5'>
                        <span
                            aria-label={failed ? 'Failed' : 'OK'}
                            className={cn('size-1.5 shrink-0 self-center rounded-full', failed ? 'bg-danger-solid' : 'bg-success-solid/80')}
                        />
                        <span className='font-mono text-[12.5px] text-brand-main-300'>
                            {dayjs(traceStartMs(t)).format(ctx.multiDay ? 'MMM D HH:mm' : 'HH:mm:ss')}
                        </span>
                    </span>
                )
            },
        },
        {
            id: 'trace',
            label: 'Trace',
            width: null,
            total: `${rows.length.toLocaleString()} shown`,
            cell: (t) => <NameCell trace={t} />,
        },
        {
            id: 'duration',
            label: 'Duration',
            width: 128,
            align: 'right',
            total: p50 ? `p50 ${fmtDuration(p50)}` : undefined,
            cell: (t, ctx) => <DurationCell trace={t} maxMs={ctx.maxMs} />,
        },
        { id: 'calls', label: 'Calls', width: 104, align: 'right', cell: (t) => <CallsCell trace={t} /> },
        {
            id: 'tokens',
            label: 'Tokens',
            width: 60,
            align: 'right',
            cell: (t) => {
                const n = toNum(t.tokenBreakdown?.totalTokens)
                return n > 0 ? <span className='text-brand-main-100'>{fmtTokens(n)}</span> : DASH
            },
        },
        {
            id: 'cost',
            label: partial ? 'Cost subtotal' : 'Cost',
            width: partial ? 116 : 86,
            align: 'right',
            total: hasPrice ? formatTraceCost(spent) : undefined,
            cell: (t) => {
                const known = t.pricedSpanCount > 0 || t.totalCost > 0
                const missing = t.unpricedSpanCount
                if (!known && !missing) return DASH
                return (
                    <span {...replayBlock} className='text-brand-main-100' title={missing ? `${missing} unpriced model call${missing === 1 ? '' : 's'}` : undefined}>
                        {known ? `${formatTraceCost(t.totalCost)}${missing ? '*' : ''}` : 'Unpriced'}
                    </span>
                )
            },
        },
        { id: 'model', label: 'Model', width: 172, cell: (t) => <ModelCell trace={t} /> },
        {
            id: 'user',
            label: 'User',
            width: 80,
            cell: (t) =>
                t.userId ? <span className='block truncate font-mono text-[12.5px] text-brand-main-300'>{t.userId}</span> : DASH,
        },
        {
            id: 'trace_id',
            label: 'Trace ID',
            width: 72,
            cell: (t) => <span className='font-mono text-[12.5px] text-brand-main-450'>{t.traceId.slice(0, 8)}</span>,
        },
    ]

    for (const def of custom) {
        const numeric = def.valueType === 'number'
        columns.push({
            id: `custom:${def.key}`,
            label: def.label || def.key,
            width: 132,
            align: numeric ? 'right' : undefined,
            cell: (t) => {
                const raw = t.customColumns?.[def.key]
                return raw === undefined || raw === '' ? DASH : (
                    <span className='block truncate text-brand-main-100'>{fmtCustom(raw, def.valueType)}</span>
                )
            },
        })
    }
    return columns
}

// ---- grid -------------------------------------------------------------------

export function TraceGrid({
    traces,
    customColumns,
    selectedId,
    onSelect,
    onNearEnd,
    isFetchingMore,
    placeholder,
}: {
    traces: Trace[]
    customColumns: CustomColumnDef[]
    selectedId: string | null
    onSelect: (trace: Trace) => void
    /** Called when the last rows come into view, to load older traces. */
    onNearEnd?: () => void
    isFetchingMore?: boolean
    /** Shown in place of rows when there are none (loading, empty, error). */
    placeholder?: ReactNode
}) {
    const scrollRef = useRef<HTMLDivElement>(null)
    const ctx = useMemo<Ctx>(() => {
        let maxMs = 0
        let first = Infinity
        let last = 0
        for (const t of traces) {
            maxMs = Math.max(maxMs, durationMs(t))
            const at = traceStartMs(t)
            if (at) {
                first = Math.min(first, at)
                last = Math.max(last, at)
            }
        }
        return { maxMs, multiDay: traces.length > 0 && !dayjs(first).isSame(dayjs(last), 'day') }
    }, [traces])
    const columns = useMemo(() => buildColumns(traces, customColumns, ctx.multiDay), [traces, customColumns, ctx.multiDay])

    const template = columns.map((c) => (c.width === null ? 'minmax(200px,1fr)' : `${c.width}px`)).join(' ')
    const minWidth =
        columns.reduce((sum, c) => sum + (c.width ?? 200), 0) + COL_GAP * (columns.length - 1) + GUTTER * 2
    const gridStyle = {
        '--trace-cols': template,
        minWidth,
    } as CSSProperties

    const virtualizer = useVirtualizer({
        count: traces.length,
        getScrollElement: () => scrollRef.current,
        estimateSize: () => TRACE_ROW_H,
        overscan: 12,
        scrollMargin: HEADER_H,
    })
    const items = virtualizer.getVirtualItems()

    const lastIndex = items.length ? items[items.length - 1].index : -1
    useEffect(() => {
        if (onNearEnd && !isFetchingMore && traces.length > 0 && lastIndex >= traces.length - 8) onNearEnd()
    }, [lastIndex, traces.length, onNearEnd, isFetchingMore])

    // Keep the selected trace in view as J/K move through the list.
    const selectedIndex = selectedId ? traces.findIndex((t) => t.traceId === selectedId) : -1
    useEffect(() => {
        if (selectedIndex >= 0) virtualizer.scrollToIndex(selectedIndex, { align: 'auto' })
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [selectedIndex])

    const rowGrid = 'grid content-center items-baseline [grid-template-columns:var(--trace-cols)]'
    const pad = { paddingLeft: GUTTER, paddingRight: GUTTER, columnGap: COL_GAP }

    if (traces.length === 0) {
        return <div className="min-h-0 flex-1 overflow-auto">{placeholder}</div>
    }

    return (
        <div ref={scrollRef} className='min-h-0 flex-1 overflow-auto scrollbar-macos' role='table' aria-label='Traces'>
            <div style={gridStyle} className='relative w-full text-[13.5px] tabular-nums'>
                <div
                    role='row'
                    style={{ ...pad, height: HEADER_H }}
                    className={cn(
                        rowGrid,
                        'sticky top-0 z-10', TABLE_HEADER_BAND,
                    )}
                >
                    {columns.map((c) => (
                        <span
                            key={c.id}
                            role='columnheader'
                            className={cn(TABLE_HEADER_CELL, 'gap-1.5 whitespace-nowrap px-0', c.align === 'right' && 'justify-end')}
                        >
                            <span className='truncate font-semibold'>{c.label}</span>
                            {c.total && <span className='shrink-0 text-[11.5px] text-brand-main-450'>{c.total}</span>}
                        </span>
                    ))}
                </div>

                    <div role='rowgroup' className='relative w-full' style={{ height: virtualizer.getTotalSize() }}>
                        {items.map((item) => {
                            const trace = traces[item.index]
                            const failed = isSpanError(trace.status)
                            const selected = trace.traceId === selectedId
                            return (
                                <div
                                    key={trace.traceId}
                                    role='row'
                                    aria-selected={selected}
                                    data-trace-id={trace.traceId}
                                    onClick={() => onSelect(trace)}
                                    style={{
                                        ...pad,
                                        height: TRACE_ROW_H,
                                        transform: `translateY(${item.start - HEADER_H}px)`,
                                    }}
                                    className={cn(
                                        rowGrid,
                                        'absolute inset-x-0 top-0 cursor-pointer border-b border-[var(--es-edge)] transition-colors',
                                        selected
                                            ? 'bg-[var(--es-press)] shadow-[inset_2px_0_0_var(--color-brand-main-50)]'
                                            : 'hover:bg-[var(--es-hover)]',
                                        !selected && failed && 'shadow-[inset_2px_0_0_var(--color-danger-solid)]',
                                    )}
                                >
                                    {columns.map((c) => (
                                        <span
                                            key={c.id}
                                            role='cell'
                                            className={cn('min-w-0 overflow-hidden whitespace-nowrap', c.align === 'right' && 'text-right')}
                                        >
                                            {c.cell(trace, ctx)}
                                        </span>
                                    ))}
                                </div>
                            )
                        })}
                    </div>
                {isFetchingMore && (
                    <div className='sticky left-0 py-3 text-center text-xs text-brand-main-450'>Loading older traces…</div>
                )}
            </div>
        </div>
    )
}
