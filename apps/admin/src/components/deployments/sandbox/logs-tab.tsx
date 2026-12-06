import { Fragment, useState, useRef, useEffect, useLayoutEffect, useCallback, useMemo, memo, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { useSandboxLogs } from '@/hooks/deployments/use-sandbox'
import { useSandboxLogHistory, useSandboxLogHistoryInfo, type HistoryError } from '@/hooks/deployments/use-sandbox-log-history'
import { useActiveInstance, useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { Iconify } from '@everstack/ui/icons'
import { formatRelativeTime } from '@everstack/utils/functions/datetime'
import { EsqlFilterBar } from '@/components/common/esql-filter-bar'
import type { EsqlQuickFilter, EsqlSchemaField } from '@/components/common/esql-autocomplete'
import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { TimeScopePill, type TimeScopePreset } from '@/components/layout/shell/time-scope-pill'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import {
    hasQueryTerm,
    matchesSandboxLogFilter,
    parseSandboxLogQuery,
    SANDBOX_LOG_FIELDS,
    sandboxLogValueTone,
    toggleQueryTerm,
} from '@/utils/esql/sandbox-logs'
import {
    buildLogRows,
    formatClock,
    formatDuration,
    historyToLogRows,
    matchableRow,
    parseLogLines,
    type LogRow,
} from './log-rows'

const { Tabs, TabsTrigger } = ui

// Rows rendered at once. A busy sandbox can log tens of thousands of lines;
// the latest rows are what a live tail is for, and earlier ones are a click
// away.
const RENDER_LIMIT = 1000

const SEARCH_DOCS_URL = 'https://docs.everstack.ai/getting-started/observability/search/'

const SOURCE_LABEL: Record<LogRow['source'], string> = {
    system: 'Event',
    shell: 'Shell',
    api: 'API',
}

const SOURCE_CLASS: Record<LogRow['source'], string> = {
    system: 'bg-info-surface text-info',
    shell: 'bg-neutral-surface text-brand-main-300',
    api: 'bg-warning-surface text-warning',
}

type Mode = 'live' | 'history'

const DAY = 86_400_000
const EPOCH = new Date(0)
const RANGE_PRESETS = [
    { key: '15m', label: 'Last 15 minutes', ms: 15 * 60_000 },
    { key: '1h', label: 'Last hour', ms: 3_600_000 },
    { key: '6h', label: 'Last 6 hours', ms: 6 * 3_600_000 },
    { key: '24h', label: 'Last 24 hours', ms: DAY },
    { key: '7d', label: 'Last 7 days', ms: 7 * DAY },
    { key: '30d', label: 'Last 30 days', ms: 30 * DAY },
    { key: '90d', label: 'Last 90 days', ms: 90 * DAY },
] as const

type Range = { key: string; from: Date; to: Date }

/** A relative preset, resolved now and then frozen so pages line up. */
function presetRange(key: string): Range {
    const preset = RANGE_PRESETS.find((p) => p.key === key) ?? RANGE_PRESETS[3]
    const to = new Date()
    return { key: preset.key, from: new Date(to.getTime() - preset.ms), to }
}

function rangeLabel(range: Range): string {
    const preset = RANGE_PRESETS.find((p) => p.key === range.key)
    if (preset) return preset.label
    const fmt = (d: Date) => d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false })
    return `${fmt(range.from)} to ${fmt(range.to)}`
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

const QUICK_FILTERS = [
    { label: 'stderr', term: '@stream:stderr', tone: 'danger' },
    { label: 'Errors', term: '@level:error', tone: 'danger' },
    { label: 'Exit code > 0', term: '@exit_code>0', tone: 'danger' },
] satisfies EsqlQuickFilter[]

/** Distinct values, most recent first, for the value suggester. */
function recentValues(rows: readonly LogRow[], read: (r: LogRow) => string | null | undefined, prefix: string): string[] {
    const p = prefix.toLowerCase()
    const out: string[] = []
    const seen = new Set<string>()
    for (let i = rows.length - 1; i >= 0 && out.length < 20; i--) {
        const v = read(rows[i])
        if (!v || seen.has(v) || (p && !v.toLowerCase().includes(p))) continue
        seen.add(v)
        out.push(v)
    }
    return out
}

export function LogsTab() {
    const { activeSessionId: pinnedSessionId, activeSandboxId, pinned } = useSandboxContext()
    const { instance } = useActiveInstance()
    // A stopped sandbox keeps its session id; only stream while it runs.
    const activeSessionId = instance && isSandboxRunning(instance) ? pinnedSessionId : undefined
    const [mode, setMode] = useState<Mode>('live')
    const [query, setQuery] = useState('')
    const [range, setRange] = useState<Range>(() => presetRange('24h'))
    const [expanded, setExpanded] = useState<ReadonlySet<number>>(() => new Set())
    const [autoScroll, setAutoScroll] = useState(true)
    const [showAll, setShowAll] = useState(false)
    const logsEndRef = useRef<HTMLDivElement>(null)
    const containerRef = useRef<HTMLDivElement>(null)

    const parsed = useMemo(() => parseSandboxLogQuery(query), [query])
    const filter = useMemo(() => (parsed.ok ? parsed.filter : []), [parsed])

    // ── Live ─────────────────────────────────────────────────────────
    const { logs, isStreaming, startStreaming, stopStreaming, clearLogs } = useSandboxLogs(activeSessionId)
    const liveRows = useMemo(() => buildLogRows(parseLogLines(logs)), [logs])

    // ── History ──────────────────────────────────────────────────────
    const info = useSandboxLogHistoryInfo(activeSandboxId)
    const historyOff = info.data?.enabled === false
    const history = useSandboxLogHistory(activeSandboxId, {
        from: range.from,
        to: range.to,
        filter,
        active: mode === 'history' && !historyOff,
    })
    const retentionDays = history.retentionDays ?? info.data?.retentionDays ?? null
    const enabled = history.enabled ?? info.data?.enabled ?? null

    // Block ids to stable row ids, so expanded rows survive "Load older".
    const blockIds = useRef(new Map<string, number>())
    const idFor = useCallback((key: string) => {
        const m = blockIds.current
        let id = m.get(key)
        if (id === undefined) {
            id = m.size + 1
            m.set(key, id)
        }
        return id
    }, [])
    const historyRows = useMemo(() => historyToLogRows(history.rows, idFor), [history.rows, idFor])

    // Live's "Load older": history from before the live buffer, prepended
    // above it. The live tail keeps streaming underneath; nothing newer is
    // dropped. Ids are negative so they never meet the live rows' ids.
    const [backfill, setBackfill] = useState<{ from: Date; to: Date } | null>(null)
    const older = useSandboxLogHistory(activeSandboxId, {
        from: backfill?.from ?? EPOCH,
        to: backfill?.to ?? EPOCH,
        filter,
        active: mode === 'live' && backfill !== null && !historyOff,
    })
    const olderIds = useRef(new Map<string, number>())
    const olderIdFor = useCallback((key: string) => {
        const m = olderIds.current
        let id = m.get(key)
        if (id === undefined) {
            id = -(m.size + 1)
            m.set(key, id)
        }
        return id
    }, [])
    const olderRows = useMemo(() => historyToLogRows(older.rows, olderIdFor), [older.rows, olderIdFor])
    useEffect(() => {
        setBackfill(null)
        olderIds.current = new Map()
    }, [activeSandboxId])

    const rows = mode === 'live' ? liveRows : historyRows
    // The gateway already filtered history (it returns whole blocks); live
    // rows are filtered here with the same rules.
    const visibleLive = useMemo(
        () => (filter.length > 0 ? liveRows.filter((r) => matchesSandboxLogFilter(matchableRow(r, activeSessionId ?? null), filter)) : liveRows),
        [liveRows, filter, activeSessionId],
    )
    const visibleRows = useMemo(
        () => (mode === 'live' ? (backfill ? [...olderRows, ...visibleLive] : visibleLive) : historyRows),
        [mode, backfill, olderRows, visibleLive, historyRows],
    )
    const hiddenCount = mode === 'live' && !showAll && !backfill ? Math.max(0, visibleRows.length - RENDER_LIMIT) : 0
    const renderedRows = hiddenCount > 0 ? visibleRows.slice(hiddenCount) : visibleRows
    // Where the live tail starts under prepended history, for its divider.
    const liveStartId = mode === 'live' && backfill && olderRows.length > 0 ? visibleLive[0]?.id : undefined

    const switchMode = useCallback((next: Mode) => {
        setMode(next)
        setExpanded(new Set())
        setAutoScroll(true)
        setBackfill(null)
    }, [])

    const toggle = useCallback((id: number) => {
        setExpanded((prev) => {
            const next = new Set(prev)
            if (next.has(id)) next.delete(id)
            else next.add(id)
            return next
        })
    }, [])

    const handleClear = useCallback(() => {
        clearLogs()
        setExpanded(new Set())
        setShowAll(false)
        setBackfill(null)
    }, [clearLogs])

    // Follow the tail while the user is at the bottom. Keyed on the last
    // row's id and output length so output folding into an open command row
    // also scrolls.
    const last = visibleRows[visibleRows.length - 1]
    const tailKey = last ? `${mode}:${last.id}:${last.output.length}:${visibleRows.length}` : ''
    useEffect(() => {
        if (autoScroll && logsEndRef.current) {
            logsEndRef.current.scrollIntoView({ block: 'end' })
        }
    }, [tailKey, autoScroll])

    // "Load older" prepends rows: keep the rows the reader was looking at
    // where they were.
    const firstKey = renderedRows[0]?.id
    const prepending = mode === 'history' ? history.loadingOlder : older.loadingOlder || older.status === 'loading'
    const scrollAnchor = useRef<{ height: number; top: number } | null>(null)
    const holdScroll = useCallback(() => {
        const el = containerRef.current
        if (el) scrollAnchor.current = { height: el.scrollHeight, top: el.scrollTop }
        setAutoScroll(false)
    }, [])
    const beginLoadOlder = useCallback(() => {
        holdScroll()
        history.loadOlder()
    }, [history, holdScroll])
    /** Live: the first click fetches what came before the buffer, later clicks page further back. */
    const loadOlderFromLive = useCallback(() => {
        holdScroll()
        if (backfill) {
            older.loadOlder()
            return
        }
        const first = liveRows.find((r) => r.time)?.time ?? new Date()
        const floor = retentionDays ? Date.now() - retentionDays * DAY : 0
        setShowAll(true)
        setBackfill({ from: new Date(floor), to: new Date(first.getTime() - 1) })
    }, [backfill, older, liveRows, retentionDays, holdScroll])
    useLayoutEffect(() => {
        const el = containerRef.current
        const anchor = scrollAnchor.current
        if (!el || !anchor || prepending) return
        el.scrollTop = anchor.top + (el.scrollHeight - anchor.height)
        scrollAnchor.current = null
        // Everything fits: there is no "latest" to jump to.
        if (el.scrollHeight <= el.clientHeight + 50) setAutoScroll(true)
    }, [firstKey, prepending])

    const handleScroll = useCallback(() => {
        if (!containerRef.current) return
        const { scrollTop, scrollHeight, clientHeight } = containerRef.current
        setAutoScroll(scrollHeight - scrollTop - clientHeight < 50)
    }, [])

    // ── Filter bar ───────────────────────────────────────────────────
    const fields: EsqlSchemaField[] = useMemo(() => {
        const suggest: Record<string, (prefix: string) => string[]> = {
            command: (p) => recentValues(rows, (r) => (r.kind === 'command' ? r.title.split('\n', 1)[0] : null), p),
            session: (p) => recentValues(rows, (r) => r.session ?? (mode === 'live' ? activeSessionId : null), p),
            exit_code: (p) => {
                const codes = recentValues(rows, (r) => (r.exit ? String(r.exit.code) : null), p)
                return codes.includes('0') || (p && !'0'.startsWith(p)) ? codes : ['0', ...codes]
            },
        }
        return SANDBOX_LOG_FIELDS.map((f) => ({
            name: f.name,
            description: f.description,
            values: f.values,
            suggest: suggest[f.name],
            tone: (v: string) => sandboxLogValueTone(f.name, v),
        }))
    }, [rows, mode, activeSessionId])

    const applyQuery = useCallback((next: string) => {
        const result = parseSandboxLogQuery(next)
        if (!result.ok) return result.error
        setQuery(next)
        setAutoScroll(true)
        return null
    }, [])

    const presets: TimeScopePreset[] = RANGE_PRESETS.map((p) => {
        const beyond = retentionDays != null && p.ms > retentionDays * DAY
        return { key: p.key, label: p.label, disabled: beyond, note: beyond ? `Past this plan’s ${plural(retentionDays, 'day')}` : undefined }
    })
    const minDate = retentionDays != null ? new Date(Date.now() - retentionDays * DAY) : undefined

    const filtering = filter.length > 0
    const atRetentionFloor = retentionDays != null && range.from.getTime() <= Date.now() - retentionDays * DAY + 60_000

    return (
        <div className="relative flex h-full min-h-0 flex-col">
            {/* One toolbar row: view, search, then what the view needs. */}
            <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-3 py-2">
                {!pinned && <SandboxSessionPicker />}

                <Tabs value={mode} onValueChange={(v) => switchMode(v as Mode)}>
                    <SlidingTabsList className={SEGMENTED_LIST_CLASS} aria-label="Logs view">
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="live">
                            <LiveDot on={mode === 'live' && !!activeSessionId && isStreaming} />
                            Live
                        </TabsTrigger>
                        <TabsTrigger className={SEGMENTED_TRIGGER_CLASS} value="history">
                            <Iconify.Icon icon="heroicons:clock" className="size-3.5" />
                            History
                        </TabsTrigger>
                    </SlidingTabsList>
                </Tabs>

                <EsqlFilterBar
                    variant="field"
                    className="min-w-0 flex-1 max-md:order-last max-md:basis-full"
                    dialect={{
                        value: query,
                        onApply: applyQuery,
                        fields,
                        operators: true,
                        quickFilters: QUICK_FILTERS,
                        isTermOn: (term) => hasQueryTerm(query, term),
                        onToggleTerm: (term) => applyQuery(toggleQueryTerm(query, term)),
                        docsHref: SEARCH_DOCS_URL,
                        placeholder: mode === 'live' ? 'Search the live tail, or type @ for fields' : 'Search history, or type @ for fields',
                    }}
                />

                <div className="ml-auto flex shrink-0 items-center gap-1">
                    {mode === 'history' && !historyOff && (
                        <>
                            <TimeScopePill
                                label={rangeLabel(range)}
                                presets={presets}
                                active={range.key}
                                custom={range.key === 'custom' ? { start: range.from, end: range.to } : null}
                                onPreset={(key) => setRange(presetRange(key))}
                                onCustom={({ start, end }) => setRange({ key: 'custom', from: start, to: end })}
                                minDate={minDate}
                            >
                                {retentionDays != null && (
                                    <p className="max-w-72 text-[11.5px] leading-snug text-brand-main-400">
                                        This plan keeps sandbox logs for {plural(retentionDays, 'day')}. Older logs are not available.
                                    </p>
                                )}
                            </TimeScopePill>
                            <QuietIconButton
                                label="Refresh"
                                tooltip="Fetch this range again"
                                icon={<Iconify.Icon icon="heroicons:arrow-path" className="size-3.5" />}
                                onClick={() => (range.key === 'custom' ? history.retry() : setRange(presetRange(range.key)))}
                            />
                        </>
                    )}

                    {mode === 'live' && (
                        <>
                            {isStreaming ? (
                                <QuietIconButton
                                    label="Pause"
                                    tooltip="Pause the live tail"
                                    icon={<Iconify.Icon icon="heroicons:pause-solid" className="size-3.5" />}
                                    onClick={stopStreaming}
                                />
                            ) : (
                                <QuietIconButton
                                    label="Resume"
                                    tooltip="Follow new output"
                                    icon={<Iconify.Icon icon="heroicons:play-solid" className="size-3.5" />}
                                    onClick={startStreaming}
                                    disabled={!activeSessionId}
                                />
                            )}
                            <QuietIconButton
                                label="Clear"
                                tooltip="Clear the view. Nothing is deleted."
                                icon={<Iconify.Icon icon="heroicons:no-symbol" className="size-3.5" />}
                                onClick={handleClear}
                            />
                        </>
                    )}
                </div>
            </div>

            {/* Rows */}
            <div ref={containerRef} onScroll={handleScroll} className="min-h-0 flex-1 overflow-y-auto bg-brand-main-900">
                {mode === 'history' ? (
                    <HistoryBody
                        off={historyOff || enabled === false}
                        status={history.status}
                        error={history.error}
                        rows={renderedRows}
                        expanded={expanded}
                        onToggle={toggle}
                        hasMore={history.hasMore}
                        loadingOlder={history.loadingOlder}
                        olderError={history.olderError}
                        onLoadOlder={beginLoadOlder}
                        onRetry={history.retry}
                        filtering={filtering}
                        onClearFilter={() => setQuery('')}
                        retentionDays={retentionDays}
                        atRetentionFloor={atRetentionFloor}
                        onWiden={
                            retentionDays != null && !atRetentionFloor
                                ? () => {
                                      const widest = [...RANGE_PRESETS].reverse().find((p) => p.ms <= retentionDays * DAY)
                                      setRange(widest ? presetRange(widest.key) : { key: 'custom', from: new Date(Date.now() - retentionDays * DAY), to: new Date() })
                                  }
                                : undefined
                        }
                    />
                ) : liveRows.length === 0 ? (
                    <EmptyState
                        icon="heroicons:document-text"
                        title={!activeSessionId ? 'No sandbox session' : isStreaming ? 'Waiting for activity' : 'Not streaming'}
                        body={
                            !activeSessionId
                                ? 'This sandbox is not running, so there is nothing to follow. Switch to History to see what it logged before.'
                                : isStreaming
                                  ? 'Commands run in the Shell tab or through the Exec API show up here, one row each, with their output.'
                                  : 'Click Stream to follow this sandbox’s logs.'
                        }
                        action={!activeSessionId && enabled ? { label: 'Open history', onClick: () => switchMode('history') } : undefined}
                    />
                ) : visibleRows.length === 0 ? (
                    <EmptyState
                        icon="heroicons:funnel"
                        title="No live rows match this filter"
                        body="The live tail only holds recent output. History searches everything this plan keeps."
                        action={{ label: 'Clear filter', onClick: () => setQuery('') }}
                        secondary={enabled ? { label: 'Search history', onClick: () => switchMode('history') } : undefined}
                    />
                ) : (
                    <ul className="divide-y divide-[var(--es-edge)]">
                        {hiddenCount > 0 ? (
                            <li className="px-3 py-2 text-center">
                                <button onClick={() => setShowAll(true)} className="text-xs text-brand-main-400 hover:text-brand-main-200">
                                    Show {hiddenCount.toLocaleString()} earlier {hiddenCount === 1 ? 'row' : 'rows'}
                                </button>
                            </li>
                        ) : enabled ? (
                            <TopRow>
                                {backfill && older.status === 'error' && older.error ? (
                                    <span className="text-xs text-danger">{older.error.message}</span>
                                ) : backfill && (older.status === 'loading' || older.loadingOlder) ? (
                                    <span className="inline-flex items-center gap-1.5 text-xs text-brand-main-400">
                                        <Iconify.Icon icon="heroicons:arrow-path" className="size-3 motion-safe:animate-spin" />
                                        Loading earlier logs
                                    </span>
                                ) : backfill && older.status === 'ready' && !older.hasMore ? (
                                    <span className="text-xs text-brand-main-450">
                                        {retentionDays != null ? `Start of history. This plan keeps ${plural(retentionDays, 'day')}.` : 'Start of history'}
                                    </span>
                                ) : (
                                    <button type="button" onClick={loadOlderFromLive} className={TOP_PILL}>
                                        <Iconify.Icon icon="heroicons:arrow-up" className="size-3" />
                                        {backfill ? 'Load older' : 'Load earlier logs'}
                                    </button>
                                )}
                            </TopRow>
                        ) : enabled === false ? (
                            <TopRow>
                                <span className="text-xs text-brand-main-400">The live tail holds recent output only. Log history isn’t on for this instance.</span>
                            </TopRow>
                        ) : null}
                        {renderedRows.map((row) => (
                            <Fragment key={row.id}>
                                {row.id === liveStartId && <LiveTailDivider />}
                                <LogRowItem row={row} open={expanded.has(row.id)} onToggle={toggle} />
                            </Fragment>
                        ))}
                    </ul>
                )}
                <div ref={logsEndRef} />
            </div>

            {!autoScroll && visibleRows.length > 0 && (
                <button
                    onClick={() => {
                        setAutoScroll(true)
                        logsEndRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' })
                    }}
                    className="absolute bottom-4 right-4 flex items-center gap-1 rounded-full border border-[var(--es-edge-strong)] bg-[var(--es-raised-bg)] px-3 py-1 text-xs text-brand-main-100 shadow-[var(--es-shadow-floating)] hover:bg-[var(--es-hover)]"
                >
                    <Iconify.Icon icon="heroicons:arrow-down" className="size-3" />
                    Jump to latest
                </button>
            )}
        </div>
    )
}

/** The quiet pill at the top of a list that pages further back. */
const TOP_PILL =
    'inline-flex h-6 items-center gap-1.5 rounded-full px-2.5 text-xs text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function TopRow({ children }: { children: ReactNode }) {
    return <li className="flex min-h-10 items-center justify-center px-3 py-2">{children}</li>
}

