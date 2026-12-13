/**
 * Building blocks for the right-hand span pane of the trace detail overlay:
 * provider logo, neutral chips, the span status chip, the metrics card, the
 * error section, the Input/Output section frame and a quiet key/value tree.
 *
 * Colour follows the trace colour key (`trace-viz.ts`): a chip or section
 * icon takes a meaning's colour only when it reports one (a role, a side of
 * the call, a finish, a failure). Everything else stays neutral.
 *
 * Labels on these are string literals on purpose: session replay records
 * attributes, so no title or aria-label may carry span names, models or ids.
 */
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle, ChevronDown, ChevronRight, ChevronsDownUp, ChevronsUpDown, CircleCheck, CircleDashed, CircleX } from 'lucide-react'
import { Iconify, ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { replayMask } from '@/lib/replay-privacy'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { normalizeProviderId } from '@/utils/extract-provider-name'
import { canonicalSpanStatus } from '@/utils/span-status'
import { getAttr } from '@/utils/traces-common'
import { CopyButton, Segmented } from './trace-detail-parts'
import { QUIET_ICON_BUTTON } from './saved-views'
import { meaningBadge, meaningTint, type Meaning } from './trace-viz'

const { Tooltip } = ui

// ---- identity ---------------------------------------------------------------

/** The provider's mark at 14px (or `size`), full colour, never grey-scaled. */
export function ProviderLogo({ provider, size = 14, className }: { provider?: string; size?: number; className?: string }) {
    if (!provider) return null
    const asset = getProviderAsset(normalizeProviderId(provider))
    return (
        <span
            data-slot='provider-logo'
            aria-hidden
            className={cn('grid shrink-0 place-items-center self-center', className)}
            style={{ width: size, height: size }}
        >
            {asset.type === 'image' ? (
                <img
                    src={asset.value}
                    alt=''
                    className={cn('size-full object-contain', asset.light && 'brightness-0 invert light:invert-0')}
                />
            ) : (
                <Iconify.Icon icon={asset.value} className='size-full text-brand-main-200' />
            )}
        </span>
    )
}

// ---- chips ------------------------------------------------------------------

/**
 * A chip: kind, Cached, finish reason, counts, "parsed". Neutral unless it
 * carries a meaning from the colour key (`tone`), or reports a failure.
 */
export function Chip({
    children,
    className,
    danger = false,
    tone = 'neutral',
}: {
    children: ReactNode
    className?: string
    danger?: boolean
    tone?: Meaning
}) {
    const t = danger ? 'error' : tone
    return (
        <span
            data-tone={t}
            className={cn(
                'inline-flex h-5 shrink-0 items-center gap-1 self-center rounded-[5px] px-1.5 text-[11.5px] font-medium whitespace-nowrap',
                t === 'neutral' ? `${meaningTint.neutral.soft} text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]` : meaningBadge(t),
                className,
            )}
        >
            {children}
        </span>
    )
}

/**
 * OK, Failed or Unset. OK is neutral with a small green check; Failed is red;
 * Unset is neutral and its tooltip shows the raw status code.
 */
export function SpanStatusChip({ statusCode }: { statusCode?: string }) {
    const status = canonicalSpanStatus(statusCode)
    if (status === 'ERROR') {
        return (
            <Chip danger>
                <CircleX className='size-3' aria-hidden />
                Failed
            </Chip>
        )
    }
    if (status === 'OK') {
        return (
            <Chip>
                <CircleCheck className='size-3 text-success' aria-hidden />
                OK
            </Chip>
        )
    }
    return (
        <Tooltip content={`Status code: ${statusCode || 'not set'}`}>
            <span className='inline-flex self-center'>
                <Chip>
                    <CircleDashed className='size-3' aria-hidden />
                    Unset
                </Chip>
            </span>
        </Tooltip>
    )
}

/** A neutral text link that underlines on hover ("Open span →", "called by"). */
export function QuietLink({ children, onClick, className }: { children: ReactNode; onClick: () => void; className?: string }) {
    return (
        <button
            type='button'
            onClick={(e) => {
                e.stopPropagation()
                onClick()
            }}
            className={cn(
                'inline-flex shrink-0 items-center gap-1 text-[12px] text-brand-main-300 underline-offset-2 outline-none hover:text-brand-main-50 hover:underline focus-visible:underline',
                className,
            )}
        >
            {children}
        </button>
    )
}

// ---- metrics card -----------------------------------------------------------

export type MetricCell = { label: string; value: ReactNode; wide?: boolean; danger?: boolean }

/**
 * A 3-column key/value grid. Cells that have no value are left out by the
 * caller, never drawn as dashes. Wide cells (commands, URLs) take a full row.
 */
export function MetricsGrid({ cells, columns = 3, className }: { cells: MetricCell[]; columns?: number; className?: string }) {
    if (cells.length === 0) return null
    return (
        <dl
            data-slot='span-metrics'
            className={cn(
                'grid overflow-hidden rounded-[8px] shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
                className,
            )}
            style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}
        >
            {cells.map((c) => (
                <div
                    key={c.label}
                    className={cn('min-w-0 px-[11px] py-2 shadow-[inset_-0.5px_-0.5px_0_var(--es-edge)]', c.wide && 'col-span-full')}
                >
                    <dt className='truncate text-[11px] text-brand-main-400'>{c.label}</dt>
                    <dd
                        className={cn(
                            'mt-0.5 flex min-w-0 items-baseline gap-1.5 truncate text-[13px] whitespace-nowrap tabular-nums',
                            c.danger ? 'text-danger' : 'text-brand-main-50',
                            c.wide && 'font-mono text-[12px]',
                        )}
                        {...replayMask}
                    >
                        {c.value}
                    </dd>
                </div>
            ))}
        </dl>
    )
}

