import type { LucideIcon } from 'lucide-react'
import { replayMask } from '@/lib/replay-privacy'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useMemo, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import {
  BookmarkPlus,
  Check,
  Eraser,
  Pencil,
  Play,
  Trash2,
  X,
  Bookmark,
  Search,
  History as HistoryIcon,
} from 'lucide-react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { cn } from '@/lib/utils'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import {
    useEsqlQueriesStore,
    type QueryContext,
    type QueryHistoryEntry,
    type SavedQuery,
} from '@/stores/esql-queries-store'
import { describeEsql, esqlToSearchParams, parseEsql } from '@/utils/esql'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { OverflowMenu, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { readPageMemory, useRememberPage } from '@/lib/page-memory'

const { Button } = ui

type QueriesTab = 'saved' | 'history'

export const Route = createFileRoute('/observability/saved-queries')({
    component: SavedQueriesPage,
    validateSearch: z.object({
        tab: z.enum(['saved', 'history']).optional(),
        filter: z.string().optional(),
    }),
})

/**
 * The view to open when the URL names none: the one last chosen, if it has
 * anything in it, else the first that does. Saved wins a tie.
 */
function openingTab(remembered: string | undefined, saved: number, history: number): QueriesTab {
    const has = { saved: saved > 0, history: history > 0 }
    if ((remembered === 'saved' || remembered === 'history') && has[remembered]) return remembered
    if (has.saved) return 'saved'
    if (has.history) return 'history'
    return 'saved'
}

function explain(esql: string): string {
    const parsed = parseEsql(esql)
    return parsed.ok ? describeEsql(parsed.query) : 'Invalid query'
}

function rangeLabel(rec: QueryContext): string {
    if (rec.range === 'custom' && rec.from && rec.to) {
        return `${dayjs(rec.from).format('MMM D, HH:mm')} – ${dayjs(rec.to).format('MMM D, HH:mm')}`
    }
    return rec.range ? (TIME_RANGE_LABELS[rec.range as TimeRangePreset] ?? rec.range) : '-'
}

function SavedQueriesPage() {
    const navigate = Route.useNavigate()
    const search = Route.useSearch()
    const needle = (search.filter ?? '').trim().toLowerCase()

    const saved = useEsqlQueriesStore((s) => s.saved)
    const history = useEsqlQueriesStore((s) => s.history)
    // The URL wins; otherwise open on a view with something in it.
    const [remembered] = useState(() => readPageMemory('queries').tab)
    const tab: QueriesTab = search.tab ?? openingTab(remembered, saved.length, history.length)
    // Only a view the user picked is remembered, not one opened for them.
    useRememberPage('queries', { tab: search.tab }, ['tab'])
    const list = tab === 'saved' ? saved : history
    const saveQuery = useEsqlQueriesStore((s) => s.saveQuery)
    const removeSaved = useEsqlQueriesStore((s) => s.removeSaved)
    const renameSaved = useEsqlQueriesStore((s) => s.renameSaved)
    const removeHistory = useEsqlQueriesStore((s) => s.removeHistory)
    const clearHistory = useEsqlQueriesStore((s) => s.clearHistory)

    const [editingId, setEditingId] = useState<string | null>(null)
    const [nameDraft, setNameDraft] = useState('')
    const [savingAt, setSavingAt] = useState<number | null>(null)
    const [saveName, setSaveName] = useState('')

    const run = (rec: { esql: string } & QueryContext) => {
        const { params } = esqlToSearchParams(rec.esql)
        navigate({
            to: '/observability/traces',
            // Restore the filter AND its time window; a search pauses live tailing.
            search: {
                ...params,
                q: rec.esql,
                range: rec.range,
                from: rec.from,
                to: rec.to,
                live: 'false',
            } as never,
        })
    }

    const savedRows = useMemo(
        () =>
            needle
                ? saved.filter((q) => q.name.toLowerCase().includes(needle) || q.esql.toLowerCase().includes(needle))
                : saved,
        [saved, needle],
    )
    const historyRows = useMemo(
        () => (needle ? history.filter((h) => h.esql.toLowerCase().includes(needle)) : history),
        [history, needle],
    )

    const savedColumns = useMemo<ColumnConfig<SavedQuery>[]>(
        () => [
            {
                id: 'name',
                header: 'Name',
                width: 240,
                minWidth: 140,
                render: (q) =>
                    editingId === q.id ? (
                        <input
                            value={nameDraft}
                            autoFocus
                            onChange={(e) => setNameDraft(e.target.value)}
                            onKeyDown={(e) => {
                                if (e.key === 'Enter') {
                                    renameSaved(q.id, nameDraft)
                                    setEditingId(null)
                                }
                                if (e.key === 'Escape') setEditingId(null)
                            }}
                            onBlur={() => {
                                renameSaved(q.id, nameDraft)
                                setEditingId(null)
                            }}
                            className="w-full rounded-md bg-[var(--es-control-bg)] px-2 py-0.5 text-xs text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                        />
                    ) : (
                        <span className="truncate text-xs font-medium text-brand-main-100">{q.name}</span>
                    ),
            },
            {
                id: 'query',
                header: 'Query (ESQL)',
                width: 360,
                minWidth: 200,
                render: (q) => (
                    <code className="block truncate font-mono text-xs text-brand-main-200">{q.esql}</code>
                ),
            },
            {
                id: 'matches',
                header: 'Matches',
                width: 260,
                minWidth: 160,
                render: (q) => <span className="block truncate text-xs text-brand-main-100/60">{explain(q.esql)}</span>,
            },
            {
                id: 'range',
                header: 'Range',
                width: 160,
                minWidth: 110,
                render: (q) => <span className="truncate text-xs text-brand-main-100/70">{rangeLabel(q)}</span>,
            },
            {
                id: 'saved',
                header: 'Saved',
                width: 130,
                minWidth: 100,
                render: (q) => <span className="text-xs text-brand-main-100/70">{dayjs(q.createdAt).format('MMM D, YYYY')}</span>,
            },
            {
                id: 'actions',
                header: '',
                width: 150,
                minWidth: 150,
                render: (q) => (
                    <RowActions>
                        <IconBtn
                            label="Rename"
                            onClick={() => {
                                setNameDraft(q.name)
                                setEditingId(q.id)
                            }}
                        >
                            <Pencil className="size-3.5" />
                        </IconBtn>
                        <IconBtn label="Delete" danger onClick={() => removeSaved(q.id)}>
                            <Trash2 className="size-3.5" />
                        </IconBtn>
                        <RunButton onClick={() => run(q)} />
                    </RowActions>
                ),
            },
        ],
        [editingId, nameDraft, renameSaved, removeSaved, run],
    )

    const historyColumns = useMemo<ColumnConfig<QueryHistoryEntry>[]>(
        () => [
            {
                id: 'query',
                header: 'Query (ESQL)',
                width: 380,
                minWidth: 200,
                render: (h) => (
                    <code className="block truncate font-mono text-xs text-brand-main-200">{h.esql}</code>
                ),
            },
            {
                id: 'matches',
                header: 'Matches',
                width: 260,
                minWidth: 160,
                render: (h) => <span className="block truncate text-xs text-brand-main-100/60">{explain(h.esql)}</span>,
            },
            {
                id: 'range',
                header: 'Range',
                width: 160,
                minWidth: 110,
                render: (h) => <span className="truncate text-xs text-brand-main-100/70">{rangeLabel(h)}</span>,
            },
            {
                id: 'ran',
                header: 'Ran',
                width: 130,
                minWidth: 100,
                render: (h) => <span className="text-xs text-brand-main-100/70">{dayjs(h.at).format('MMM D, HH:mm')}</span>,
            },
            {
                id: 'actions',
                header: '',
                width: 210,
                minWidth: 210,
                render: (h) =>
                    savingAt === h.at ? (
                        <div className="flex items-center justify-end gap-1">
                            <input
                                value={saveName}
                                autoFocus
                                placeholder="Name…"
                                onChange={(e) => setSaveName(e.target.value)}
                                onKeyDown={(e) => {
                                    if (e.key === 'Enter' && saveName.trim()) {
                                        saveQuery(saveName, h.esql, { range: h.range, from: h.from, to: h.to })
                                        setSavingAt(null)
                                        setSaveName('')
                                    }
                                    if (e.key === 'Escape') setSavingAt(null)
                                }}
                                className="w-40 rounded-md bg-[var(--es-control-bg)] px-2 py-0.5 text-xs text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                            />
                            <IconBtn
                                label="Confirm save"
                                onClick={() => {
                                    if (saveName.trim()) {
                                        saveQuery(saveName, h.esql, { range: h.range, from: h.from, to: h.to })
                                        setSavingAt(null)
                                        setSaveName('')
                                    }
                                }}
                            >
                                <Check className="size-3.5" />
                            </IconBtn>
                            <IconBtn label="Cancel" onClick={() => setSavingAt(null)}>
                                <X className="size-3.5" />
                            </IconBtn>
                        </div>
                    ) : (
                        <RowActions>
                            <IconBtn
                                label="Save this query"
                                onClick={() => {
                                    setSaveName('')
                                    setSavingAt(h.at)
                                }}
                            >
                                <BookmarkPlus className="size-3.5" />
                            </IconBtn>
                            <IconBtn label="Remove from history" danger onClick={() => removeHistory(h.at)}>
                                <Trash2 className="size-3.5" />
                            </IconBtn>
                            <RunButton onClick={() => run(h)} />
                        </RowActions>
                    ),
            },
        ],
        [savingAt, saveName, saveQuery, removeHistory, run],
    )

    return (
        <div className="flex h-full w-full flex-col overflow-hidden">
            <PageToolbar>
                <PageViews<QueriesTab>
                    label="Queries views"
                    value={tab}
                    onChange={(v) => navigate({ search: (prev) => ({ ...prev, tab: v }), replace: true })}
                    tabs={[
                        { key: 'saved', label: 'Saved', count: saved.length },
                        { key: 'history', label: 'History', count: history.length },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {/* Nothing to search in an empty list. */}
                    {list.length > 0 && (
                        <ToolbarSearch
                            compact
                            label="Filter queries"
                            placeholder={tab === 'saved' ? 'Filter saved queries' : 'Filter history'}
                            value={search.filter ?? ''}
                            onChange={(value) =>
                                navigate({ search: (prev) => ({ ...prev, filter: value || undefined }), replace: true })
                            }
                        />
                    )}
                    {tab === 'history' && history.length > 0 && (
                        <OverflowMenu
                            actions={[{ key: 'clear', label: 'Clear history', icon: <Eraser />, onSelect: clearHistory }]}
                        />
                    )}
                </div>
            </PageTabsTrailing>

            <div className="min-h-0 flex-1 overflow-hidden" role="tabpanel">
                {tab === 'saved' ? (
                    <ResponsiveTable
                        columns={savedColumns}
                        data={savedRows}
                        rowKey={(q) => q.id}
                        minTableWidth="100%"
                        emptyMessage={
                            saved.length === 0 ? (
                                <EmptyState
                                    icon={Bookmark}
                                    title="No saved queries yet"
                                    body={
                                        history.length > 0
                                            ? 'Open History and choose Save on a query you want to keep. It will be pinned here.'
                                            : 'Run a filter in Traces, then open History and choose Save on it to pin it here.'
                                    }
                                    action={
                                        history.length > 0 ? (
                                            <Button variant="outline" onClick={() => navigate({ search: (prev) => ({ ...prev, tab: 'history' }), replace: true })}>
                                                Open History
                                            </Button>
                                        ) : undefined
                                    }
                                />
                            ) : (
                                <EmptyState icon={Search} title="No matches" body="No saved queries match your filter." />
                            )
                        }
                    />
                ) : (
                    <ResponsiveTable
                        columns={historyColumns}
                        data={historyRows}
                        rowKey={(h) => String(h.at)}
                        minTableWidth="100%"
                        emptyMessage={
                            <EmptyState
                                icon={history.length === 0 ? HistoryIcon : Search}
                                title={history.length === 0 ? 'No recent searches' : 'No matches'}
                                body={history.length === 0 ? 'Filters you run in Traces show up here so you can pick them back up.' : 'No history entries match your filter.'}
                            />
                        }
                    />
                )}
            </div>
        </div>
    )
}

function EmptyState({ icon, title, body, action }: { icon: LucideIcon; title: string; body: string; action?: React.ReactNode }) {
    return (
        <ListEmpty icon={icon} title={title} action={action}>
            {body}
        </ListEmpty>
    )
}

function RowActions({ children }: { children: React.ReactNode }) {
    return <div className="flex items-center justify-end gap-1">{children}</div>
}

function RunButton({ onClick }: { onClick: () => void }) {
    return (
        <Button onClick={onClick}>
            <Play className="size-3" />
            Run
        </Button>
    )
}

function IconBtn({ label, onClick, danger, children }: { label: string; onClick: () => void; danger?: boolean; children: React.ReactNode }) {
    return (
        <Button
            variant="ghost"
            aria-label={label}
            title={label}
            onClick={onClick}
            className={cn('text-brand-main-300', danger && 'hover:text-danger')}
        >
            {children}
        </Button>
    )
}