/** Where history stops and the live tail starts, when both are on screen. */
function LiveTailDivider() {
    return (
        <li aria-label="Live tail starts here" className="flex items-center gap-3 px-3 py-1.5">
            <span aria-hidden className="h-px flex-1 bg-[var(--es-edge-strong)]" />
            <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-brand-main-400">
                <LiveDot on />
                Live tail
            </span>
            <span aria-hidden className="h-px flex-1 bg-[var(--es-edge-strong)]" />
        </li>
    )
}

/** Green and pulsing while the tail follows; a quiet grey dot when paused. */
function LiveDot({ on }: { on: boolean }) {
    return (
        <span aria-hidden className="relative flex size-1.5 shrink-0">
            {on && <span className="absolute inline-flex size-full animate-ping rounded-full bg-success-solid opacity-60 motion-reduce:hidden" />}
            <span className={`relative inline-flex size-1.5 rounded-full ${on ? 'bg-success-solid' : 'bg-brand-main-500'}`} />
        </span>
    )
}

// ─── History ────────────────────────────────────────────────────────

const dayKey = (d: Date | null) => (d ? `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}` : '')
const dayLabel = (d: Date) => d.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })

function HistoryBody({
    off,
    status,
    error,
    rows,
    expanded,
    onToggle,
    hasMore,
    loadingOlder,
    olderError,
    onLoadOlder,
    onRetry,
    filtering,
    onClearFilter,
    retentionDays,
    atRetentionFloor,
    onWiden,
}: {
    off: boolean
    status: 'idle' | 'loading' | 'ready' | 'error'
    error: HistoryError | null
    rows: LogRow[]
    expanded: ReadonlySet<number>
    onToggle: (id: number) => void
    hasMore: boolean
    loadingOlder: boolean
    olderError: HistoryError | null
    onLoadOlder: () => void
    onRetry: () => void
    filtering: boolean
    onClearFilter: () => void
    retentionDays: number | null
    atRetentionFloor: boolean
    onWiden?: () => void
}) {
    if (off) {
        return (
            <EmptyState
                icon="heroicons:archive-box"
                title="Log history isn’t on for this instance"
                body="Only the live tail is available. When history is turned on, commands, their output and sandbox events are kept for your plan’s retention and can be searched here."
            />
        )
    }
    if (status === 'loading' || status === 'idle') return <SkeletonRows count={10} />
    if (status === 'error' && error) return <HistoryErrorState error={error} onRetry={onRetry} />
    if (rows.length === 0) {
        return filtering ? (
            <EmptyState
                icon="heroicons:funnel"
                title="No logs match this filter"
                body="Nothing in this range matches. Try a wider range, or loosen the filter."
                action={{ label: 'Clear filter', onClick: onClearFilter }}
                secondary={onWiden ? { label: 'Widen the range', onClick: onWiden } : undefined}
            />
        ) : (
            <EmptyState
                icon="heroicons:clock"
                title="Nothing logged in this range"
                body={
                    atRetentionFloor && retentionDays != null
                        ? `No commands or events in the last ${plural(retentionDays, 'day')}, which is everything this plan keeps.`
                        : 'No commands or events were recorded between these times.'
                }
                action={onWiden ? { label: 'Widen the range', onClick: onWiden } : undefined}
            />
        )
    }

    // One group per day, so each day's sticky heading pushes the last one
    // out instead of stacking on it.
    const days: { key: string; label: string; rows: LogRow[] }[] = []
    for (const row of rows) {
        const key = dayKey(row.time)
        const last = days[days.length - 1]
        if (last && last.key === key) last.rows.push(row)
        else days.push({ key, label: row.time ? dayLabel(row.time) : '', rows: [row] })
    }
    const items: ReactNode = days.map((day) => (
        <li key={`day-${day.key}`}>
            {day.label && (
                <div className="sticky top-0 z-[1] border-b border-[var(--es-edge)] bg-brand-main-900 px-3 py-1 text-[11px] font-medium text-brand-main-400">
                    {day.label}
                </div>
            )}
            <ul className="divide-y divide-[var(--es-edge)]">
                {day.rows.map((row) => (
                    <LogRowItem key={row.id} row={row} open={expanded.has(row.id)} onToggle={onToggle} />
                ))}
            </ul>
        </li>
    ))

    return (
        <ul className="divide-y divide-[var(--es-edge)]">
            {loadingOlder ? (
                <SkeletonRows count={3} bare />
            ) : olderError ? (
                <TopRow>
                    <span className="text-xs text-brand-main-400">{olderError.kind === 'busy' ? 'History is busy.' : olderError.message}</span>
                    <button type="button" onClick={onLoadOlder} className="ml-2 h-6 rounded-md px-2 text-xs text-brand-main-200 hover:bg-[var(--es-hover)]">
                        Retry
                    </button>
                </TopRow>
            ) : hasMore ? (
                <TopRow>
                    <button type="button" onClick={onLoadOlder} className={TOP_PILL}>
                        <Iconify.Icon icon="heroicons:arrow-up" className="size-3" />
                        Load older
                    </button>
                </TopRow>
            ) : (
                <TopRow>
                    <span className="text-xs text-brand-main-400">
                        {atRetentionFloor && retentionDays != null
                            ? `Start of history. This plan keeps ${plural(retentionDays, 'day')}; older logs are not available.`
                            : 'Start of the selected range.'}
                    </span>
                </TopRow>
            )}
            {items}
        </ul>
    )
}

