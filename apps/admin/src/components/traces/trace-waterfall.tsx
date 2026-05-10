import { useEffect, useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { ChevronRight, Link as LinkIcon, X } from 'lucide-react'
import { getTraceByID } from '@/server/traces'
import { getAttr } from '@/utils/traces-common'
import { formatDuration, safeBigIntToNumber } from '@/utils/trace-formatters'

const { Card, Badge, Tooltip } = ui

/**
 * Honeycomb-style flat-list waterfall. Lives alongside the existing
 * trace-timeline.tsx (which is a hierarchical tree-aware view) as a second
 * way to look at the same data:
 *
 *   - Every span is one row, sorted by start time.
 *   - The slowest 5% of spans are auto-highlighted in red — the "look here
 *     first" affordance.
 *   - Clicking a row opens an attribute panel with every span attribute.
 *   - A "linked spans" icon next to each row jumps to the traces list
 *     filtered by that span's session/user/correlation id — cross-trace
 *     correlation in one click.
 */

interface TraceWaterfallProps {
    traceId: string
    selectedSpanId?: string
    onSelectSpan?: (spanId: string) => void
}

export function TraceWaterfall({ traceId, selectedSpanId, onSelectSpan }: TraceWaterfallProps) {
    const navigate = useNavigate()
    const { data: spans = [], isLoading, refetch } = useQuery({
        queryKey: ['waterfall-spans', traceId],
        queryFn: () => getTraceByID(traceId),
        enabled: !!traceId,
    })
    const [inspectedSpanId, setInspectedSpanId] = useState<string | null>(null)

    // If any span is pending, refetch + tick wall-clock so the live bars grow.
    const anyPending = spans.some((s) => getAttr(s, 'span.pending') === 'true')
    const [, forceTick] = useState(0)
    useEffect(() => {
        if (!anyPending) return
        const interval = setInterval(() => {
            forceTick((n) => n + 1)
            refetch()
        }, 1000)
        return () => clearInterval(interval)
    }, [anyPending, refetch])

    const { sorted, traceStartMs, traceEndMs, p95Duration } = useMemo(() => buildWaterfall(spans), [spans])
    const totalDuration = Math.max(traceEndMs - traceStartMs, 1)

    if (isLoading) {
        return <div className="text-xs text-white/40 p-3">Loading waterfall…</div>
    }
    if (sorted.length === 0) {
        return <div className="text-xs text-white/40 p-3">No spans on this trace.</div>
    }

    const inspectedSpan = inspectedSpanId ? sorted.find((s) => s.spanId === inspectedSpanId) ?? null : null

    return (
        <div className="flex h-full overflow-hidden">
            <div className="flex-1 min-w-0 overflow-auto">
                <div className="sticky top-0 z-10 bg-brand-main-900/95 backdrop-blur-sm px-3 py-1.5 border-b border-brand-main-700 flex items-center gap-3 text-[10px] text-white/40 font-mono">
                    <span>{sorted.length} spans</span>
                    {anyPending && (
                        <span className="inline-flex items-center gap-1 text-brand-secondary-300">
                            <span className="inline-block w-1.5 h-1.5 rounded-full bg-brand-secondary-400 animate-pulse" />
                            {sorted.filter((s) => s.pending).length} pending
                        </span>
                    )}
                    <span>·</span>
                    <span>span p95 {formatDuration(BigInt(Math.round(p95Duration * 1_000_000)))}</span>
                    <span className="ml-auto flex items-center gap-2">
                        <span className="inline-block w-2 h-2 rounded-sm bg-emerald-500/60" /> fast
                        <span className="inline-block w-2 h-2 rounded-sm bg-amber-500/60" /> long
                        <span className="inline-block w-2 h-2 rounded-sm bg-rose-500/70" /> outlier
                        {anyPending && (
                            <>
                                <span className="inline-block w-2 h-2 rounded-sm bg-brand-secondary-500/70" /> pending
                            </>
                        )}
                    </span>
                </div>

                <div className="px-2 py-1.5 space-y-0.5">
                    {sorted.map((span) => {
                        const startMs = span.startMs - traceStartMs
                        const widthPct = (span.durationMs / totalDuration) * 100
                        const startPct = (startMs / totalDuration) * 100
                        const isSelected = span.spanId === selectedSpanId
                        const isInspected = span.spanId === inspectedSpanId
                        const outlier = span.durationMs >= p95Duration && p95Duration > 0
                        const longish = !outlier && span.durationMs > totalDuration * 0.15
                        const isError = span.statusCode?.toUpperCase().includes('ERROR') ?? false

                        return (
                            <div
                                key={span.spanId}
                                className={cn(
                                    'group/row flex items-center gap-2 rounded px-1.5 py-0.5 cursor-pointer text-[11px]',
                                    isSelected && 'bg-brand-main-700/50',
                                    isInspected && !isSelected && 'bg-brand-main-700/30',
                                    !isSelected && !isInspected && 'hover:bg-brand-main-700/30',
                                )}
                                onClick={() => {
                                    onSelectSpan?.(span.spanId)
                                    setInspectedSpanId(span.spanId)
                                }}
                            >
                                <span className="w-44 shrink-0 truncate text-white/80 font-mono text-[10.5px]">
                                    {span.name || span.spanId.slice(0, 8)}
                                </span>
                                <span className="w-16 shrink-0 text-right font-mono text-[10px] text-white/50">
                                    {formatDuration(BigInt(Math.round(span.durationMs * 1_000_000)))}
                                </span>
                                <div className="flex-1 relative h-3.5 bg-brand-main-800/40 rounded overflow-hidden">
                                    <div
                                        className={cn(
                                            'absolute h-full rounded transition-[width] duration-700 ease-out',
                                            span.pending
                                                ? 'bg-brand-secondary-500/70 animate-pulse'
                                                : isError
                                                  ? 'bg-rose-500/80'
                                                  : outlier
                                                    ? 'bg-rose-500/70'
                                                    : longish
                                                      ? 'bg-amber-500/70'
                                                      : 'bg-emerald-500/55',
                                        )}
                                        style={{
                                            left: `${Math.max(0, Math.min(100, startPct))}%`,
                                            width: `${Math.max(0.4, Math.min(100, widthPct))}%`,
                                        }}
                                    />
                                    {span.pending && (
                                        <div
                                            className="absolute inset-y-0 right-0 w-3 bg-gradient-to-l from-brand-secondary-300/60 to-transparent"
                                            style={{
                                                left: `${Math.max(0, Math.min(100, startPct + widthPct - 2))}%`,
                                            }}
                                        />
                                    )}
                                </div>
                                <CrossLinks
                                    span={span.raw}
                                    onJump={(qs) => {
                                        navigate({
                                            to: '/observability/traces',
                                            search: (prev: any) => ({ ...prev, ...qs }),
                                        })
                                    }}
                                />
                            </div>
                        )
                    })}
                </div>
            </div>

            {inspectedSpan && (
                <AttributePanel
                    span={inspectedSpan.raw}
                    onClose={() => setInspectedSpanId(null)}
                />
            )}
        </div>
    )
}

function CrossLinks({
    span,
    onJump,
}: {
    span: Span
    onJump: (search: Record<string, string>) => void
}) {
    const sessionId = getAttr(span, 'session.id') || getAttr(span, 'trace.session_id')
    const threadId = getAttr(span, 'trace.thread_id')
    const userId = getAttr(span, 'user.id') || getAttr(span, 'trace.user_id')
    const correlationId = getAttr(span, 'correlation.id') || getAttr(span, 'request_id')

    const links: { label: string; key: string; value: string; search: Record<string, string> }[] = []
    if (sessionId) links.push({ label: 'session', key: 's', value: sessionId, search: { sessionId } })
    if (threadId) links.push({ label: 'thread', key: 't', value: threadId, search: { threadId } })
    if (userId) links.push({ label: 'user', key: 'u', value: userId, search: { userId } })
    if (correlationId) links.push({ label: 'correlation', key: 'c', value: correlationId, search: { correlationId } })

    if (links.length === 0) {
        return <span className="w-5 shrink-0" />
    }

    return (
        <Tooltip
            content={
                <div className="text-[10px] space-y-0.5">
                    <div className="font-medium text-white/80">Find linked spans by</div>
                    {links.map((l) => (
                        <div key={l.key} className="text-white/60 font-mono">
                            {l.label}: {l.value.slice(0, 24)}{l.value.length > 24 ? '…' : ''}
                        </div>
                    ))}
                    <div className="text-white/40 mt-1">Click to filter traces list.</div>
                </div>
            }
        >
            <button
                type="button"
                onClick={(e) => {
                    e.stopPropagation()
                    // Merge all available link filters in one jump so users see
                    // every trace sharing any of these ids.
                    const merged = links.reduce(
                        (acc, l) => ({ ...acc, ...l.search }),
                        {} as Record<string, string>,
                    )
                    onJump(merged)
                }}
                className="opacity-0 group-hover/row:opacity-100 transition-opacity text-white/40 hover:text-brand-secondary-300 w-5 shrink-0 flex items-center justify-center"
            >
                <LinkIcon className="h-3 w-3" />
            </button>
        </Tooltip>
    )
}

function AttributePanel({ span, onClose }: { span: Span; onClose: () => void }) {
    const attrs = Object.entries(span.spanAttributes ?? {}).sort(([a], [b]) => a.localeCompare(b))

    return (
        <Card className="w-80 shrink-0 ml-2 border-brand-main-500 bg-brand-main-900/60 overflow-hidden flex flex-col">
            <div className="flex items-center justify-between px-3 py-2 border-b border-brand-main-700">
                <div className="min-w-0">
                    <div className="text-xs font-medium text-white truncate">{span.spanName}</div>
                    <div className="text-[10px] font-mono text-white/40 truncate">{span.spanId}</div>
                </div>
                <button onClick={onClose} className="text-white/40 hover:text-white">
                    <X className="h-3.5 w-3.5" />
                </button>
            </div>
            <div className="flex flex-wrap gap-1 px-3 py-2 border-b border-brand-main-700 text-[10px]">
                <Badge variant="outline" className="border-brand-main-500 text-white/70">
                    {span.spanKind || 'INTERNAL'}
                </Badge>
                <Badge
                    variant="outline"
                    className={cn(
                        'border-brand-main-500',
                        span.statusCode?.toUpperCase().includes('ERROR') ? 'text-rose-400' : 'text-emerald-400',
                    )}
                >
                    {span.statusCode || 'OK'}
                </Badge>
                <Badge variant="outline" className="border-brand-main-500 text-white/70 font-mono">
                    {formatDuration(span.duration)}
                </Badge>
            </div>
            <div className="flex-1 min-h-0 overflow-auto px-3 py-2 space-y-1">
                {attrs.length === 0 && (
                    <div className="text-[10px] text-white/30">No span attributes.</div>
                )}
                {attrs.map(([k, v]) => (
                    <div key={k} className="flex gap-2 text-[10px] font-mono">
                        <span className="text-white/40 truncate max-w-[40%]" title={k}>{k}</span>
                        <span className="text-white/80 break-all flex-1 min-w-0">{v}</span>
                    </div>
                ))}
            </div>
            {span.events && span.events.length > 0 && (
                <div className="border-t border-brand-main-700 px-3 py-2">
                    <div className="text-[10px] text-white/40 mb-1 flex items-center gap-1">
                        <ChevronRight className="h-2.5 w-2.5" />
                        Events ({span.events.length})
                    </div>
                    <div className="space-y-1 max-h-32 overflow-auto">
                        {span.events.map((e, i) => (
                            <div key={i} className="text-[10px] text-white/60 font-mono truncate">
                                {e.name}
                            </div>
                        ))}
                    </div>
                </div>
            )}
        </Card>
    )
}

type WaterfallSpan = {
    spanId: string
    name: string
    startMs: number
    durationMs: number
    statusCode: string
    pending: boolean
    raw: Span
}

function buildWaterfall(spans: Span[]) {
    if (spans.length === 0) {
        return { sorted: [], traceStartMs: 0, traceEndMs: 1, p95Duration: 0 }
    }
    const nowMs = Date.now()
    const expanded: WaterfallSpan[] = spans.map((s) => {
        const startNs = s.timestamp
            ? (typeof s.timestamp.seconds === 'bigint'
                  ? safeBigIntToNumber(s.timestamp.seconds)
                  : Number(s.timestamp.seconds || 0)) *
                  1_000_000_000 +
              Number(s.timestamp.nanos || 0)
            : 0
        const durNs = typeof s.duration === 'bigint' ? Number(s.duration) : Number(s.duration || 0)
        const pending = getAttr(s, 'span.pending') === 'true'
        const startMs = startNs / 1_000_000
        // Pending spans grow against wall clock; cap at "now" so we never
        // overshoot if clocks drift.
        const durationMs = pending
            ? Math.max(0, nowMs - startMs)
            : durNs / 1_000_000
        return {
            spanId: s.spanId,
            name: s.spanName,
            startMs,
            durationMs,
            statusCode: s.statusCode || '',
            pending,
            raw: s,
        }
    })
    const sorted = expanded.sort((a, b) => a.startMs - b.startMs)
    const traceStartMs = sorted[0]?.startMs ?? 0
    const traceEndMs = sorted.reduce((m, s) => Math.max(m, s.startMs + s.durationMs), traceStartMs + 1)
    // Spans with positive duration only — count() == 0 spans (events as zero-duration)
    // shouldn't pull the p95 down.
    const durations = sorted.map((s) => s.durationMs).filter((d) => d > 0).sort((a, b) => a - b)
    const p95Duration = durations.length > 0
        ? durations[Math.min(durations.length - 1, Math.floor(durations.length * 0.95))]
        : 0
    return { sorted, traceStartMs, traceEndMs, p95Duration }
}
