import { useState, useRef, useEffect, useCallback, useMemo, memo } from 'react'
import { useSandboxLogs } from '@/hooks/deployments/use-sandbox'
import { useActiveInstance, useSandboxContext, SandboxSessionPicker } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { Iconify } from '@everstack/ui/icons'
import { formatRelativeTime } from '@everstack/utils/functions/datetime'
import {
    buildLogRows,
    filterRows,
    formatClock,
    formatDuration,
    parseLogLines,
    type LogRow,
    type RowFilter,
} from './log-rows'

const FILTERS: { value: RowFilter; label: string }[] = [
    { value: 'all', label: 'All' },
    { value: 'commands', label: 'Commands' },
    { value: 'errors', label: 'Errors' },
    { value: 'system', label: 'System' },
]

// Rows rendered at once. A busy sandbox can log tens of thousands of lines;
// the latest rows are what a live tail is for, and earlier ones are a click
// away.
const RENDER_LIMIT = 1000

const SOURCE_LABEL: Record<LogRow['source'], string> = {
    system: 'System',
    shell: 'Shell',
    api: 'API',
}

const SOURCE_CLASS: Record<LogRow['source'], string> = {
    system: 'bg-info-surface text-info',
    shell: 'bg-neutral-surface text-brand-main-300',
    api: 'bg-warning-surface text-warning',
}