/** Muted unit text inside a metric value ("in", "out", "18% of trace"). */
export function Unit({ children }: { children: ReactNode }) {
    return <small className='text-[11.5px] font-normal text-brand-main-400'>{children}</small>
}

// ---- error section ----------------------------------------------------------

type ExceptionInfo = { type?: string; message?: string; stack?: string }

/** The error type, message and stack, from attributes or an `exception` event. */
export function spanException(span: Span): ExceptionInfo {
    const fromAttrs: ExceptionInfo = {
        type: getAttr(span, 'exception.type') || getAttr(span, 'error.type') || undefined,
        message: getAttr(span, 'exception.message') || undefined,
        stack: getAttr(span, 'exception.stacktrace') || getAttr(span, 'error.stack') || undefined,
    }
    const events = ((span as any).events ?? []) as Array<{ name?: string; attributes?: Record<string, string> }>
    const ev = events.find((e) => e?.name === 'exception')
    return {
        type: fromAttrs.type || ev?.attributes?.['exception.type'] || undefined,
        message: fromAttrs.message || ev?.attributes?.['exception.message'] || undefined,
        stack: fromAttrs.stack || ev?.attributes?.['exception.stacktrace'] || undefined,
    }
}

const STACK_PREVIEW_LINES = 4

/**
 * Red error block shown above the tabs: type, message, the error facts
 * (code, retryable, provider) and a collapsible stack trace.
 */
