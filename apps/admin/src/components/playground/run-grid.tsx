import { isSpanError } from '@/utils/span-status'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, Textarea } from '@everstack/ui/components'
import { SkelBlock, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import {
  Activity,
  ChevronLeft,
  ChevronRight,
  Clock3,
  Database,
  FileText,
  LayoutPanelTop,
  ListTree,
  MessageSquare,
  Play,
  Plus,
  Square,
  ThumbsDown,
  ThumbsUp,
  Trash2,
  X,
  CircleCheck,
  GitCompare,
} from 'lucide-react'
import { useDatasets, useDatasetItems } from '@/hooks/evaluations/use-datasets'
import {
    usePlaygroundStore,
    type GridRow,
    type PlaygroundVariant,
} from '@/stores/playground-store'
import {
    cellKey,
    useAnyGridRunning,
    useCellState,
    usePlaygroundMetadata,
    usePlaygroundRunStore,
    type CellState,
} from '@/stores/playground-run-store'
import { getTraceByID } from '@/server/traces'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { formatDuration as formatTraceDuration } from '@/utils/trace-formatters'
import { categoryTimelineColors, categoryLabels } from '@/utils/span-display-helpers'
import type { SpanCategory } from '@/utils/traces-common'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { timelineStatusColors, type ChartMode, type TimelineColor } from '@/components/traces/trace-viz'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import { QUIET_BUTTON, QUIET_ICON_BUTTON, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import { ScorerPicker } from './scorer-picker'

const {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} = ui

type ResultView = 'summary' | 'grid' | 'failures' | 'diff'
type RowDrawerLayout = 'trace' | 'timeline'

type RunGridProps = {
    focus?: 'dataset' | 'compare'
}

const IDLE_CELL_VIEW: CellState = { status: 'idle', text: '' }

/** An inline link: quiet text with a hairline underline, as on the other console pages. */
const LINK =
    'text-brand-main-200 underline decoration-[var(--es-edge-strong)] underline-offset-4 transition-colors hover:text-brand-main-50'

/** A table's header row and its sticky head, on the frame's own surface. */
const THEAD = 'sticky top-0 z-10 bg-[var(--es-raised-bg)]'
const HEAD_ROW = 'border-b border-[var(--es-edge)] text-left text-xs text-brand-main-400'
const BODY_ROW = 'border-b border-[var(--es-edge)]'

/** The caret after text that is still streaming in: still, in the ink's quiet tier. */
const CARET = 'ml-0.5 inline-block h-3.5 w-1.5 bg-brand-main-300 align-text-bottom'

const ROW_LAYOUTS: Array<{ id: RowDrawerLayout; label: string; icon: typeof ListTree }> = [
    { id: 'trace', label: 'Trace layout', icon: ListTree },
    { id: 'timeline', label: 'Timeline layout', icon: LayoutPanelTop },
]

/** Best-effort human-readable text for a dataset item's Struct field. */
function structToText(v: unknown): string {
    if (v === null || v === undefined) return ''
    if (typeof v === 'string') return v
    if (typeof v === 'number' || typeof v === 'boolean') return String(v)
    if (typeof v === 'object') {
        const obj = v as Record<string, unknown>
        for (const key of ['input', 'value', 'text', 'output', 'expected', 'expected_output']) {
            if (key in obj) return structToText(obj[key])
        }
        const keys = Object.keys(obj)
        if (keys.length === 1) return structToText(obj[keys[0]])
        return JSON.stringify(obj)
    }
    return String(v)
}

function taskLabel(index: number) {
    return String.fromCharCode(65 + index)
}

function scoreEntries(scores: CellState['scores']) {
    if (!scores) return []
    return Object.entries(scores).filter(
        ([key]) => !key.endsWith('_reason') && !key.endsWith('_error'),
    )
}

function scoreFailed(value: unknown) {
    return value === false || value === 0 || value === '0'
}

function scorePassed(value: unknown) {
    return value === true || value === 1 || value === '1'
}

function isFailure(cell: CellState) {
    if (cell.status === 'error') return true
    return scoreEntries(cell.scores).some(([, value]) => scoreFailed(value))
}

function formatDuration(ms?: number) {
    if (ms === undefined) return 'Pending'
    if (ms < 1000) return `${ms} ms`
    return `${(ms / 1000).toFixed(2)} s`
}

export function RunGrid({ focus = 'dataset' }: RunGridProps = {}) {
    const rows = usePlaygroundStore((s) => s.rows)
    const variants = usePlaygroundStore((s) => s.variants)
    const addRow = usePlaygroundStore((s) => s.addRow)

    const cells = usePlaygroundRunStore((s) => s.cells)
    const runGrid = usePlaygroundRunStore((s) => s.runGrid)
    const stopGrid = usePlaygroundRunStore((s) => s.stopGrid)
    const clearGrid = usePlaygroundRunStore((s) => s.clearGrid)
    const metadata = usePlaygroundMetadata()
    const anyRunning = useAnyGridRunning()

    const [view, setView] = useState<ResultView>(focus === 'compare' ? 'diff' : 'summary')
    const [selectedRowId, setSelectedRowId] = useState<string | null>(null)
    const [rowLayout, setRowLayout] = useState<RowDrawerLayout>('trace')
    useEffect(() => {
        setView(focus === 'compare' ? 'diff' : 'summary')
    }, [focus])

    useEffect(() => {
        if (selectedRowId && !rows.some((row) => row.id === selectedRowId)) {
            setSelectedRowId(null)
        }
    }, [rows, selectedRowId])

    const runnableVariants = variants.filter((variant) => variant.model.trim())
    const canRun = rows.length > 0 && runnableVariants.length > 0 && !anyRunning

    const entries = useMemo(
        () =>
            rows.flatMap((row, rowIndex) =>
                variants.map((variant, variantIndex) => ({
                    row,
                    rowIndex,
                    variant,
                    variantIndex,
                    cell: cells[cellKey(row.id, variant.id)] ?? IDLE_CELL_VIEW,
                })),
            ),
        [cells, rows, variants],
    )

    const activeEntries = entries.filter((entry) => entry.variant.model.trim())
    const doneEntries = activeEntries.filter((entry) => entry.cell.status === 'done')
    const failureEntries = activeEntries.filter((entry) => isFailure(entry.cell))
    const inFlightEntries = activeEntries.filter((entry) =>
        ['queued', 'running', 'scoring'].includes(entry.cell.status),
    )
    const latencyEntries = doneEntries.filter((entry) => entry.cell.durationMs !== undefined)
    const avgLatency =
        latencyEntries.length === 0
            ? undefined
            : Math.round(
                  latencyEntries.reduce((sum, entry) => sum + (entry.cell.durationMs ?? 0), 0) /
                      latencyEntries.length,
              )
    const selectedRowIndex = selectedRowId
        ? rows.findIndex((row) => row.id === selectedRowId)
        : -1
    const selectedRow = selectedRowIndex >= 0 ? rows[selectedRowIndex] : undefined
    const views: PageView<ResultView>[] = [
        { key: 'summary', label: 'Summary' },
        { key: 'grid', label: 'Grid' },
        {
            key: 'failures',
            label: 'Failures',
            count: failureEntries.length,
            countTone: failureEntries.length > 0 ? 'alert' : 'muted',
        },
        { key: 'diff', label: 'Diff' },
    ]

    return (
        <section className="relative flex h-full min-h-0 flex-col overflow-hidden">
            <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-2 border-b border-[var(--es-edge)] px-4 py-1.5">
                <PageViews<ResultView> label="Results" value={view} onChange={setView} tabs={views} />
                <span className="ml-auto" />
                <DatasetMenu />
                <ScorerPicker />
                <span className="px-1 text-xs tabular-nums text-brand-main-400">
                    {rows.length} {rows.length === 1 ? 'row' : 'rows'}
                </span>
                <button type="button" onClick={addRow} className={QUIET_BUTTON}>
                    <Plus aria-hidden />
                    Add row
                </button>
                {rows.length > 0 && (
                    <button type="button" onClick={clearGrid} className={QUIET_BUTTON} title="Clear all cell results">
                        <Trash2 aria-hidden />
                        Clear
                    </button>
                )}
                {anyRunning ? (
                    <Button variant="destructive" className="h-7" onClick={stopGrid}>
                        <Square aria-hidden />
                        Stop
                    </Button>
                ) : (
                    <Button variant="outline" className="h-7" onClick={() => void runGrid(metadata)} disabled={!canRun}>
                        <Play aria-hidden />
                        Run dataset
                    </Button>
                )}
            </div>

            {rows.length === 0 ? (
                <EmptyDataset onAddRow={addRow} />
            ) : view === 'summary' ? (
                <SummaryView
                    rows={rows}
                    variants={variants}
                    activeEntries={activeEntries}
                    doneCount={doneEntries.length}
                    failureEntries={failureEntries}
                    inFlightCount={inFlightEntries.length}
                    avgLatency={avgLatency}
                    onOpenRow={setSelectedRowId}
                />
            ) : view === 'grid' ? (
                <GridView rows={rows} variants={variants} onOpenRow={setSelectedRowId} />
            ) : view === 'failures' ? (
                <FailuresView failureEntries={failureEntries} onOpenRow={setSelectedRowId} />
            ) : (
                <DiffView rows={rows} variants={variants} cells={cells} onOpenRow={setSelectedRowId} />
            )}

            {selectedRow && (
                <RowDetailDrawer
                    row={selectedRow}
                    rowIndex={selectedRowIndex}
                    rowCount={rows.length}
                    variants={variants}
                    cells={cells}
                    layout={rowLayout}
                    onLayoutChange={setRowLayout}
                    onClose={() => setSelectedRowId(null)}
                    onPrevious={() => {
                        const previous = rows[Math.max(0, selectedRowIndex - 1)]
                        if (previous) setSelectedRowId(previous.id)
                    }}
                    onNext={() => {
                        const next = rows[Math.min(rows.length - 1, selectedRowIndex + 1)]
                        if (next) setSelectedRowId(next.id)
                    }}
                />
            )}
        </section>
    )
}

function DatasetMenu() {
    const datasetName = usePlaygroundStore((s) => s.datasetName)
    const loadDataset = usePlaygroundStore((s) => s.loadDataset)
    const clearDataset = usePlaygroundStore((s) => s.clearDataset)
    const clearGrid = usePlaygroundRunStore((s) => s.clearGrid)

    const { data: datasets } = useDatasets()
    const [pendingId, setPendingId] = useState<string | null>(null)
    const { data: items } = useDatasetItems(pendingId ?? '')
    const loadedRef = useRef<string | null>(null)

    useEffect(() => {
        if (!pendingId || !items) return
        if (loadedRef.current === pendingId) return
        loadedRef.current = pendingId
        const dataset = datasets?.find((candidate) => candidate.id === pendingId)
        loadDataset({
            id: pendingId,
            name: dataset?.name ?? 'Dataset',
            rows: items.map((item) => ({
                datasetItemId: item.id,
                input: structToText(item.input),
                expected: item.expectedOutput ? structToText(item.expectedOutput) : undefined,
                metadata: item.metadata ? JSON.stringify(item.metadata, null, 2) : undefined,
                sourceTraceId: item.sourceTraceId,
                sourceObservationId: item.sourceObservationId,
            })),
        })
        setPendingId(null)
    }, [datasets, items, loadDataset, pendingId])

    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button type="button" className={cn(QUIET_BUTTON, 'max-w-56')}>
                    <Database aria-hidden />
                    <span className="truncate" {...replayMask}>
                        {datasetName ?? 'Attach dataset'}
                    </span>
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" sideOffset={6} className="w-60">
                {(datasets ?? []).length === 0 ? (
                    <ListEmpty compact icon={Database} title="No datasets">
                      Create a dataset to attach examples here.
                    </ListEmpty>
                ) : (
                    <div {...replayMask}>
                        {(datasets ?? []).map((dataset) => (
                            <DropdownMenuItem
                                key={dataset.id}
                                className="text-[13px]"
                                onSelect={() => setPendingId(dataset.id)}
                            >
                                <span className="truncate">{dataset.name}</span>
                            </DropdownMenuItem>
                        ))}
                    </div>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuItem
                    className="gap-2 text-[13px]"
                    onSelect={() => {
                        clearDataset()
                        clearGrid()
                    }}
                >
                    <X className="size-3.5 text-brand-main-400" aria-hidden /> Clear dataset
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    )
}

function EmptyDataset({ onAddRow }: { onAddRow: () => void }) {
    return (
        <ListEmpty
            icon={Database}
            title="No dataset rows yet"
            action={
                <Button variant="outline" onClick={onAddRow}>
                    Add row
                </Button>
            }
        >
            Attach a dataset or add a row to evaluate tasks across inputs.
        </ListEmpty>
    )
}

function SummaryView({
    rows,
    variants,
    activeEntries,
    doneCount,
    failureEntries,
    inFlightCount,
    avgLatency,
    onOpenRow,
}: {
    rows: GridRow[]
    variants: PlaygroundVariant[]
    activeEntries: Array<{
        row: GridRow
        rowIndex: number
        variant: PlaygroundVariant
        variantIndex: number
        cell: CellState
    }>
    doneCount: number
    failureEntries: Array<{
        row: GridRow
        rowIndex: number
        variant: PlaygroundVariant
        variantIndex: number
        cell: CellState
    }>
    inFlightCount: number
    avgLatency?: number
    onOpenRow: (rowId: string) => void
}) {
    const total = activeEntries.length
    const passCount = activeEntries.filter((entry) => {
        const scoreCount = scoreEntries(entry.cell.scores).length
        return entry.cell.status === 'done' && scoreCount > 0 && !isFailure(entry.cell)
    }).length

    return (
        <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)_320px] overflow-hidden">
            <div className="min-w-0 overflow-auto">
                <div className="grid grid-cols-4 border-b border-[var(--es-edge)]">
                    <MetricCell label="Completed" value={`${doneCount}/${total || 0}`} />
                    <MetricCell label="Running" value={String(inFlightCount)} />
                    <MetricCell label="Passes" value={String(passCount)} />
                    <MetricCell label="Avg latency" value={formatDuration(avgLatency)} />
                </div>
                <table className="w-full border-collapse text-sm">
                    <thead className={THEAD}>
                        <tr className={HEAD_ROW}>
                            <th className="px-4 py-2 font-normal">Task</th>
                            <th className="px-4 py-2 font-normal">Status</th>
                            <th className="px-4 py-2 font-normal">Pass rate</th>
                            <th className="px-4 py-2 font-normal">Latency</th>
                            <th className="px-4 py-2 font-normal">Trace coverage</th>
                        </tr>
                    </thead>
                    <tbody>
                        {variants.map((variant, index) => {
                            const taskEntries = rows.map((row) => {
                                const entry = activeEntries.find(
                                    (candidate) =>
                                        candidate.row.id === row.id &&
                                        candidate.variant.id === variant.id,
                                )
                                return entry?.cell ?? IDLE_CELL_VIEW
                            })
                            const done = taskEntries.filter((cell) => cell.status === 'done')
                            const failed = taskEntries.filter(isFailure)
                            const scored = done.filter((cell) => scoreEntries(cell.scores).length > 0)
                            const passed = scored.filter((cell) => !isFailure(cell))
                            const latencyCells = done.filter((cell) => cell.durationMs !== undefined)
                            const latency =
                                latencyCells.length === 0
                                    ? undefined
                                    : Math.round(
                                          latencyCells.reduce(
                                              (sum, cell) => sum + (cell.durationMs ?? 0),
                                              0,
                                          ) / latencyCells.length,
                                      )
                            const traced = taskEntries.filter((cell) => cell.traceId)

                            return (
                                <tr key={variant.id} className={BODY_ROW}>
                                    <td className="px-4 py-3">
                                        <div className="flex items-center gap-2">
                                            <span className="font-mono text-xs text-brand-main-400">
                                                {taskLabel(index)}
                                            </span>
                                            <div className="min-w-0">
                                                <div className="truncate text-[13px] text-brand-main-50">
                                                    {variant.model || variant.type}
                                                </div>
                                                <div className="truncate text-xs text-brand-main-400">
                                                    {variant.type === 'prompt' ? 'Prompt task' : variant.type}
                                                </div>
                                            </div>
                                        </div>
                                    </td>
                                    <td className="px-4 py-3 text-xs tabular-nums text-brand-main-200">
                                        {done.length}/{rows.length} done
                                        {failed.length > 0 && (
                                            <span className="ml-2 text-danger">{failed.length} fail</span>
                                        )}
                                    </td>
                                    <td className="px-4 py-3 text-xs tabular-nums text-brand-main-200">
                                        {scored.length
                                            ? `${Math.round((passed.length / scored.length) * 100)}%`
                                            : 'No scores'}
                                    </td>
                                    <td className="px-4 py-3 text-xs tabular-nums text-brand-main-200">
                                        {formatDuration(latency)}
                                    </td>
                                    <td className="px-4 py-3 text-xs tabular-nums text-brand-main-200">
                                        {traced.length}/{rows.length}
                                    </td>
                                </tr>
                            )
                        })}
                    </tbody>
                </table>
            </div>

            <aside className="min-h-0 overflow-auto border-l border-[var(--es-edge)]">
                <h3 className="border-b border-[var(--es-edge)] px-4 py-2 text-xs font-medium text-brand-main-300">
                    Failure stream
                </h3>
                {failureEntries.length === 0 ? (
                    <ListEmpty compact icon={CircleCheck} title="No failures">
                      There are no failing cells in this run.
                    </ListEmpty>
                ) : (
                    <div className="divide-y divide-[var(--es-edge)]">
                        {failureEntries.slice(0, 12).map((entry) => (
                            <FailureItem
                                key={`${entry.row.id}:${entry.variant.id}`}
                                entry={entry}
                                onOpenRow={onOpenRow}
                            />
                        ))}
                    </div>
                )}
            </aside>
        </div>
    )
}

function MetricCell({ label, value }: { label: string; value: string }) {
    return (
        <div className="border-r border-[var(--es-edge)] px-4 py-3 last:border-r-0">
            <div className="text-xs text-brand-main-400">{label}</div>
            <div className="mt-1 text-lg font-medium tabular-nums text-brand-main-50">{value}</div>
        </div>
    )
}

function GridView({
    rows,
    variants,
    onOpenRow,
}: {
    rows: GridRow[]
    variants: PlaygroundVariant[]
    onOpenRow: (rowId: string) => void
}) {
    const removeRow = usePlaygroundStore((s) => s.removeRow)
    const setRowInput = usePlaygroundStore((s) => s.setRowInput)

    return (
        <div className="min-h-0 flex-1 overflow-auto">
            <table className="w-full min-w-[760px] border-collapse text-sm">
                <thead className={THEAD}>
                    <tr className={HEAD_ROW}>
                        <th className="w-[300px] px-4 py-2 font-normal">Input</th>
                        {variants.map((variant, index) => (
                            <th
                                key={variant.id}
                                className="min-w-[240px] border-l border-[var(--es-edge)] px-4 py-2 font-normal"
                            >
                                <span className="font-mono">{taskLabel(index)}</span>
                                <span className="ml-2 text-brand-main-200">{variant.model || variant.type}</span>
                            </th>
                        ))}
                    </tr>
                </thead>
                <tbody>
                    {rows.map((row, rowIndex) => (
                        <tr
                            key={row.id}
                            onClick={() => onOpenRow(row.id)}
                            className={cn(BODY_ROW, 'group cursor-pointer align-top transition-colors hover:bg-[var(--es-hover)]')}
                        >
                            <td className="w-[300px] px-4 py-3">
                                <div className="flex items-start gap-2">
                                    <span className="pt-0.5 font-mono text-xs tabular-nums text-brand-main-450">
                                        {rowIndex + 1}
                                    </span>
                                    <textarea
                                        value={row.input}
                                        onChange={(event) => setRowInput(row.id, event.target.value)}
                                        onClick={(event) => event.stopPropagation()}
                                        rows={2}
                                        placeholder="Row input"
                                        className="min-h-10 flex-1 resize-y bg-transparent text-xs leading-relaxed text-brand-main-100 outline-none placeholder:text-brand-main-450"
                                    />
                                    <button
                                        type="button"
                                        onClick={(event) => {
                                            event.stopPropagation()
                                            removeRow(row.id)
                                        }}
                                        className={cn(
                                            QUIET_ICON_BUTTON,
                                            'size-6 opacity-0 group-hover:opacity-100 focus-visible:opacity-100',
                                        )}
                                        aria-label="Remove row"
                                    >
                                        <X className="size-3.5" />
                                    </button>
                                </div>
                            </td>
                            {variants.map((variant) => (
                                <td
                                    key={variant.id}
                                    className="min-w-[240px] border-l border-[var(--es-edge)] px-4 py-3"
                                >
                                    <CellView rowId={row.id} variant={variant} />
                                </td>
                            ))}
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    )
}

function FailuresView({
    failureEntries,
    onOpenRow,
}: {
    failureEntries: Array<{
        row: GridRow
        rowIndex: number
        variant: PlaygroundVariant
        variantIndex: number
        cell: CellState
    }>
    onOpenRow: (rowId: string) => void
}) {
    if (failureEntries.length === 0) {
        return <ListEmpty icon={CircleCheck} title="No failures in the current results" />
    }

    return (
        <div className="min-h-0 flex-1 overflow-auto">
            <div className="divide-y divide-[var(--es-edge)]">
                {failureEntries.map((entry) => (
                    <FailureItem
                        key={`${entry.row.id}:${entry.variant.id}`}
                        entry={entry}
                        wide
                        onOpenRow={onOpenRow}
                    />
                ))}
            </div>
        </div>
    )
}

function FailureItem({
    entry,
    wide = false,
    onOpenRow,
}: {
    entry: {
        row: GridRow
        rowIndex: number
        variant: PlaygroundVariant
        variantIndex: number
        cell: CellState
    }
    wide?: boolean
    onOpenRow?: (rowId: string) => void
}) {
    const scoreText = scoreEntries(entry.cell.scores)
        .map(([name, value]) => `${name}: ${String(value)}`)
        .join(' · ')

    return (
        <button
            type="button"
            onClick={() => onOpenRow?.(entry.row.id)}
            className={cn(
                'block w-full px-4 py-3 text-left outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--es-focus)]',
                wide && 'md:px-6',
            )}
        >
            <div className="flex items-center gap-2 text-xs">
                <span className="font-mono text-brand-main-400">{taskLabel(entry.variantIndex)}</span>
                <span className="text-brand-main-200">Row {entry.rowIndex + 1}</span>
                <span className="ml-auto text-danger">
                    {entry.cell.status === 'error' ? 'Error' : 'Failed score'}
                </span>
            </div>
            <div className="mt-2 line-clamp-2 text-xs leading-relaxed text-brand-main-300" {...replayMask}>
                {entry.cell.error || scoreText || entry.cell.text || entry.row.input}
            </div>
            {entry.cell.traceId && (
                <Link
                    to="/observability/traces"
                    search={(params: Record<string, unknown>) => ({ ...params, trace: entry.cell.traceId })}
                    onClick={(event) => event.stopPropagation()}
                    className={cn(LINK, 'mt-2 inline-flex text-xs')}
                >
                    View trace
                </Link>
            )}
        </button>
    )
}

function DiffView({
    rows,
    variants,
    cells,
    onOpenRow,
}: {
    rows: GridRow[]
    variants: PlaygroundVariant[]
    cells: Record<string, CellState>
    onOpenRow: (rowId: string) => void
}) {
    const base = variants[0]
    const compare = variants[1]

    if (!base || !compare) {
        return <ListEmpty icon={GitCompare} title="Add a second task to compare outputs" />
    }

    return (
        <div className="min-h-0 flex-1 overflow-auto">
            <table className="w-full min-w-[760px] border-collapse text-sm">
                <thead className={THEAD}>
                    <tr className={HEAD_ROW}>
                        <th className="w-[240px] px-4 py-2 font-normal">Input</th>
                        <th className="border-l border-[var(--es-edge)] px-4 py-2 font-normal">
                            <span className="font-mono">{taskLabel(0)}</span>
                            <span className="ml-2 text-brand-main-200">{base.model || base.type}</span>
                        </th>
                        <th className="border-l border-[var(--es-edge)] px-4 py-2 font-normal">
                            <span className="font-mono">{taskLabel(1)}</span>
                            <span className="ml-2 text-brand-main-200">{compare.model || compare.type}</span>
                        </th>
                    </tr>
                </thead>
                <tbody>
                    {rows.map((row, rowIndex) => {
                        const baseCell = cells[cellKey(row.id, base.id)] ?? IDLE_CELL_VIEW
                        const compareCell = cells[cellKey(row.id, compare.id)] ?? IDLE_CELL_VIEW
                        return (
                            <tr
                                key={row.id}
                                onClick={() => onOpenRow(row.id)}
                                className={cn(BODY_ROW, 'cursor-pointer align-top transition-colors hover:bg-[var(--es-hover)]')}
                            >
                                <td className="w-[240px] px-4 py-3">
                                    <div className="font-mono text-xs tabular-nums text-brand-main-450">
                                        Row {rowIndex + 1}
                                    </div>
                                    <div className="mt-1 text-xs leading-relaxed text-brand-main-200" {...replayMask}>
                                        {row.input || 'Empty input'}
                                    </div>
                                </td>
                                <td className="border-l border-[var(--es-edge)] px-4 py-3">
                                    <DiffOutput cell={baseCell} />
                                </td>
                                <td className="border-l border-[var(--es-edge)] px-4 py-3">
                                    <DiffOutput cell={compareCell} />
                                </td>
                            </tr>
                        )
                    })}
                </tbody>
            </table>
        </div>
    )
}

function DiffOutput({ cell }: { cell: CellState }) {
    if (cell.status === 'idle') {
        return <span className="text-xs text-brand-main-450">Not run</span>
    }
    if (cell.status === 'queued') {
        return <span className="text-xs text-brand-main-400">Queued</span>
    }
    if (cell.status === 'running' || cell.status === 'scoring') {
        return <span className="text-xs text-brand-main-300">Running</span>
    }
    if (cell.status === 'error') {
        return <span className="text-xs text-danger">{cell.error ?? 'Error'}</span>
    }
    if (cell.status === 'aborted') {
        return <span className="text-xs text-brand-main-400">Stopped</span>
    }

    return (
        <div className="space-y-2">
            <div className="whitespace-pre-wrap text-xs leading-relaxed text-brand-main-100" {...replayMask}>
                {cell.text || 'Empty output'}
            </div>
            <ScoreMarks scores={cell.scores} />
        </div>
    )
}

function RowDetailDrawer({
    row,
    rowIndex,
    rowCount,
    variants,
    cells,
    layout,
    onLayoutChange,
    onClose,
    onPrevious,
    onNext,
}: {
    row: GridRow
    rowIndex: number
    rowCount: number
    variants: PlaygroundVariant[]
    cells: Record<string, CellState>
    layout: RowDrawerLayout
    onLayoutChange: (layout: RowDrawerLayout) => void
    onClose: () => void
    onPrevious: () => void
    onNext: () => void
}) {
    const runCell = usePlaygroundRunStore((s) => s.runCell)
    const metadata = usePlaygroundMetadata()
    const rowCells = variants.map((variant, variantIndex) => ({
        variant,
        variantIndex,
        cell: cells[cellKey(row.id, variant.id)] ?? IDLE_CELL_VIEW,
    }))
    const running = rowCells.some(({ cell }) =>
        ['queued', 'running', 'scoring'].includes(cell.status),
    )

    const runRow = async () => {
        await Promise.allSettled(
            variants
                .filter((variant) => variant.model.trim())
                .map((variant) => runCell(row, variant, metadata)),
        )
    }

    return (
        <div className="fixed inset-x-3 bottom-3 top-12 z-50 flex flex-col overflow-hidden rounded-xl bg-[var(--es-raised-bg)] shadow-[var(--es-shadow-overlay)]">
            <div className="flex h-11 shrink-0 items-center gap-1 border-b border-[var(--es-edge)] pr-2 pl-2">
                <QuietIconButton
                    label="Previous row"
                    icon={<ChevronLeft className="size-4" />}
                    onClick={onPrevious}
                    disabled={rowIndex <= 0}
                />
                <QuietIconButton
                    label="Next row"
                    icon={<ChevronRight className="size-4" />}
                    onClick={onNext}
                    disabled={rowIndex >= rowCount - 1}
                />
                <h2 className="px-1 text-[13px] font-medium tabular-nums text-brand-main-50">
                    Row {rowIndex + 1} of {rowCount}
                </h2>
                <LayoutMenu layout={layout} onLayoutChange={onLayoutChange} />
                <div className="ml-auto flex items-center gap-1">
                    <Button variant="outline" className="h-7" onClick={() => void runRow()} disabled={running}>
                        <Play aria-hidden />
                        {running ? 'Running' : 'Run row'}
                    </Button>
                    <QuietIconButton label="Close row detail" icon={<X className="size-4" />} onClick={onClose} />
                </div>
            </div>

            <div className="grid min-h-0 flex-1 grid-cols-[320px_minmax(0,1fr)]">
                <RowEditor row={row} rowIndex={rowIndex} />
                <div className="min-w-0 overflow-x-auto overflow-y-hidden">
                    <div
                        className={
                            layout === 'trace'
                                ? 'grid h-full min-w-max grid-cols-[280px_repeat(var(--task-count),minmax(340px,1fr))]'
                                : 'grid h-full min-w-max grid-cols-[repeat(var(--task-count),minmax(360px,1fr))]'
                        }
                        style={{ '--task-count': variants.length } as React.CSSProperties}
                    >
                        {layout === 'trace' && <TraceRail rowCells={rowCells} />}
                        {rowCells.map(({ variant, variantIndex, cell }) => (
                            <TaskResultPane
                                key={variant.id}
                                row={row}
                                variant={variant}
                                variantIndex={variantIndex}
                                cell={cell}
                                layout={layout}
                            />
                        ))}
                    </div>
                </div>
            </div>
        </div>
    )
}

function LayoutMenu({
    layout,
    onLayoutChange,
}: {
    layout: RowDrawerLayout
    onLayoutChange: (layout: RowDrawerLayout) => void
}) {
    const active = ROW_LAYOUTS.find((candidate) => candidate.id === layout) ?? ROW_LAYOUTS[0]
    const Icon = active.icon

    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button type="button" className={cn(QUIET_BUTTON, 'ml-1')}>
                    <Icon aria-hidden />
                    {active.label}
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" sideOffset={6} className="w-44">
                {ROW_LAYOUTS.map(({ id, label, icon: MenuIcon }) => (
                    <DropdownMenuItem key={id} className="gap-2 text-[13px]" onSelect={() => onLayoutChange(id)}>
                        <MenuIcon className="size-3.5 text-brand-main-400" aria-hidden />
                        {label}
                    </DropdownMenuItem>
                ))}
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled className="text-[13px]">Thread</DropdownMenuItem>
                <DropdownMenuItem disabled className="text-[13px]">Views</DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    )
}

function RowEditor({ row, rowIndex }: { row: GridRow; rowIndex: number }) {
    const setRowInput = usePlaygroundStore((s) => s.setRowInput)
    const setRowExpected = usePlaygroundStore((s) => s.setRowExpected)
    const setRowMetadata = usePlaygroundStore((s) => s.setRowMetadata)

    return (
        <aside className="min-h-0 overflow-auto border-r border-[var(--es-edge)]">
            <h3 className="border-b border-[var(--es-edge)] px-4 py-3 text-xs font-medium text-brand-main-300">
                Edit dataset row
            </h3>
            <div className="space-y-4 px-4 py-3">
                <DatasetTextArea
                    label="Input"
                    value={row.input}
                    rows={3}
                    onChange={(value) => setRowInput(row.id, value)}
                />
                <DatasetTextArea
                    label="Expected"
                    value={row.expected ?? ''}
                    rows={3}
                    onChange={(value) => setRowExpected(row.id, value)}
                />
                <DatasetTextArea
                    label="Metadata"
                    value={row.metadata ?? ''}
                    rows={4}
                    placeholder="null"
                    onChange={(value) => setRowMetadata(row.id, value)}
                />
                <section className="space-y-2">
                    <DrawerSectionTitle icon={Activity}>Activity</DrawerSectionTitle>
                    <div className="border-l border-[var(--es-edge-strong)] pl-3 text-xs leading-relaxed text-brand-main-400">
                        Row {rowIndex + 1} opened in playground.
                        {row.datasetItemId && (
                            <div className="mt-1 truncate">Dataset item {row.datasetItemId}</div>
                        )}
                        {row.sourceTraceId && (
                            <Link
                                to="/observability/traces"
                                search={(params: Record<string, unknown>) => ({
                                    ...params,
                                    trace: row.sourceTraceId,
                                })}
                                className={cn(LINK, 'mt-1 block truncate')}
                            >
                                Source trace {row.sourceTraceId.slice(0, 12)}
                            </Link>
                        )}
                    </div>
                </section>
            </div>
        </aside>
    )
}

function DatasetTextArea({
    label,
    value,
    rows,
    placeholder,
    onChange,
}: {
    label: string
    value: string
    rows: number
    placeholder?: string
    onChange: (value: string) => void
}) {
    return (
        <label className="block">
            <div className="mb-1.5 text-xs text-brand-main-400">{label}</div>
            <Textarea
                value={value}
                rows={rows}
                placeholder={placeholder}
                onChange={(event) => onChange(event.target.value)}
                className="min-h-0 resize-y px-2 py-2 text-xs leading-relaxed text-brand-main-100 [field-sizing:fixed] md:text-xs"
            />
        </label>
    )
}

function TraceRail({
    rowCells,
}: {
    rowCells: Array<{
        variant: PlaygroundVariant
        variantIndex: number
        cell: CellState
    }>
}) {
    const totalTraces = rowCells.filter(({ cell }) => cell.traceId).length

    return (
        <aside className="min-h-0 overflow-auto border-r border-[var(--es-edge)] px-3 py-3">
            <div className="mb-3 flex items-center justify-between gap-2">
                <DrawerSectionTitle icon={ListTree}>Traces</DrawerSectionTitle>
                <span className="text-[11px] tabular-nums text-brand-main-450">
                    {totalTraces} {totalTraces === 1 ? 'trace' : 'traces'}
                </span>
            </div>
            <div className="space-y-2.5">
                {rowCells.map(({ variant, variantIndex, cell }) => (
                    <TraceRailItem
                        key={variant.id}
                        variant={variant}
                        variantIndex={variantIndex}
                        cell={cell}
                    />
                ))}
            </div>
        </aside>
    )
}

function TraceRailItem({
    variant,
    variantIndex,
    cell,
}: {
    variant: PlaygroundVariant
    variantIndex: number
    cell: CellState
}) {
    const traceQuery = useQuery({
        queryKey: ['trace-spans', cell.traceId],
        queryFn: () => getTraceByID(cell.traceId!),
        enabled: !!cell.traceId,
        staleTime: 30_000,
    })
    const spans = traceQuery.data ?? []
    const rootSpan =
        spans.find((span) => !span.parentSpanId || !spans.some((parent) => parent.spanId === span.parentSpanId)) ??
        spans[0]
    const rootConfig = rootSpan ? getSpanDisplayConfig(rootSpan) : undefined

    return (
        <div className="rounded-lg bg-[var(--es-control-bg)] p-2 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
            <div className="flex items-start gap-2">
                <span className="font-mono text-xs text-brand-main-400">{taskLabel(variantIndex)}</span>
                <div className="min-w-0 flex-1">
                    <div className="truncate text-xs font-medium text-brand-main-50">
                        {rootConfig?.title ?? (variant.model || variant.type)}
                    </div>
                    <div className="mt-0.5 truncate text-[11px] text-brand-main-400">
                        {cell.traceId
                            ? `${traceQuery.isLoading ? 'Loading' : spans.length} spans · ${cell.traceId.slice(0, 12)}`
                            : cell.status === 'idle'
                              ? 'No trace captured'
                              : cell.status}
                    </div>
                </div>
                {cell.traceId && (
                    <Link
                        to="/observability/traces"
                        search={(params: Record<string, unknown>) => ({ ...params, trace: cell.traceId })}
                        className={cn(LINK, 'shrink-0 text-[11px]')}
                    >
                        Open
                    </Link>
                )}
            </div>
            {traceQuery.isLoading ? (
                <SkelBlock className="mt-2 h-8" />
            ) : spans.length > 0 ? (
                <MiniTraceWaterfall spans={spans} />
            ) : (
                <ListEmpty compact icon={Activity} title={cell.traceId ? 'No spans' : 'No trace'}>
                  {cell.traceId ? 'This trace has no recorded spans.' : 'Run this row to collect a trace.'}
                </ListEmpty>
            )}
        </div>
    )
}

function TaskResultPane({
    row,
    variant,
    variantIndex,
    cell,
    layout,
}: {
    row: GridRow
    variant: PlaygroundVariant
    variantIndex: number
    cell: CellState
    layout: RowDrawerLayout
}) {
    const spansQuery = useQuery({
        queryKey: ['trace-spans', cell.traceId],
        queryFn: () => getTraceByID(cell.traceId!),
        enabled: !!cell.traceId,
        staleTime: 30_000,
    })
    const spans = spansQuery.data ?? []

    return (
        <section className="min-h-0 overflow-auto border-r border-[var(--es-edge)] px-3 py-3 last:border-r-0">
            <div className="mb-3 flex items-start justify-between gap-3">
                <div className="min-w-0">
                    <div className="flex items-center gap-2">
                        <span className="font-mono text-xs text-brand-main-400">{taskLabel(variantIndex)}</span>
                        <span className="truncate text-[13px] font-medium text-brand-main-50">
                            {variant.model || variant.type}
                        </span>
                    </div>
                    <div className="mt-0.5 text-[11px] text-brand-main-400">
                        {variantIndex === 0 ? 'Base' : 'Comparison'}
                    </div>
                </div>
                <button type="button" className={QUIET_ICON_BUTTON} title="Run this task for the selected row">
                    <Play className="size-3.5" />
                </button>
            </div>

            <CellMetricLine cell={cell} spans={spans} />

            {layout === 'timeline' ? (
                <TimelinePanel
                    cell={cell}
                    spans={spans}
                    spansLoading={spansQuery.isLoading}
                />
            ) : (
                <TracePanel row={row} cell={cell} spans={spans} spansLoading={spansQuery.isLoading} />
            )}
        </section>
    )
}

function TracePanel({
    row,
    cell,
    spans,
    spansLoading,
}: {
    row: GridRow
    cell: CellState
    spans: Span[]
    spansLoading: boolean
}) {
    return (
        <div className="space-y-4">
            <section className="space-y-2">
                <div className="flex items-center justify-between gap-2 border-b border-[var(--es-edge)] pb-1">
                    <DrawerSectionTitle icon={MessageSquare}>eval</DrawerSectionTitle>
                    {cell.traceId && (
                        <Link
                            to="/observability/traces"
                            search={(params: Record<string, unknown>) => ({
                                ...params,
                                trace: cell.traceId,
                            })}
                            className={cn(LINK, 'text-[11px]')}
                        >
                            Open trace
                        </Link>
                    )}
                </div>
                <div className="flex items-center gap-3 text-[11px] text-brand-main-400">
                    <span>Messages</span>
                    <span>Details</span>
                    <span>Raw</span>
                </div>
            </section>

            <section className="space-y-2">
                <DrawerSectionTitle icon={ThumbsUp}>Annotations</DrawerSectionTitle>
                <div className="text-xs text-brand-main-300">Rate this span&apos;s output quality</div>
                <div className="flex items-center gap-1">
                    <button type="button" aria-label="Good output" className={QUIET_ICON_BUTTON}>
                        <ThumbsUp className="size-3.5" />
                    </button>
                    <button type="button" aria-label="Bad output" className={QUIET_ICON_BUTTON}>
                        <ThumbsDown className="size-3.5" />
                    </button>
                </div>
            </section>

            <section className="space-y-2">
                <DrawerSectionTitle icon={FileText}>Input</DrawerSectionTitle>
                <div className="whitespace-pre-wrap text-xs leading-relaxed text-brand-main-200" {...replayMask}>
                    {row.input || 'Empty input'}
                </div>
            </section>

            <section className="space-y-2">
                <DrawerSectionTitle icon={MessageSquare}>Output</DrawerSectionTitle>
                <OutputBlock cell={cell} />
            </section>

            <section className="space-y-2">
                <DrawerSectionTitle icon={ListTree}>Trace waterfall</DrawerSectionTitle>
                {spansLoading ? (
                    <SpanSkeleton count={4} />
                ) : spans.length > 0 ? (
                    <TraceWaterfall spans={spans} compact />
                ) : (
                    <ListEmpty compact icon={Activity} title={cell.traceId ? 'No spans' : 'No trace'}>
                      {cell.traceId ? 'This trace has no recorded spans.' : 'Run this cell to capture a trace.'}
                    </ListEmpty>
                )}
            </section>
        </div>
    )
}

function TimelinePanel({
    cell,
    spans,
    spansLoading,
}: {
    cell: CellState
    spans: Span[]
    spansLoading: boolean
}) {
    return (
        <div className="space-y-3">
            <div className="border-b border-[var(--es-edge)] pb-2">
                <DrawerSectionTitle icon={Clock3}>Trace timeline</DrawerSectionTitle>
                <div className="mt-1 text-[11px] text-brand-main-400">
                    {cell.traceId ? `Trace ${cell.traceId.slice(0, 12)}` : 'No trace captured'}
                </div>
            </div>
            {spansLoading ? (
                <SpanSkeleton count={6} />
            ) : spans.length > 0 ? (
                <TraceWaterfall spans={spans} />
            ) : (
                <ListEmpty compact icon={Activity} title={cell.traceId ? 'No spans' : 'No trace'}>
                  {cell.traceId ? 'This trace has no recorded spans.' : 'Run this cell to capture a trace.'}
                </ListEmpty>
            )}
        </div>
    )
}

type WaterfallRow = {
    span: Span
    depth: number
    startNs: bigint
    durationNs: bigint
    endNs: bigint
}

function TraceWaterfall({ spans, compact = false }: { spans: Span[]; compact?: boolean }) {
    const rows = useMemo(() => buildWaterfallRows(spans), [spans])
    if (rows.length === 0) {
        return (
            <ListEmpty compact icon={Activity} title="No spans">
              This trace has no recorded spans.
            </ListEmpty>
        )
    }

    const startNs = rows.reduce((min, row) => (row.startNs < min ? row.startNs : min), rows[0].startNs)
    const endNs = rows.reduce((max, row) => (row.endNs > max ? row.endNs : max), rows[0].endNs)
    const totalNs = endNs > startNs ? endNs - startNs : BigInt(1)
    const visibleRows = compact ? rows.slice(0, 8) : rows

    return (
        <div className={cn(WELL, 'overflow-hidden')}>
            <div className="grid grid-cols-[minmax(115px,40%)_minmax(120px,1fr)_54px] border-b border-[var(--es-edge)] px-2 py-1.5 text-[11px] text-brand-main-400">
                <span>Span</span>
                <span>Waterfall</span>
                <span className="text-right">Time</span>
            </div>
            <div className="divide-y divide-[var(--es-edge)]">
                {visibleRows.map((row) => (
                    <WaterfallSpanRow
                        key={row.span.spanId}
                        row={row}
                        traceStartNs={startNs}
                        traceTotalNs={totalNs}
                        compact={compact}
                    />
                ))}
            </div>
            {compact && rows.length > visibleRows.length && (
                <div className="border-t border-[var(--es-edge)] px-2 py-1.5 text-[11px] text-brand-main-450">
                    +{rows.length - visibleRows.length} more spans in this trace
                </div>
            )}
        </div>
    )
}

function MiniTraceWaterfall({ spans }: { spans: Span[] }) {
    const rows = useMemo(() => buildWaterfallRows(spans).slice(0, 5), [spans])
    const mode = ui.useChartMode()
    if (!rows.length) return null
    const startNs = rows.reduce((min, row) => (row.startNs < min ? row.startNs : min), rows[0].startNs)
    const endNs = rows.reduce((max, row) => (row.endNs > max ? row.endNs : max), rows[0].endNs)
    const totalNs = endNs > startNs ? endNs - startNs : BigInt(1)

    return (
        <div className="mt-2 space-y-1">
            {rows.map((row) => {
                const left = waterfallPercent(row.startNs - startNs, totalNs)
                const width = Math.min(100 - left, Math.max(2, waterfallPercent(row.durationNs, totalNs)))
                const config = getSpanDisplayConfig(row.span)
                const colors = spanWaterfallColors(row.span, config.category, mode)

                return (
                    <div key={row.span.spanId} className="grid grid-cols-[1fr_42px] items-center gap-2">
                        <div className="relative h-2 overflow-hidden rounded bg-[var(--es-press)]">
                            <div
                                className="absolute inset-y-0 rounded"
                                style={{
                                    left: `${left}%`,
                                    width: `${width}%`,
                                    backgroundColor: colors.fill,
                                    boxShadow: `inset 0 0 0 1px ${colors.border}`,
                                }}
                            />
                        </div>
                        <span className="truncate text-[11px] tabular-nums text-brand-main-450">
                            {formatTraceDuration(row.durationNs)}
                        </span>
                    </div>
                )
            })}
        </div>
    )
}

function WaterfallSpanRow({
    row,
    traceStartNs,
    traceTotalNs,
    compact,
}: {
    row: WaterfallRow
    traceStartNs: bigint
    traceTotalNs: bigint
    compact: boolean
}) {
    const config = getSpanDisplayConfig(row.span)
    const mode = ui.useChartMode()
    const colors = spanWaterfallColors(row.span, config.category, mode)
    const left = waterfallPercent(row.startNs - traceStartNs, traceTotalNs)
    const width = Math.min(
        100 - left,
        Math.max(compact ? 2.5 : 1.2, waterfallPercent(row.durationNs, traceTotalNs)),
    )
    const errored = isSpanError(row.span.statusCode)

    return (
        <div className="grid grid-cols-[minmax(115px,40%)_minmax(120px,1fr)_54px] items-center gap-2 px-2 py-1.5 text-xs">
            <div
                className="flex min-w-0 items-center gap-1.5"
                style={{ paddingLeft: Math.min(row.depth * 12, 48) }}
            >
                <span
                    className="h-2 w-2 shrink-0 rounded-full"
                    style={{ backgroundColor: colors.solid }}
                />
                <span className="min-w-0 flex-1 truncate text-brand-main-200">
                    {config.title}
                </span>
            </div>
            <div className="relative h-5 overflow-hidden rounded bg-[var(--es-press)]">
                {[0, 25, 50, 75, 100].map((mark) => (
                    <span
                        key={mark}
                        className="absolute inset-y-0 border-l border-[var(--es-edge)]"
                        style={{ left: `${mark}%` }}
                    />
                ))}
                <div
                    className="absolute inset-y-1 rounded"
                    style={{
                        left: `${left}%`,
                        width: `${width}%`,
                        backgroundColor: colors.fill,
                        boxShadow: `inset 0 0 0 1px ${colors.border}`,
                    }}
                    title={`${categoryLabels[config.category]} · ${formatTraceDuration(row.durationNs)}`}
                />
            </div>
            <span className={cn('text-right text-[11px] tabular-nums', errored ? 'text-danger' : 'text-brand-main-400')}>
                {formatTraceDuration(row.durationNs)}
            </span>
        </div>
    )
}

function buildWaterfallRows(spans: Span[]): WaterfallRow[] {
    if (spans.length === 0) return []

    const startMap = new Map<string, bigint>()
    const durationMap = new Map<string, bigint>()
    const validStarts: bigint[] = []

    for (const span of spans) {
        const start = spanTimestampNs(span)
        if (start !== null) validStarts.push(start)
    }

    const fallbackStart = validStarts.length > 0
        ? validStarts.reduce((min, start) => (start < min ? start : min))
        : BigInt(0)

    for (const span of spans) {
        startMap.set(span.spanId, spanTimestampNs(span) ?? fallbackStart)
        durationMap.set(span.spanId, spanDurationNs(span))
    }

    const byId = new Map(spans.map((span) => [span.spanId, span]))
    const children = new Map<string, Span[]>()
    const roots: Span[] = []

    for (const span of spans) {
        if (span.parentSpanId && byId.has(span.parentSpanId)) {
            const list = children.get(span.parentSpanId) ?? []
            list.push(span)
            children.set(span.parentSpanId, list)
        } else {
            roots.push(span)
        }
    }

    const byStart = (a: Span, b: Span) =>
        bigIntCompare(startMap.get(a.spanId) ?? fallbackStart, startMap.get(b.spanId) ?? fallbackStart)
    roots.sort(byStart)
    for (const list of children.values()) list.sort(byStart)

    const rows: WaterfallRow[] = []
    const seen = new Set<string>()
    const visit = (span: Span, depth: number) => {
        if (seen.has(span.spanId)) return
        seen.add(span.spanId)
        const startNs = startMap.get(span.spanId) ?? fallbackStart
        const durationNs = durationMap.get(span.spanId) ?? BigInt(0)
        rows.push({
            span,
            depth,
            startNs,
            durationNs,
            endNs: startNs + durationNs,
        })
        for (const child of children.get(span.spanId) ?? []) {
            visit(child, depth + 1)
        }
    }

    for (const root of roots) visit(root, 0)
    for (const span of spans) visit(span, 0)

    return rows
}

function spanTimestampNs(span: Span): bigint | null {
    if (!span.timestamp) return null
    const seconds = typeof span.timestamp.seconds === 'bigint'
        ? span.timestamp.seconds
        : BigInt(span.timestamp.seconds || 0)
    const nanos = typeof span.timestamp.nanos === 'bigint'
        ? span.timestamp.nanos
        : BigInt(span.timestamp.nanos || 0)
    const value = seconds * BigInt(1_000_000_000) + nanos
    return value > BigInt(0) ? value : null
}

function spanDurationNs(span: Span): bigint {
    const duration = span.duration
    if (duration === undefined) return BigInt(0)
    if (typeof duration === 'bigint') return duration > BigInt(0) ? duration : BigInt(0)
    if (!Number.isFinite(duration)) return BigInt(0)
    return BigInt(Math.max(0, Math.round(duration)))
}

function bigIntCompare(a: bigint, b: bigint): number {
    if (a < b) return -1
    if (a > b) return 1
    return 0
}

function waterfallPercent(value: bigint, total: bigint): number {
    if (total <= BigInt(0)) return 0
    const raw = (safeBigIntNumber(value) / safeBigIntNumber(total)) * 100
    if (!Number.isFinite(raw)) return 0
    return Math.max(0, Math.min(100, raw))
}

function safeBigIntNumber(value: bigint): number {
    const max = BigInt(Number.MAX_SAFE_INTEGER)
    const min = BigInt(Number.MIN_SAFE_INTEGER)
    if (value > max) return Number.MAX_SAFE_INTEGER
    if (value < min) return Number.MIN_SAFE_INTEGER
    return Number(value)
}

/** The trace tree's bar for this span in the current theme; failed spans take the key's error bar. */
function spanWaterfallColors(span: Span, category: SpanCategory, mode: ChartMode): TimelineColor {
    return isSpanError(span.statusCode)
        ? timelineStatusColors[mode].ERROR
        : categoryTimelineColors[mode][category]
}

function OutputBlock({ cell }: { cell: CellState }) {
    if (cell.status === 'idle') {
        return <ListEmpty compact icon={FileText} title="No output">
          Run this cell to see the response.
        </ListEmpty>
    }
    if (cell.status === 'queued' || cell.status === 'running' || cell.status === 'scoring') {
        return <div className="text-xs text-brand-main-300">Running</div>
    }
    if (cell.status === 'error') {
        return <div className="text-xs text-danger">{cell.error ?? 'Error'}</div>
    }
    if (cell.status === 'aborted') {
        return <div className="text-xs text-brand-main-400">Stopped</div>
    }
    return (
        <div className="whitespace-pre-wrap text-xs leading-relaxed text-brand-main-100" {...replayMask}>
            {cell.text || 'Empty output'}
        </div>
    )
}

function CellMetricLine({ cell, spans }: { cell: CellState; spans: Span[] }) {
    return (
        <div className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-[var(--es-edge)] pb-2 text-[11px] tabular-nums text-brand-main-400">
            <span>{cell.traceId ? 'Trace captured' : 'No trace'}</span>
            <span>{formatDuration(cell.durationMs)}</span>
            <span>{spans.length || (cell.status === 'done' ? 2 : 0)} spans</span>
            {scoreEntries(cell.scores).map(([name, value]) => (
                <span key={name} className={scoreFailed(value) ? 'text-danger' : 'text-success'}>
                    {name}: {String(value)}
                </span>
            ))}
        </div>
    )
}

function DrawerSectionTitle({
    icon: Icon,
    children,
}: {
    icon: typeof Activity
    children: React.ReactNode
}) {
    return (
        <div className="flex items-center gap-1.5 text-xs font-medium text-brand-main-300">
            <Icon className="size-3.5 text-brand-main-400" aria-hidden />
            {children}
        </div>
    )
}

/** A recessed well for a trace or a note inside the drawer. */
const WELL = 'rounded-lg bg-[var(--es-control-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]'

/** Span rows that have not loaded yet, shaped like the waterfall's rows. */
function SpanSkeleton({ count }: { count: number }) {
    return (
        <div className={cn(WELL, 'px-2 py-2')}>
            <SkelRows count={count} label="Loading trace spans" bare lead="dot" lines={1} meta />
        </div>
    )
}

/** Renders one grid cell's live run + scores. */
function CellView({ rowId, variant }: { rowId: string; variant: PlaygroundVariant }) {
    const cell = useCellState(rowId, variant.id)

    if (!variant.model.trim()) {
        return <span className="text-xs text-brand-main-450">No model</span>
    }

    if (cell.status === 'idle' || cell.status === 'queued') {
        return (
            <span className="text-xs text-brand-main-450">
                {cell.status === 'queued' ? 'Queued' : 'Not run'}
            </span>
        )
    }

    if (cell.status === 'error') {
        return <span className="text-xs text-danger">{cell.error ?? 'Error'}</span>
    }

    if (cell.status === 'aborted') {
        return <span className="text-xs text-brand-main-400">Stopped</span>
    }

    return (
        <div className="flex flex-col gap-2">
            <div className="whitespace-pre-wrap text-xs leading-relaxed text-brand-main-100" {...replayMask}>
                {cell.text}
                {cell.status === 'running' && <span aria-hidden className={CARET} />}
            </div>
            {cell.status === 'scoring' && <span className="text-[11px] text-brand-main-400">Scoring</span>}
            {cell.status === 'done' && <ScoreMarks scores={cell.scores} />}
            {(cell.status === 'done' || cell.status === 'scoring') && cell.traceId && (
                <Link
                    to="/observability/traces"
                    search={(params: Record<string, unknown>) => ({ ...params, trace: cell.traceId })}
                    className={cn(LINK, 'self-start text-[11px]')}
                >
                    View trace
                </Link>
            )}
        </div>
    )
}

function ScoreMarks({ scores }: { scores: CellState['scores'] }) {
    const entries = scoreEntries(scores)
    if (entries.length === 0) return null

    return (
        <div className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] tabular-nums">
            {entries.map(([name, value]) => {
                const pass = scorePassed(value)
                const fail = scoreFailed(value)
                const label = typeof value === 'number' ? value.toFixed(2) : String(value)
                return (
                    <span
                        key={name}
                        className={pass ? 'text-success' : fail ? 'text-danger' : 'text-brand-main-300'}
                    >
                        {name}: {label}
                    </span>
                )
            })}
        </div>
    )
}