function HistoryErrorState({ error, onRetry }: { error: HistoryError; onRetry: () => void }) {
    const copy: Record<HistoryError['kind'], { title: string; body: string; retry: boolean }> = {
        busy: { title: 'History is busy', body: 'Another history search for this organization is still running. Try again in a moment.', retry: true },
        unavailable: { title: 'History is unavailable right now', body: 'The log store did not answer. The live tail still works.', retry: true },
        forbidden: { title: 'No history for this instance', body: error.message, retry: false },
        'not-found': { title: 'Sandbox not found', body: error.message, retry: false },
        invalid: { title: 'The gateway did not accept this search', body: error.message, retry: false },
        failed: { title: 'Could not load history', body: 'Check your connection and try again.', retry: true },
    }
    const c = copy[error.kind]
    return (
        <EmptyState
            icon={error.kind === 'busy' ? 'heroicons:clock' : 'heroicons:exclamation-circle'}
            title={c.title}
            body={c.body}
            action={c.retry ? { label: 'Retry', onClick: onRetry } : undefined}
        />
    )
}

// Placeholders shaped like log rows: chevron, time, source, text, status.
const SKELETON_WIDTHS = ['w-2/3', 'w-1/2', 'w-3/4', 'w-2/5', 'w-3/5', 'w-1/3', 'w-4/5', 'w-1/2', 'w-2/3', 'w-2/5']