export function LogsTab() {
    const [filter, setFilter] = useState<RowFilter>('all')
    const [query, setQuery] = useState('')
    const [expanded, setExpanded] = useState<ReadonlySet<number>>(
        () => new Set(),
    )
    const [autoScroll, setAutoScroll] = useState(true)
    const [showAll, setShowAll] = useState(false)
    const logsEndRef = useRef<HTMLDivElement>(null)
    const containerRef = useRef<HTMLDivElement>(null)

    const { activeSessionId: pinnedSessionId } = useSandboxContext()
    const { instance, loading } = useActiveInstance()
    // A stopped sandbox keeps its session id; only stream while it runs.
    const running = !!instance && isSandboxRunning(instance)
    const activeSessionId = running ? pinnedSessionId : undefined
    const { logs, isStreaming, startStreaming, stopStreaming, clearLogs } =
        useSandboxLogs(activeSessionId)

    const rows = useMemo(() => buildLogRows(parseLogLines(logs)), [logs])
    const visibleRows = useMemo(
        () => filterRows(rows, filter, query),
        [rows, filter, query],
    )
    const errorCount = useMemo(
        () => rows.filter((r) => r.failed).length,
        [rows],
    )
    const hiddenCount = showAll
        ? 0
        : Math.max(0, visibleRows.length - RENDER_LIMIT)
    const renderedRows =
        hiddenCount > 0 ? visibleRows.slice(hiddenCount) : visibleRows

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
    }, [clearLogs])

    // Follow the tail while the user is at the bottom. Keyed on the last
    // row's id and output length so output folding into an open command row
    // also scrolls.
    const last = visibleRows[visibleRows.length - 1]
    const tailKey = last
        ? `${last.id}:${last.output.length}:${visibleRows.length}`
        : ''
    useEffect(() => {
        if (autoScroll && logsEndRef.current) {
            logsEndRef.current.scrollIntoView({ block: 'end' })
        }
    }, [tailKey, autoScroll])

    const handleScroll = useCallback(() => {
        if (!containerRef.current) return
        const { scrollTop, scrollHeight, clientHeight } = containerRef.current
        setAutoScroll(scrollHeight - scrollTop - clientHeight < 50)
    }, [])

    return (
        <div className="relative flex flex-col h-full min-h-0">
            {/* Controls */}
            <div className="flex flex-wrap items-center gap-2 px-4 py-2 border-b border-brand-main-600">
                <SandboxSessionPicker />

                <div
                    role="radiogroup"
                    aria-label="Show"
                    className="flex items-center gap-1 sm:ml-2"
                >
                    {FILTERS.map((f) => (
                        <button
                            key={f.value}
                            role="radio"
                            aria-checked={filter === f.value}
                            onClick={() => setFilter(f.value)}
                            className={`h-7 rounded-md px-2.5 text-xs transition-colors ${
                                filter === f.value
                                    ? 'bg-brand-main-700 text-brand-main-50'
                                    : 'text-brand-main-400 hover:bg-brand-main-800 hover:text-brand-main-200'
                            }`}
                        >
                            {f.label}
                            {f.value === 'errors' && errorCount > 0 && (
                                <span className="ml-1.5 tabular-nums text-danger">
                                    {errorCount}
                                </span>
                            )}
                        </button>
                    ))}
                </div>

                <div className="relative flex-1 min-w-[140px] max-w-xs">
                    <Iconify.Icon
                        icon="heroicons:magnifying-glass"
                        className="pointer-events-none absolute left-2 top-1/2 size-3.5 -translate-y-1/2 text-brand-main-450"
                    />
                    <input
                        type="search"
                        placeholder="Search commands and output"
                        value={query}
                        onChange={(e) => setQuery(e.target.value)}
                        className="h-7 w-full rounded-md border border-brand-main-600 bg-brand-main-900 pl-7 pr-2 text-xs text-brand-main-50 placeholder:text-brand-main-450 focus:outline-none focus:border-brand-main-500"
                    />
                </div>

                <div className="flex-1" />

                {isStreaming ? (
                    <button
                        onClick={stopStreaming}
                        className="flex h-7 items-center gap-1.5 rounded-md px-2 text-xs text-brand-main-300 hover:bg-brand-main-800"
                        title="Stop following new logs"
                    >
                        <span className="relative flex size-2">
                            <span className="absolute inline-flex size-full animate-ping rounded-full bg-success-solid opacity-60 motion-reduce:hidden" />
                            <span className="relative inline-flex size-2 rounded-full bg-success-solid" />
                        </span>
                        Live
                    </button>
                ) : (
                    <button
                        onClick={startStreaming}
                        disabled={!activeSessionId}
                        className="flex h-7 items-center gap-1.5 rounded-md px-2 text-xs text-brand-main-300 hover:bg-brand-main-800 disabled:opacity-50"
                    >
                        <Iconify.Icon
                            icon="heroicons:play-solid"
                            className="size-3"
                        />
                        Stream
                    </button>
                )}

                <button
                    onClick={handleClear}
                    className="h-7 rounded-md px-2 text-xs text-brand-main-400 hover:bg-brand-main-800 hover:text-brand-main-200"
                >
                    Clear
                </button>
            </div>

            {/* Rows */}
            <div
                ref={containerRef}
                onScroll={handleScroll}
                className="flex-1 min-h-0 overflow-y-auto bg-brand-main-900"
            >
                {rows.length === 0 ? (
                    loading ? null : (
                        <EmptyState
                            hasSession={!!activeSessionId}
                            found={!!instance}
                            isStreaming={isStreaming}
                        />
                    )
                ) : visibleRows.length === 0 ? (
                    <div className="px-4 py-10 text-center text-sm text-brand-main-400">
                        No rows match.{' '}
                        <button
                            onClick={() => {
                                setFilter('all')
                                setQuery('')
                            }}
                            className="text-brand-main-200 underline underline-offset-2"
                        >
                            Show everything
                        </button>
                    </div>
                ) : (
                    <ul className="divide-y divide-brand-main-700">
                        {hiddenCount > 0 && (
                            <li className="px-3 py-2 text-center">
                                <button
                                    onClick={() => setShowAll(true)}
                                    className="text-xs text-brand-main-400 hover:text-brand-main-200"
                                >
                                    Show {hiddenCount.toLocaleString()} earlier{' '}
                                    {hiddenCount === 1 ? 'row' : 'rows'}
                                </button>
                            </li>
                        )}
                        {renderedRows.map((row) => (
                            <LogRowItem
                                key={row.id}
                                row={row}
                                open={expanded.has(row.id)}
                                onToggle={toggle}
                            />
                        ))}
                    </ul>
                )}
                <div ref={logsEndRef} />
            </div>

            {!autoScroll && visibleRows.length > 0 && (
                <button
                    onClick={() => {
                        setAutoScroll(true)
                        logsEndRef.current?.scrollIntoView({
                            behavior: 'smooth',
                            block: 'end',
                        })
                    }}
                    className="absolute bottom-4 right-4 flex items-center gap-1 rounded-full border border-brand-main-600 bg-brand-main-800 px-3 py-1 text-xs text-brand-main-100 shadow-lg hover:bg-brand-main-700"
                >
                    <Iconify.Icon
                        icon="heroicons:arrow-down"
                        className="size-3"
                    />
                    Jump to latest
                </button>
            )}
        </div>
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
                    className={`grid w-full grid-cols-[12px_minmax(0,auto)_1fr_auto] sm:grid-cols-[12px_92px_52px_1fr_auto] items-center gap-x-2.5 px-3 py-1.5 text-left hover:bg-brand-main-800 focus-visible:outline-none focus-visible:bg-brand-main-800 ${
                        open ? 'bg-brand-main-800/60' : ''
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
                        className={`truncate text-[13px] ${isCommand || row.kind === 'output' ? 'font-mono text-xs' : ''} ${
                            row.failed && !isCommand
                                ? 'text-danger'
                                : 'text-brand-main-50'
                        }`}
                    >
                        {row.title.split('\n', 1)[0] || (
                            <span className="text-brand-main-450">(empty)</span>
                        )}
                    </span>
                    <RowStatus row={row} />
                </button>

                {open && (
                    <div id={bodyId} className="pb-3 pl-[34px] pr-3">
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
                <pre className="max-h-96 overflow-auto rounded-md border border-brand-main-700 bg-brand-main-950 px-3 py-2 font-mono text-xs leading-relaxed text-brand-main-100 whitespace-pre-wrap break-words">
                    {multilineTitle && row.output.length === 0
                        ? row.title
                        : row.output.map((o, i) => (
                              <div
                                  key={i}
                                  className={
                                      o.stream === 'stderr'
                                          ? 'text-danger'
                                          : undefined
                                  }
                              >
                                  {o.text || ' '}
                              </div>
                          ))}
                </pre>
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
            className="flex h-6 items-center gap-1 rounded-md border border-brand-main-600 px-2 text-[11px] text-brand-main-300 hover:bg-brand-main-800 hover:text-brand-main-100"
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

function EmptyState({
    hasSession,
    found,
    isStreaming,
}: {
    hasSession: boolean
    found: boolean
    isStreaming: boolean
}) {
    if (!hasSession) {
        return (
            <p className="p-4 text-sm text-brand-main-400">
                {found ? 'Start the sandbox to see its logs.' : 'Sandbox not found.'}
            </p>
        )
    }
    return (
        <div className="flex flex-col items-center justify-center h-full px-6 pb-16 pt-12">
            <div className="mb-4 rounded-xl border border-brand-main-600 bg-brand-main-800 p-3">
                <Iconify.Icon
                    icon="heroicons:document-text"
                    className="size-6 text-brand-main-400"
                />
            </div>
            <h3 className="mb-1.5 text-sm font-medium text-brand-main-50">
                {isStreaming ? 'Waiting for activity' : 'Not streaming'}
            </h3>
            <p className="max-w-md text-center text-xs leading-relaxed text-brand-main-400">
                {isStreaming
                      ? 'Commands run in the Shell tab or through the Exec API show up here, one row each, with their output.'
                      : 'Click Stream to follow this sandbox’s logs.'}
            </p>
        </div>
    )
}
