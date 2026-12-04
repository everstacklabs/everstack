/**
 * The top of the trace detail overlay: the action bar (previous/next, compare,
 * logs, close), the title with status and kind, the meta line, and the stat
 * strip. Everything here reads the trace summary row, so it paints at once
 * while the spans load. All blocks start at DETAIL_GUTTER.
 */
import type { ReactNode } from 'react'
import dayjs from 'dayjs'
import { Link } from '@tanstack/react-router'
import { ArrowUpRight, ChevronDown, ChevronUp, GitCompare, X } from 'lucide-react'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'
import { isSpanError } from '@/utils/span-status'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { inferProviderFromModel } from '@/utils/infer-provider-from-model'
import { TONE_CLASS, traceKindStyle } from '@/utils/trace-kind-style'
import { ProviderDisplay } from '../providers/provider-icon'
import { QUIET_ICON_BUTTON } from './saved-views'
import {
    CLIENT_TO_PROVIDER,
    RESERVED_CLIENT_KEY,
    RESERVED_TRACE_NAME_KEY,
    durationMs,
    fmtCost,
    fmtDuration,
    fmtTokens,
    llmCalls,
    llmMs,
    modelOf,
    toolCalls,
    traceStartMs,
} from './trace-grid'
import { DETAIL_GUTTER } from './trace-detail-layout'
import { CopyButton, Kbd, MetaDot, StatusChip } from './trace-detail-parts'

const { Button, Tooltip } = ui

const toNum = (v: number | bigint | undefined | null) => (v == null ? 0 : typeof v === 'bigint' ? safeBigIntToNumber(v) : v)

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
        <div className='flex h-12 shrink-0 items-center gap-1.5 border-b border-[var(--es-edge)]' style={gutter}>
            <Tooltip content='Previous trace'>
                <Button variant='outline' size='icon' className='size-7' disabled={!canGoPrevious} onClick={onPrevious} aria-label='Previous trace'>
                    <ChevronUp className='size-4' />
                </Button>
            </Tooltip>
            <Tooltip content='Next trace'>
                <Button variant='outline' size='icon' className='size-7' disabled={!canGoNext} onClick={onNext} aria-label='Next trace'>
                    <ChevronDown className='size-4' />
                </Button>
            </Tooltip>
            <span className='ml-1.5 hidden items-center gap-1 text-[11.5px] text-brand-main-450 sm:flex'>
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
                        Logs for this trace
                        <ArrowUpRight className='size-3.5' />
                    </Button>
                </>
            )}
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
export function traceStats(trace: Trace): Stat[] {
    const stats: Stat[] = []
    const ms = durationMs(trace)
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

    if (trace.totalCost > 0) stats.push({ label: 'Cost', value: fmtCost(trace.totalCost) })

    const total = toNum(trace.tokenBreakdown?.totalTokens)
    if (total > 0) {
        const input = toNum(trace.tokenBreakdown?.inputTokens)
        const output = toNum(trace.tokenBreakdown?.outputTokens)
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
    } else if (trace.spanCount > 0) {
        stats.push({
            label: 'Calls',
            value: (
                <>
                    {trace.spanCount} <Small>{trace.spanCount === 1 ? 'span' : 'spans'}</Small>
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
    const model = modelOf(trace)
    const provider = trace.provider || inferProviderFromModel(model)
    const stats = traceStats(trace)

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

            <div className='mt-1.5 flex min-w-0 items-baseline gap-2 text-[12.5px] whitespace-nowrap text-brand-main-400 tabular-nums' {...replayMask}>
                {start > 0 && (
                    <span className='shrink-0'>
                        {dayjs(start).format('MMM D, HH:mm:ss')}
                        {end > start && <> → {dayjs(end).format(sameDay ? 'HH:mm:ss' : 'MMM D, HH:mm:ss')}</>}
                    </span>
                )}
                {trace.spanCount > 0 && (
                    <>
                        <MetaDot />
                        <span className='shrink-0'>
                            {trace.spanCount} {trace.spanCount === 1 ? 'span' : 'spans'}
                            {trace.errorCount > 0 && <span className='text-danger'>, {trace.errorCount} failed</span>}
                        </span>
                    </>
                )}
                {model && (
                    <>
                        <MetaDot />
                        <span className='flex min-w-0 items-baseline gap-1.5'>
                            {provider && (
                                <span className='grid size-4 shrink-0 place-items-center self-center overflow-hidden rounded-[4px]'>
                                    <ProviderDisplay providerName={provider} isActive={false} useImage size='sm' />
                                </span>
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
                <span className='flex shrink-0 items-baseline gap-0.5'>
                    <span className='font-mono text-[12px] text-brand-main-300'>{trace.traceId}</span>
                    <CopyButton text={trace.traceId} className='size-5 self-center' />
                </span>
            </div>

            {stats.length > 0 && (
                <div
                    data-slot='trace-stat-strip'
                    className='mt-3.5 grid overflow-hidden rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'
                    style={{ gridTemplateColumns: `repeat(${stats.length}, minmax(0, 1fr))` }}
                >
                    {stats.map((s, i) => (
                        <div key={s.label} className={cn('min-w-0 px-3.5 py-2.5', i > 0 && 'border-l border-[var(--es-edge)]')}>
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