function SkeletonRows({ count, bare }: { count: number; bare?: boolean }) {
    const rows = Array.from({ length: count }, (_, i) => (
        <li
            key={i}
            aria-hidden
            className="grid grid-cols-[12px_minmax(0,auto)_1fr_auto] items-center gap-x-2.5 px-3 py-2 sm:grid-cols-[12px_92px_52px_1fr_auto]"
        >
            <span className="size-3 rounded-sm bg-[var(--es-control-bg)]" />
            <span className="h-3 w-[78px] rounded bg-[var(--es-control-bg)] motion-safe:animate-pulse" />
            <span className="hidden h-4 w-10 rounded bg-[var(--es-control-bg)] motion-safe:animate-pulse sm:block" />
            <span className={`h-3 rounded bg-[var(--es-control-bg)] motion-safe:animate-pulse ${SKELETON_WIDTHS[i % SKELETON_WIDTHS.length]}`} />
            <span className="h-3 w-12 rounded bg-[var(--es-control-bg)] motion-safe:animate-pulse" />
        </li>
    ))
    if (bare) return <>{rows}</>
    return (
        <ul aria-busy="true" aria-label="Loading logs" className="divide-y divide-[var(--es-edge)]">
            {rows}
        </ul>
    )
}

// ─── Row ────────────────────────────────────────────────────────────