export function ErrorSection({ span }: { span: Span }) {
    const [stackOpen, setStackOpen] = useState(false)
    if (canonicalSpanStatus(span.statusCode) !== 'ERROR') return null
    const ex = spanException(span)
    const message = span.statusMessage || getAttr(span, 'error.message') || ex.message
    const code = getAttr(span, 'error.code') || getAttr(span, 'http.status_code')
    const retryable = getAttr(span, 'error.retryable')
    const provider = getAttr(span, 'error.provider')
    if (!message && !ex.type && !ex.stack) return null

    const stackLines = ex.stack ? ex.stack.split('\n') : []
    const longStack = stackLines.length > STACK_PREVIEW_LINES + 1
    const copyText = [ex.type, message, ex.stack].filter(Boolean).join('\n')
    const facts = [
        code && `code ${code}`,
        retryable === 'true' ? 'retryable' : retryable === 'false' ? 'not retryable' : undefined,
        provider && `from ${provider}`,
    ].filter(Boolean) as string[]

    return (
        <div
            data-slot='span-error'
            className='rounded-[9px] bg-danger-surface/70 shadow-[inset_0_0_0_0.5px_color-mix(in_oklab,var(--color-danger)_30%,transparent)]'
        >
            <div className='flex h-9 items-center gap-2 pr-2 pl-[11px] text-[12.5px] font-medium text-danger'>
                <AlertTriangle className='size-3.5 shrink-0' aria-hidden />
                <span className='min-w-0 truncate' {...replayMask}>
                    {ex.type || 'Error'}
                </span>
                {facts.length > 0 && (
                    <span className='min-w-0 truncate text-[11.5px] font-normal opacity-80' {...replayMask}>
                        {facts.join(' · ')}
                    </span>
                )}
                <span className='ml-auto' />
                <CopyButton text={copyText} className='text-danger hover:text-danger' />
            </div>
            <div className='px-3 pb-[11px]' {...replayMask}>
                {message && <div className='font-mono text-[12.5px] break-words text-danger'>{message}</div>}
                {stackLines.length > 0 && (
                    <>
                        <pre className='mt-2 overflow-x-auto font-mono text-[11.5px] leading-[1.55] whitespace-pre text-danger/80'>
                            {(stackOpen || !longStack ? stackLines : stackLines.slice(0, STACK_PREVIEW_LINES + 1)).join('\n')}
                        </pre>
                        {longStack && (
                            <Divider onClick={() => setStackOpen(!stackOpen)} className='text-danger/80'>
                                {stackOpen ? 'Show less' : `Show full stack · ${stackLines.length - 1} frames`}
                            </Divider>
                        )}
                    </>
                )}
            </div>
        </div>
    )
}

/** A centred button between two hairlines: "Show all", "Show full stack". */
export function Divider({ children, onClick, className }: { children: ReactNode; onClick: () => void; className?: string }) {
    return (
        <button
            type='button'
            onClick={onClick}
            className={cn(
                'mt-1.5 flex w-full items-center gap-2 text-[11.5px] text-brand-main-400 outline-none before:h-px before:flex-1 before:bg-[var(--es-edge)] after:h-px after:flex-1 after:bg-[var(--es-edge)] hover:text-brand-main-50 focus-visible:text-brand-main-50',
                className,
            )}
        >
            {children}
        </button>
    )
}

// ---- section frame ----------------------------------------------------------

export type SectionMode = 'formatted' | 'json'
const MODE_OPTIONS = [
    { value: 'formatted', label: 'Formatted' },
    { value: 'json', label: 'JSON' },
] as const

/**
 * The span pane's section frame (the Input/Output frame's look): a raised,
 * hairline-edged card whose header is one 36px row with its title centred.
 */
export const PANE_SECTION_CLASS = 'rounded-[9px] bg-[var(--es-raised-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]'
export const PANE_SECTION_HEADER_CLASS = 'flex h-9 w-full min-w-0 items-center gap-2 px-3'
/** Hairline under an open section's header. */
export const PANE_SECTION_HEADER_OPEN_CLASS = 'shadow-[inset_0_-0.5px_0_var(--es-edge)]'
/**
 * Every key/value row in the span pane (metrics and attributes): one 12px
 * inset and one label column, so values share an x across sections. Rows are
 * divided by a hairline on top; the first row sits under the header's own.
 */
export const PANE_ROW_CLASS =
    'grid grid-cols-[minmax(0,11rem)_minmax(0,1fr)] items-start gap-x-3 gap-y-1 px-3 py-2 shadow-[inset_0_0.5px_0_var(--es-edge)] first:shadow-none'

/** Expand-all / collapse-all broadcast: messages open or close when `n` changes. */
export type FoldSignal = { open: boolean; n: number }

/**
 * The Input or Output frame: icon, title, badges, source, a per-section
 * Formatted/JSON switch, expand/collapse all, copy and collapse. Its left
 * edge is the pane edge, so headers and message accents share one x.
 */
