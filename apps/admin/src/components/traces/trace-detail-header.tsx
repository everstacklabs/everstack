import { PanelExpansionButton, PanelNavigation } from '@/components/layout/shell/floating-panel'
/**
 * The top of the trace detail overlay: the action bar (previous/next, compare,
 * logs, close), the title with status and kind, the meta line, and the stat
 * strip. Everything here reads the trace summary row, so it paints at once
 * while the spans load. All blocks start at DETAIL_GUTTER.
 */
import type { ReactNode } from 'react'
import dayjs from 'dayjs'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, GitCompare, X } from 'lucide-react'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'
import { isSpanError } from '@/utils/span-status'
import { TONE_CLASS, traceKindStyle } from '@/utils/trace-kind-style'
import { ProviderDisplay } from '../providers/provider-icon'
import { QUIET_ICON_BUTTON } from './saved-views'
import {
    CLIENT_TO_PROVIDER,
    RESERVED_CLIENT_KEY,
    RESERVED_TRACE_NAME_KEY,
    durationMs,
    fmtDuration,
    fmtTokens,
    llmCalls,
    llmMs,
    toolCalls,
    traceStartMs,
} from './trace-grid'
import { DETAIL_GUTTER } from './trace-detail-layout'
import { CopyButton, Kbd, MetaDot, StatusChip } from './trace-detail-parts'
import { ProviderLogo } from './trace-detail-sections'
import { formatTraceCost } from '@/utils/trace-cost'
import { traceFacts, useCachedTraceSpans, type TraceFacts } from './trace-facts'

const { Button } = ui


const gutter = { paddingLeft: DETAIL_GUTTER, paddingRight: DETAIL_GUTTER }

// ---- action bar -------------------------------------------------------------

export function TraceDetailTopBar({
    traceId,
    canGoPrevious,
    canGoNext,
    onPrevious,
    onNext,
    onShowLogs,
    logsActive,
    onClose,
}: {
    traceId: string | null
    canGoPrevious: boolean
    canGoNext: boolean
    onPrevious: () => void
    onNext: () => void
    onShowLogs: () => void
    logsActive: boolean
    onClose: () => void
}) {
    return (
        <div data-slot='sheet-toolbar' className='flex shrink-0 items-center gap-1.5 border-b border-[var(--es-edge)] px-2.5'>
            <PanelNavigation item="trace" previous={canGoPrevious ? onPrevious : undefined} next={canGoNext ? onNext : undefined} />
            <span className='ml-1.5 hidden items-center gap-1 text-[11.5px] text-brand-main-450 @min-[36rem]/panel:flex'>
                <Kbd>J</Kbd>
                <Kbd>K</Kbd>
                to move
            </span>
            <span className='flex-1' />
            {traceId && (
                <>
                    <Button asChild variant='outline' size='sm' className='h-7 gap-1.5 text-[12.5px]'>
                        <Link to='/observability/traces/compare' search={{ a: traceId }}>
                            <GitCompare className='size-3.5' />
                            Compare
                        </Link>
                    </Button>
                    <Button
                        variant='outline'
                        size='sm'
                        className={cn('h-7 gap-1 text-[12.5px]', logsActive && 'bg-[var(--es-press)]')}
                        aria-pressed={logsActive}
                        onClick={onShowLogs}
                    >
                        <span className="@min-[36rem]/panel:hidden">Logs</span>
                        <span className="hidden @min-[36rem]/panel:inline">Logs for this trace</span>
                        <ArrowUpRight className='size-3.5' />
                    </Button>
                </>
            )}
            <PanelExpansionButton item="trace" />
            <button type='button' aria-label='Close trace details' onClick={onClose} className={cn(QUIET_ICON_BUTTON, 'ml-1')}>
                <X className='size-4' />
            </button>
        </div>
    )
}

// ---- title, meta, stats -----------------------------------------------------

export function traceDisplayName(trace: Trace): string {
    return trace.customColumns?.[RESERVED_TRACE_NAME_KEY] || trace.customColumns?.[RESERVED_CLIENT_KEY] || ''
}

function Small({ children }: { children: ReactNode }) {
    return <small className='text-xs font-normal text-brand-main-400'>{children}</small>
}

type Stat = { label: string; value: ReactNode }