// Rows are rebuilt from the stream on every batch, so compare what a row
// shows rather than its identity.
function sameRow(a: LogRow, b: LogRow): boolean {
    return (
        a.id === b.id &&
        a.title === b.title &&
        a.meta === b.meta &&
        a.failed === b.failed &&
        a.output.length === b.output.length &&
        a.exit?.code === b.exit?.code &&
        a.exit?.durationMs === b.exit?.durationMs &&
        a.exit?.timedOut === b.exit?.timedOut
    )
}

const LogRowItem = memo(
    function LogRowItem({
        row,
        open,
        onToggle,
    }: {
        row: LogRow
        open: boolean
        onToggle: (id: number) => void
    }) {
        const isCommand = row.kind === 'command'
        const bodyId = `log-row-${row.id}`

        return (
            <li>
                <button
                    type="button"
                    aria-expanded={open}
                    aria-controls={bodyId}
                    onClick={() => onToggle(row.id)}
                    className={`grid w-full grid-cols-[12px_minmax(0,auto)_1fr_auto] sm:grid-cols-[12px_92px_52px_1fr_auto] items-center gap-x-2.5 px-3 py-1.5 text-left hover:bg-[var(--es-hover)] focus-visible:outline-none focus-visible:bg-[var(--es-hover)] ${
                        open ? 'bg-[var(--es-press)]' : ''
                    }`}
                >
                    <Iconify.Icon
                        icon="heroicons:chevron-right-20-solid"
                        className={`size-3 text-brand-main-450 transition-transform duration-150 motion-reduce:transition-none ${open ? 'rotate-90' : ''}`}
                    />
                    <span
                        className="font-mono text-[11px] tabular-nums text-brand-main-400"
                        title={row.rawTime}
                    >
                        {formatClock(row.time)}
                    </span>
                    <span
                        className={`hidden sm:inline-block justify-self-start rounded px-1.5 py-px text-[11px] ${SOURCE_CLASS[row.source]}`}
                    >
                        {SOURCE_LABEL[row.source]}
                    </span>
                    <span
                        className={`flex min-w-0 items-center gap-2 text-[13px] ${isCommand || row.kind === 'output' ? 'font-mono text-xs' : ''} ${
                            row.failed && !isCommand
                                ? 'text-danger'
                                : row.kind === 'event'
                                  ? 'text-brand-main-200'
                                  : 'text-brand-main-50'
                        }`}
                    >
                        {/* Sandbox events read as markers in the timeline, not output. */}
                        {row.kind === 'event' && (
                            <span
                                aria-hidden
                                className={`size-1.5 shrink-0 rounded-full ${row.failed ? 'bg-danger-solid' : 'bg-info-solid'}`}
                            />
                        )}
                        <span className="truncate">
                            {row.title.split('\n', 1)[0] || (
                                <span className="text-brand-main-450">(empty)</span>
                            )}
                        </span>
                    </span>
                    <RowStatus row={row} />
                </button>

                {open && (
                    <div id={bodyId} className="pt-1.5 pb-3.5 pl-[34px] pr-3">
                        <RowDetails row={row} />
                    </div>
                )}
            </li>
        )
    },
    (prev, next) =>
        prev.open === next.open &&
        prev.onToggle === next.onToggle &&
        sameRow(prev.row, next.row),
)