export function IOSection({
    icon: Icon,
    tone = 'neutral',
    title,
    badges,
    source,
    mode,
    onModeChange,
    onFoldAll,
    copyText,
    children,
}: {
    icon: React.ElementType
    /** The section's meaning (input is the user's, output is its producer's); tints the header icon. */
    tone?: Meaning
    title: string
    badges?: ReactNode
    source?: ReactNode
    mode?: SectionMode
    onModeChange?: (mode: SectionMode) => void
    /** Present when the body has messages to expand or collapse together. */
    onFoldAll?: (open: boolean) => void
    copyText?: string
    children: ReactNode
}) {
    const [open, setOpen] = useState(true)
    const [allOpen, setAllOpen] = useState(true)
    return (
        <section data-slot='io-section' className='rounded-[9px] bg-[var(--es-raised-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]'>
            <header
                data-slot='io-section-header'
                className={cn('flex h-9 min-w-0 items-center gap-2 pr-2 pl-[11px]', open && 'shadow-[inset_0_-0.5px_0_var(--es-edge)]')}
            >
                <Icon
                    className={cn('size-3.5 shrink-0 self-center', tone === 'neutral' ? 'text-brand-main-400' : meaningTint[tone].text)}
                    aria-hidden
                />
                <b className='shrink-0 text-[12.5px] font-medium text-brand-main-50'>{title}</b>
                {badges}
                {source && <span className='min-w-0 truncate font-mono text-[11px] text-brand-main-450'>{source}</span>}
                <span className='ml-auto flex shrink-0 items-center gap-0.5 pl-1'>
                    {mode && onModeChange && (
                        <span className='mr-1'>
                            <Segmented label="View" value={mode} options={MODE_OPTIONS} onChange={onModeChange} />
                        </span>
                    )}
                    {onFoldAll && (
                        <Tooltip content={allOpen ? 'Collapse all messages' : 'Expand all messages'}>
                            <button
                                type='button'
                                aria-label={allOpen ? 'Collapse all messages' : 'Expand all messages'}
                                className={cn(QUIET_ICON_BUTTON, 'size-6')}
                                onClick={() => {
                                    const next = !allOpen
                                    setAllOpen(next)
                                    setOpen(true)
                                    onFoldAll(next)
                                }}
                            >
                                {allOpen ? <ChevronsDownUp className='size-3.5' /> : <ChevronsUpDown className='size-3.5' />}
                            </button>
                        </Tooltip>
                    )}
                    {copyText && <CopyButton text={copyText} />}
                    <button
                        type='button'
                        aria-label={open ? 'Collapse section' : 'Expand section'}
                        aria-expanded={open}
                        className={cn(QUIET_ICON_BUTTON, 'size-6')}
                        onClick={() => setOpen(!open)}
                    >
                        {open ? <ChevronDown className='size-3.5' /> : <ChevronRight className='size-3.5' />}
                    </button>
                </span>
            </header>
            {open && <div data-slot='io-section-body'>{children}</div>}
        </section>
    )
}

// ---- key/value tree ---------------------------------------------------------

/** Parse a string that holds JSON (object or array); undefined when it doesn't. */
export function parseJsonString(value: unknown): object | undefined {
    if (typeof value !== 'string') return undefined
    const t = value.trim()
    if (!(t.startsWith('{') && t.endsWith('}')) && !(t.startsWith('[') && t.endsWith(']'))) return undefined
    try {
        const parsed = JSON.parse(t)
        return parsed && typeof parsed === 'object' ? parsed : undefined
    } catch {
        return undefined
    }
}

const isBranch = (v: unknown): v is object => v !== null && typeof v === 'object'

function leafText(v: unknown): string {
    if (typeof v === 'string') return JSON.stringify(v)
    if (v === undefined) return 'undefined'
    return String(v)
}