/** Only the numbers this trace actually has; nothing is shown as a dash. */
export function traceStats(trace: Trace, facts: TraceFacts = traceFacts(trace, undefined)): Stat[] {
    const stats: Stat[] = []
    // Trace-row numbers with span-derived fallbacks (shared with the summary pane).
    const ms = facts.durationMs
    if (ms > 0) stats.push({ label: 'Duration', value: fmtDuration(ms) })

    const llm = llmMs(trace)
    if (llm !== undefined && llm > 0) {
        stats.push({
            label: 'In model calls',
            value: (
                <>
                    {fmtDuration(llm)} {ms > 0 && <Small>{Math.round(Math.min(1, llm / ms) * 100)}%</Small>}
                </>
            ),
        })
    }

    if (facts.pricedSpans || facts.unpricedSpans) {
        stats.push({
            label: facts.unpricedSpans && facts.pricedSpans ? 'Cost subtotal' : 'Cost',
            value: facts.pricedSpans ? formatTraceCost(facts.cost) : 'Unavailable',
        })
    }

    const total = facts.totalTokens
    if (total > 0) {
        const input = facts.inputTokens
        const output = facts.outputTokens
        stats.push({
            label: 'Tokens',
            value: (
                <>
                    {fmtTokens(total)}{' '}
                    {(input > 0 || output > 0) && (
                        <Small>
                            {fmtTokens(input)} in · {fmtTokens(output)} out
                        </Small>
                    )}
                </>
            ),
        })
    }

    const llmN = llmCalls(trace)
    const toolN = toolCalls(trace)
    if (llmN !== undefined || toolN !== undefined) {
        stats.push({
            label: 'Calls',
            value: (
                <>
                    {llmN !== undefined && (
                        <>
                            {llmN} <Small>llm</Small>
                        </>
                    )}
                    {llmN !== undefined && toolN !== undefined && ' · '}
                    {toolN !== undefined && (
                        <>
                            {toolN} <Small>{toolN === 1 ? 'tool' : 'tools'}</Small>
                        </>
                    )}
                </>
            ),
        })
    } else if (facts.spanCount > 0) {
        stats.push({
            label: 'Calls',
            value: (
                <>
                    {facts.spanCount} <Small>{facts.spanCount === 1 ? 'span' : 'spans'}</Small>
                </>
            ),
        })
    }
    return stats
}

export function TraceDetailSummary({ trace }: { trace: Trace }) {
    const name = traceDisplayName(trace)
    const client = trace.customColumns?.[RESERVED_CLIENT_KEY]
    const kind = traceKindStyle(name, trace.traceKinds)
    const KindIcon = kind.icon
    const failed = isSpanError(trace.status)
    const start = traceStartMs(trace)
    const end = start + durationMs(trace)
    const sameDay = dayjs(start).isSame(dayjs(end), 'day')
    // Provider, model and the numbers come from the same facts the summary
    // pane uses, so the meta line, the stat strip and the pane agree.
    const spans = useCachedTraceSpans(trace.traceId)
    const facts = traceFacts(trace, spans)
    const model = facts.model
    const provider = facts.provider
    const stats = traceStats(trace, facts)

    return (
        <div className='shrink-0 pt-4' style={gutter}>
            <div className='flex min-w-0 items-baseline gap-2.5' {...replayMask}>
                <StatusChip failed={failed} />
                <h2 className='min-w-0 truncate text-lg leading-7 font-semibold tracking-[-0.01em] text-brand-main-50'>
                    {name || <span className='font-normal text-brand-main-450 italic'>Unnamed trace</span>}
                </h2>
                <span className={cn('inline-flex h-[22px] shrink-0 items-center gap-1 self-center rounded-md px-1.5 text-xs', TONE_CLASS[kind.tone])}>
                    {client ? (
                        <ProviderDisplay providerName={CLIENT_TO_PROVIDER[client] ?? client} isActive={false} useImage size='sm' />
                    ) : (
                        <KindIcon className='size-3' strokeWidth={2} aria-hidden />
                    )}
                    {kind.label.toLowerCase()}
                </span>
            </div>

            <div className='mt-1.5 flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 text-[12.5px] whitespace-nowrap text-brand-main-400 tabular-nums' {...replayMask}>
                {start > 0 && (
                    <span className='shrink-0'>
                        {dayjs(start).format('MMM D, HH:mm:ss')}
                        {end > start && <> → {dayjs(end).format(sameDay ? 'HH:mm:ss' : 'MMM D, HH:mm:ss')}</>}
                    </span>
                )}
                {facts.spanCount > 0 && (
                    <>
                        <MetaDot />
                        <span className='shrink-0'>
                            {facts.spanCount} {facts.spanCount === 1 ? 'span' : 'spans'}
                            {facts.errorCount > 0 && <span className='text-danger'>, {facts.errorCount} failed</span>}
                        </span>
                    </>
                )}
                {model && (
                    <>
                        <MetaDot />
                        <span className='flex min-w-0 items-baseline gap-1.5'>
                            {provider && (
                                <ProviderLogo provider={provider} />
                            )}
                            <span className='truncate font-mono text-[12px] text-brand-main-200'>{model}</span>
                        </span>
                    </>
                )}
                {trace.userId && (
                    <>
                        <MetaDot />
                        <span className='min-w-0 truncate'>
                            user <span className='font-mono text-[12px] text-brand-main-200'>{trace.userId}</span>
                        </span>
                    </>
                )}
                <MetaDot />
                <span className='flex min-w-0 items-baseline gap-0.5'>
                    <span className='truncate font-mono text-[12px] text-brand-main-300'>{trace.traceId}</span>
                    <CopyButton text={trace.traceId} className='size-5 self-center' />
                </span>
            </div>

            {stats.length > 0 && (
                <div
                    data-slot='trace-stat-strip'
                    className='mt-3.5 grid overflow-hidden rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'
                    style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 8rem), 1fr))' }}
                >
                    {stats.map((s) => (
                        <div key={s.label} className='min-w-0 px-3.5 py-2.5 shadow-[inset_-0.5px_-0.5px_0_var(--es-edge)]'>
                            <div data-slot='stat-label' className='truncate text-[11.5px] text-brand-main-400'>
                                {s.label}
                            </div>
                            <div data-slot='stat-value' className='mt-0.5 truncate text-[15px] font-medium text-brand-main-50 tabular-nums'>
                                {s.value}
                            </div>
                        </div>
                    ))}
                </div>
            )}
        </div>
    )
}