function RowStatus({ row }: { row: LogRow }) {
    const cls =
        'flex items-center gap-1.5 whitespace-nowrap text-[11px] text-brand-main-400'
    if (row.exit) {
        const { code, durationMs, timedOut } = row.exit
        return (
            <span className={cls}>
                <span
                    className={`size-1.5 rounded-full ${row.failed ? 'bg-danger-solid' : 'bg-success-solid'}`}
                />
                <span className={row.failed ? 'text-danger' : ''}>
                    {timedOut ? 'timed out' : `exit ${code}`}
                </span>
                {durationMs != null && (
                    <span className="hidden sm:inline">
                        · {formatDuration(durationMs)}
                    </span>
                )}
            </span>
        )
    }
    if (row.kind === 'command') {
        const n = row.output.length
        return (
            <span className={cls}>
                {row.failed && (
                    <span className="size-1.5 rounded-full bg-danger-solid" />
                )}
                {n === 0 ? 'no output' : `${n} ${n === 1 ? 'line' : 'lines'}`}
            </span>
        )
    }
    if (row.meta) {
        return <span className={`${cls} hidden sm:flex`}>{row.meta}</span>
    }
    return <span />
}

function RowDetails({ row }: { row: LogRow }) {
    const output = row.output.map((o) => o.text).join('\n')
    const multilineTitle = row.title.includes('\n')
    const showOutput = row.output.length > 0 || multilineTitle

    return (
        <div className="space-y-3">
            {showOutput && (
                <pre className="max-h-96 overflow-auto rounded-md bg-[var(--es-control-bg)] px-3 py-2 font-mono text-xs leading-relaxed text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge)] whitespace-pre-wrap break-words">
                    {multilineTitle && row.output.length === 0
                        ? row.title
                        : row.output.map((o, i) => (
                              // stderr: red and ruled, so it reads without colour too.
                              <div
                                  key={i}
                                  className={
                                      o.stream === 'stderr'
                                          ? '-ml-2 border-l-2 border-danger-border pl-1.5 text-danger'
                                          : o.stream === 'system'
                                            ? 'text-brand-main-400'
                                            : undefined
                                  }
                              >
                                  {o.text || ' '}
                              </div>
                          ))}
                </pre>
            )}
            {row.output.some((o) => o.stream === 'stderr') && (
                <p className="flex items-center gap-1.5 text-[11px] text-brand-main-400">
                    <span aria-hidden className="h-3 w-0.5 rounded-full bg-danger-solid" />
                    Ruled lines are stderr
                </p>
            )}

            <dl className="grid grid-cols-[96px_1fr] gap-x-3 gap-y-1 text-xs">
                {row.kind === 'command' && (
                    <>
                        <dt className="text-brand-main-400">Command</dt>
                        <dd className="font-mono text-brand-main-50 break-all">
                            {row.title}
                        </dd>
                    </>
                )}
                {row.exit && (
                    <>
                        <dt className="text-brand-main-400">Exit code</dt>
                        <dd
                            className={`font-mono ${row.failed ? 'text-danger' : 'text-brand-main-50'}`}
                        >
                            {row.exit.code}
                            {row.exit.timedOut && ' (timed out)'}
                        </dd>
                        {row.exit.durationMs != null && (
                            <>
                                <dt className="text-brand-main-400">
                                    Duration
                                </dt>
                                <dd className="font-mono text-brand-main-50">
                                    {formatDuration(row.exit.durationMs)}
                                </dd>
                            </>
                        )}
                    </>
                )}
                {row.cwd && (
                    <>
                        <dt className="text-brand-main-400">Ran in</dt>
                        <dd className="font-mono text-brand-main-50">
                            {row.cwd}
                        </dd>
                    </>
                )}
                {row.kind === 'event' && row.meta && (
                    <>
                        <dt className="text-brand-main-400">Details</dt>
                        <dd className="text-brand-main-50">{row.meta}</dd>
                    </>
                )}
                <dt className="text-brand-main-400">Time</dt>
                <dd className="font-mono text-brand-main-50">
                    {row.rawTime || 'unknown'}
                    {row.time && (
                        <span className="ml-2 font-sans text-brand-main-400">
                            {formatRelativeTime(row.time)}
                        </span>
                    )}
                </dd>
                <dt className="text-brand-main-400">Source</dt>
                <dd className="text-brand-main-50">{sourceDescription(row)}</dd>
            </dl>

            <div className="flex flex-wrap gap-1.5">
                {row.kind === 'command' ? (
                    <>
                        <CopyText label="Copy command" text={row.title} />
                        {output && (
                            <CopyText label="Copy output" text={output} />
                        )}
                    </>
                ) : (
                    <CopyText label="Copy line" text={row.title} />
                )}
            </div>
        </div>
    )
}

