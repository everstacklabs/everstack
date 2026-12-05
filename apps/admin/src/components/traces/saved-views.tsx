import { useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { Bookmark, Check, CornerDownLeft, Link as LinkIcon, Trash2 } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import {
    listTraceViews,
    upsertTraceView,
    deleteTraceView,
} from '@/server/traces'
import type { TraceView } from '@everstack/proto/everstack/traces/v1/traces_service_pb'

dayjs.extend(relativeTime)

const { Button, Popover, PopoverContent, PopoverTrigger, Tooltip, TooltipProvider } = ui

/**
 * Saved-views UI for the traces page. Backed by the tenant-scoped
 * otel_trace_views store (ListTraceViews / UpsertTraceView / DeleteTraceView),
 * so views sync across devices and teammates. The view config is an opaque
 * JSON blob: { path, search, createdAt }.
 */

export const SAVED_VIEWS_QUERY_KEY = ['trace-saved-views'] as const

const EMPTY_VIEWS: TraceView[] = []

export type SavedView = {
    id: string
    name: string
    /** Path the view belongs to — currently always /observability/traces. */
    path: string
    /** Search params as a flat record, saved exactly as Tanstack Router
     * serialises them so restoration is lossless. */
    search: Record<string, unknown>
    createdAt: number
}

type StoredConfig = {
    path: string
    search: Record<string, unknown>
    createdAt?: number
}

/** Params that only open a detail or arrange panels, not what is shown. */
const LAYOUT_PARAMS = new Set(['log', 'trace', 'span', 'panelCollapsed', 'treeExpanded', 'timeline', 'graph', 'logs'])

/** The params that decide what a view shows, for "is this the current one". */
function viewParams(search: Record<string, unknown>) {
    return Object.entries(search)
        .filter(([k, v]) => !LAYOUT_PARAMS.has(k) && v !== undefined && v !== null && v !== '')
        .map(([k, v]) => `${k}=${String(v)}`)
        .sort()
        .join('&')
}

const sameSearch = (a: Record<string, unknown>, b: Record<string, unknown>) => viewParams(a) === viewParams(b)

function savedWhen(ms: number) {
    if (!ms) return ''
    const d = dayjs(ms)
    return dayjs().diff(d, 'day') < 7 ? d.fromNow() : d.format(d.isSame(dayjs(), 'year') ? 'MMM D' : 'MMM D, YYYY')
}

function toSavedView(v: TraceView): SavedView | null {
    try {
        const cfg = JSON.parse(v.configJson) as StoredConfig
        if (!cfg || typeof cfg.path !== 'string' || !cfg.search) return null
        return {
            id: v.id,
            name: v.name,
            path: cfg.path,
            search: cfg.search,
            createdAt: cfg.createdAt ?? 0,
        }
    } catch {
        return null
    }
}

interface SavedViewsProps {
    /** Current path the view belongs to. */
    path: string
    /** Current search params snapshot. */
    search: Record<string, unknown>
    /** Apply a saved view's search params back to the URL. */
    onApply: (search: Record<string, unknown>) => void
    className?: string
    /** Bare icon buttons, for a page's controls in the tab row. */
    quiet?: boolean
    /** What saving now would keep, in a few words ("Paused", the range...). */
    summary?: string[]
}

/** A bare icon button: no face until hovered. */
export const QUIET_ICON_BUTTON =
    'inline-grid size-7 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)] data-[state=open]:text-brand-main-50'

export function SavedViews({ path, search, onApply, className, quiet = false, summary }: SavedViewsProps) {
    const queryClient = useQueryClient()
    const [pendingName, setPendingName] = useState('')
    const nameRef = useRef<HTMLInputElement>(null)
    const [copied, setCopied] = useState(false)

    const { data: rawViews = EMPTY_VIEWS } = useQuery({
        queryKey: SAVED_VIEWS_QUERY_KEY,
        queryFn: () => listTraceViews(),
        staleTime: 60_000,
    })

    const ownViews = useMemo(
        () =>
            (rawViews.map(toSavedView).filter(Boolean) as SavedView[]).filter(
                (v) => v.path === path,
            ),
        [rawViews, path],
    )

    const invalidate = () =>
        queryClient.invalidateQueries({ queryKey: SAVED_VIEWS_QUERY_KEY })

    const upsert = useMutation({
        mutationFn: (name: string) =>
            upsertTraceView({
                name,
                configJson: JSON.stringify({ path, search, createdAt: Date.now() }),
            }),
        onSuccess: () => {
            invalidate()
            setPendingName('')
        },
    })

    const remove = useMutation({
        mutationFn: (id: string) => deleteTraceView(id),
        onSuccess: invalidate,
    })

    const sorted = useMemo(() => ownViews.slice().sort((a, b) => b.createdAt - a.createdAt), [ownViews])
    const [copiedId, setCopiedId] = useState<string | null>(null)

    const copyViewLink = (v: SavedView) => {
        const usp = new URLSearchParams()
        for (const [k, val] of Object.entries(v.search)) {
            if (val === undefined || val === null) continue
            usp.set(k, String(val))
        }
        navigator.clipboard
            .writeText(`${window.location.origin}${v.path}?${usp.toString()}`)
            .then(() => {
                setCopiedId(v.id)
                setTimeout(() => setCopiedId(null), 1500)
            })
            .catch(() => {})
    }

    const save = () => {
        const name = pendingName.trim()
        if (!name) return
        upsert.mutate(name)
    }

    const copyLink = async () => {
        if (typeof window === 'undefined') return
        try {
            await navigator.clipboard.writeText(window.location.href)
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
        } catch {
            // ignore — clipboard may be unavailable in non-secure contexts
        }
    }

    return (
        <TooltipProvider>
            <div className={cn('flex items-center gap-1', className)}>
                <Tooltip content="Copy a shareable link to this view">
                    {quiet ? (
                        <button type="button" aria-label="Copy link to this view" className={QUIET_ICON_BUTTON} onClick={copyLink}>
                            {copied ? <Check className="h-3.5 w-3.5 text-success" /> : <LinkIcon className="h-3.5 w-3.5" />}
                        </button>
                    ) : (
                        <Button
                            variant="outline"
                            className="text-brand-main-50 h-8 w-8 hover:text-brand-main-50 light:text-black light:hover:text-brand-main-50"
                            onClick={copyLink}
                        >
                            {copied ? <Check className="h-3.5 w-3.5 text-success" /> : <LinkIcon className="h-3.5 w-3.5" />}
                        </Button>
                    )}
                </Tooltip>

                <Popover>
                    <Tooltip content="Saved views">
                        <PopoverTrigger asChild>
                            {quiet ? (
                                <button type="button" aria-label="Saved views" className={QUIET_ICON_BUTTON}>
                                    <Bookmark className="h-3.5 w-3.5" />
                                </button>
                            ) : (
                                <Button variant="outline" className="text-brand-main-50 h-8 w-8 hover:text-brand-main-50 light:text-black light:hover:text-brand-main-50">
                                    <Bookmark className="h-3.5 w-3.5" />
                                </Button>
                            )}
                        </PopoverTrigger>
                    </Tooltip>
                    <PopoverContent
                        side="bottom"
                        align="end"
                        sideOffset={6}
                        className="w-80 gap-0 p-0"
                        onOpenAutoFocus={(e) => {
                            // Start in the name field: opening is usually to save.
                            e.preventDefault()
                            nameRef.current?.focus()
                        }}
                    >
                        <div className="flex items-center justify-between px-3.5 pt-3 pb-1 text-xs text-brand-main-400">
                            <span>Saved views</span>
                            {sorted.length > 0 && <span className="tabular-nums">{sorted.length}</span>}
                        </div>
                        {sorted.length === 0 ? (
                            <p className="px-3.5 pt-1 pb-3 text-[13px] leading-relaxed text-brand-main-300">
                                Save this filter and time range to come back to it, or share it with your team. Saved
                                views are kept in your workspace.
                            </p>
                        ) : (
                            <ul className="max-h-64 overflow-auto px-1.5 pb-1.5">
                                {sorted.map((v) => {
                                    const current = sameSearch(v.search, search)
                                    return (
                                        <li
                                            key={v.id}
                                            className="group/view flex h-9 items-center gap-1 rounded-md pr-1 hover:bg-[var(--es-hover)] focus-within:bg-[var(--es-hover)]"
                                        >
                                            <button
                                                type="button"
                                                onClick={() => onApply(v.search)}
                                                className="flex h-full min-w-0 flex-1 items-center gap-2.5 rounded-md pl-2 text-left text-[13.5px] text-brand-main-50 outline-none"
                                            >
                                                <Bookmark className="size-3.5 shrink-0 text-brand-main-400" />
                                                <span className="truncate">{v.name}</span>
                                                {current && (
                                                    <span className="shrink-0 rounded-[5px] bg-brand-secondary-500/15 px-1.5 py-px text-[11px] text-brand-secondary-200">
                                                        current
                                                    </span>
                                                )}
                                            </button>
                                            <span className="shrink-0 pr-1.5 text-xs text-brand-main-450 tabular-nums group-hover/view:hidden group-focus-within/view:hidden pointer-coarse:hidden">
                                                {savedWhen(v.createdAt)}
                                            </span>
                                            <span className="hidden shrink-0 items-center group-hover/view:flex group-focus-within/view:flex pointer-coarse:flex">
                                                <Tooltip content={copiedId === v.id ? 'Copied' : 'Copy link'}>
                                                    <button
                                                        type="button"
                                                        aria-label={`Copy link to ${v.name}`}
                                                        onClick={() => copyViewLink(v)}
                                                        className={cn(QUIET_ICON_BUTTON, 'size-6')}
                                                    >
                                                        {copiedId === v.id ? (
                                                            <Check className="size-3.5 text-success" />
                                                        ) : (
                                                            <LinkIcon className="size-3.5" />
                                                        )}
                                                    </button>
                                                </Tooltip>
                                                <Tooltip content="Delete">
                                                    <button
                                                        type="button"
                                                        aria-label={`Delete ${v.name}`}
                                                        disabled={remove.isPending}
                                                        onClick={() => remove.mutate(v.id)}
                                                        className={cn(QUIET_ICON_BUTTON, 'size-6 hover:text-danger')}
                                                    >
                                                        <Trash2 className="size-3.5" />
                                                    </button>
                                                </Tooltip>
                                            </span>
                                        </li>
                                    )
                                })}
                            </ul>
                        )}
                        <div className="border-t border-[var(--es-edge)] p-2">
                            <label className="flex h-9 items-center gap-2 rounded-lg bg-[var(--es-control-bg)] pr-1.5 pl-2.5 shadow-[0_0_0_0.5px_var(--es-edge-strong)] focus-within:shadow-[0_0_0_1px_var(--color-brand-secondary-500),0_0_0_4px_color-mix(in_srgb,var(--color-brand-secondary-500)_14%,transparent)]">
                                <input
                                    ref={nameRef}
                                    type="text"
                                    aria-label="View name"
                                    placeholder={sorted.length ? 'Save current view as…' : 'Name this view'}
                                    value={pendingName}
                                    maxLength={80}
                                    onChange={(e) => setPendingName(e.target.value)}
                                    onKeyDown={(e) => {
                                        if (e.key === 'Enter') save()
                                    }}
                                    className="min-w-0 flex-1 bg-transparent text-[13.5px] text-brand-main-50 outline-none placeholder:text-brand-main-450"
                                />
                                <button
                                    type="button"
                                    aria-label="Save view"
                                    disabled={!pendingName.trim() || upsert.isPending}
                                    onClick={save}
                                    className="grid h-6 min-w-6 place-items-center rounded-[5px] px-1 text-brand-main-400 shadow-[0_0_0_0.5px_var(--es-edge-strong)] transition-colors enabled:hover:text-brand-main-50 disabled:opacity-60"
                                >
                                    <CornerDownLeft className="size-3.5" />
                                </button>
                            </label>
                            {summary && summary.length > 0 && (
                                <div className="flex flex-wrap gap-1 px-0.5 pt-1.5">
                                    {summary.map((s) => (
                                        <span
                                            key={s}
                                            className="rounded-[5px] bg-[var(--es-control-bg)] px-1.5 py-0.5 text-[11.5px] text-brand-main-300 shadow-[0_0_0_0.5px_var(--es-edge)]"
                                        >
                                            {s}
                                        </span>
                                    ))}
                                </div>
                            )}
                            {upsert.isError && (
                                <p className="px-0.5 pt-1.5 text-xs text-danger">Could not save the view. Try again.</p>
                            )}
                        </div>
                    </PopoverContent>
                </Popover>
            </div>
        </TooltipProvider>
    )
}