function KVNode({ name, value, depth, openDepth }: { name: string; value: unknown; depth: number; openDepth: number }) {
    // A string holding JSON is shown as the tree it encodes, marked "parsed".
    const parsed = useMemo(() => parseJsonString(value), [value])
    const shown = parsed ?? value
    const branch = isBranch(shown)
    const [open, setOpen] = useState(depth < openDepth)
    const entries = branch ? Object.entries(shown as object) : []
    const count = branch ? (Array.isArray(shown) ? `[${entries.length}]` : `{${entries.length}}`) : ''
    const pad = { paddingLeft: depth * 14 }
    return (
        <>
            <div className='contents'>
                {branch ? (
                    <button
                        type='button'
                        onClick={() => setOpen(!open)}
                        className='flex min-w-0 items-center gap-1 text-left font-mono text-[12px] text-brand-main-400 outline-none hover:text-brand-main-50'
                        style={pad}
                    >
                        {open ? <ChevronDown className='size-3 shrink-0' aria-hidden /> : <ChevronRight className='size-3 shrink-0' aria-hidden />}
                        <span className='truncate'>{name}</span>
                    </button>
                ) : (
                    <span className='min-w-0 truncate font-mono text-[12px] text-brand-main-400' style={{ paddingLeft: depth * 14 + 16 }}>
                        {name}
                    </span>
                )}
                <span className='flex min-w-0 items-baseline gap-1.5 font-mono text-[12px]'>
                    {branch ? (
                        <>
                            <span className='text-brand-main-450'>{count}</span>
                            {parsed && <Chip className='h-4 px-1 text-[10.5px]'>parsed</Chip>}
                        </>
                    ) : (
                        <span className='min-w-0 break-words whitespace-pre-wrap text-brand-main-50'>{leafText(shown)}</span>
                    )}
                </span>
            </div>
            {branch &&
                open &&
                entries.map(([k, v]) => (
                    <KVNode key={k} name={Array.isArray(shown) ? `[${k}]` : k} value={v} depth={depth + 1} openDepth={openDepth} />
                ))}
        </>
    )
}

/**
 * A quiet two-column tree: keys in the meta grey, values in the main text
 * colour, a fold chevron and child count on every branch, and strings that
 * hold JSON parsed and marked "parsed". No syntax colours.
 */
export function KeyValueTree({ data, openDepth = 2, className }: { data: unknown; openDepth?: number; className?: string }) {
    const root = parseJsonString(data) ?? data
    if (!isBranch(root)) {
        return <pre className={cn('font-mono text-[12px] break-words whitespace-pre-wrap text-brand-main-50', className)}>{leafText(root)}</pre>
    }
    const entries = Object.entries(root)
    if (entries.length === 0) {
        return <span className={cn('font-mono text-[12px] text-brand-main-450', className)}>{Array.isArray(root) ? '[]' : '{}'}</span>
    }
    return (
        <div data-slot='kv-tree' className={cn('grid grid-cols-[minmax(0,max-content)_minmax(0,1fr)] gap-x-3 gap-y-[5px]', className)} {...replayMask}>
            {entries.map(([k, v]) => (
                <Fragment key={k}>
                    <KVNode name={Array.isArray(root) ? `[${k}]` : k} value={v} depth={0} openDepth={openDepth} />
                </Fragment>
            ))}
        </div>
    )
}

/** Neutral colours for the shared JsonViewer: keys grey, values main text. */
export const NEUTRAL_JSON =
    '[&_.json-view]:!text-brand-main-50 [&_.json-view--property]:!text-brand-main-400 [&_.json-view--string]:!text-brand-main-50 [&_.json-view--number]:!text-brand-main-50 [&_.json-view--boolean]:!text-brand-main-50 [&_.json-view--null]:!text-brand-main-400 [&_.json-view--index]:!text-brand-main-400'

/** Re-render children when the global mode changes but keep a local override. */
export function useSectionMode(globalMode: SectionMode): [SectionMode, (m: SectionMode) => void] {
    const [mode, setMode] = useState<SectionMode>(globalMode)
    useEffect(() => setMode(globalMode), [globalMode])
    return [mode, setMode]
}

/**
 * Long content folds to about `max` px behind a fade and a "Show all"
 * divider. Nothing is hard-cut: the divider always reveals the rest.
 */
export function ShowAll({ children, max = 320, label = 'Show all' }: { children: ReactNode; max?: number; label?: string }) {
    const ref = useRef<HTMLDivElement>(null)
    const [tall, setTall] = useState(false)
    const [open, setOpen] = useState(false)
    useLayoutEffect(() => {
        const el = ref.current
        if (el) setTall(el.scrollHeight > max + 24)
    }, [children, max])
    const folded = tall && !open
    return (
        <>
            <div ref={ref} className={cn('relative', folded && 'overflow-hidden')} style={folded ? { maxHeight: max } : undefined}>
                {children}
                {folded && (
                    <div
                        aria-hidden
                        className='pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-b from-transparent to-[var(--es-raised-bg)]'
                    />
                )}
            </div>
            {tall && <Divider onClick={() => setOpen(!open)}>{open ? 'Show less' : label}</Divider>}
        </>
    )
}