function sourceDescription(row: LogRow): string {
    if (row.source === 'api')
        return 'Exec API (an agent tool call or SDK request)'
    if (row.source === 'system') return 'Sandbox lifecycle'
    return 'Interactive shell'
}

function CopyText({ label, text }: { label: string; text: string }) {
    const [copied, setCopied] = useState(false)
    useEffect(() => {
        if (!copied) return
        const t = setTimeout(() => setCopied(false), 1500)
        return () => clearTimeout(t)
    }, [copied])
    return (
        <button
            type="button"
            onClick={() => {
                void navigator.clipboard
                    ?.writeText(text)
                    .then(() => setCopied(true))
            }}
            className="flex h-6 items-center gap-1 rounded-md px-2 text-[11px] text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] hover:bg-[var(--es-hover)] hover:text-brand-main-100"
        >
            <Iconify.Icon
                icon={
                    copied ? 'heroicons:check' : 'heroicons:clipboard-document'
                }
                className="size-3"
            />
            {copied ? 'Copied' : label}
        </button>
    )
}

// ─── Empty state ────────────────────────────────────────────────────

type EmptyAction = { label: string; onClick: () => void }

function EmptyState({
    icon,
    title,
    body,
    action,
    secondary,
}: {
    icon: string
    title: string
    body: string
    action?: EmptyAction
    secondary?: EmptyAction
}) {
    return (
        <div className="flex h-full flex-col items-center justify-center px-6 pb-16 pt-12">
            <div className="mb-4 rounded-xl bg-[var(--es-control-bg)] p-3 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
                <Iconify.Icon icon={icon} className="size-6 text-brand-main-400" />
            </div>
            <h3 className="mb-1.5 text-center text-sm font-medium text-brand-main-50">{title}</h3>
            <p className="max-w-md text-center text-xs leading-relaxed text-brand-main-400">{body}</p>
            {(action || secondary) && (
                <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
                    {action && (
                        <button
                            type="button"
                            onClick={action.onClick}
                            className="h-7 rounded-md bg-[var(--es-control-bg)] px-2.5 text-xs text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] hover:bg-[var(--es-hover)]"
                        >
                            {action.label}
                        </button>
                    )}
                    {secondary && (
                        <button
                            type="button"
                            onClick={secondary.onClick}
                            className="h-7 rounded-md px-2.5 text-xs text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-100"
                        >
                            {secondary.label}
                        </button>
                    )}
                </div>
            )}
        </div>
    )
}
