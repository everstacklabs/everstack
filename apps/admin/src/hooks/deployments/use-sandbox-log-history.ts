/**
 * Sandbox log history: GET /v1/sandbox/{sandbox_id}/logs/history
 * (docs/design/sandbox-log-history.md, "Query API").
 *
 * The gateway admits one history query per tenant at a time, so this hook
 * never runs two of its own at once: a new range or filter aborts the page in
 * flight, "Load older" waits for nothing else to be loading, and nothing
 * refetches on focus. A 429 is retried once after Retry-After before the
 * caller sees "busy".
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getApiBaseUrl } from '@/lib/api-url'
import type { HistoryRow } from '@/components/deployments/sandbox/log-rows'
import type { SandboxLogFilter } from '@/utils/esql/sandbox-logs'

export type HistoryErrorKind = 'busy' | 'unavailable' | 'forbidden' | 'invalid' | 'not-found' | 'failed'
export type HistoryError = { kind: HistoryErrorKind; message: string }

type HistoryPage = {
    enabled: boolean
    retention_days: number
    rows: HistoryRow[] | null
    next_cursor: string
    has_more: boolean
}

type PageParams = {
    from?: Date
    to?: Date
    cursor?: string
    limit?: number
    filter?: SandboxLogFilter
}

const PAGE_LIMIT = 500

class HistoryRequestError extends Error {
    constructor(readonly detail: HistoryError) {
        super(detail.message)
    }
}

function errorFor(status: number, message: string): HistoryError {
    if (status === 429) return { kind: 'busy', message: 'History is busy' }
    if (status === 400) return { kind: 'invalid', message: message || 'The gateway did not accept this query' }
    if (status === 403) return { kind: 'forbidden', message: 'This instance does not keep customer content, so there is no log history' }
    if (status === 404) return { kind: 'not-found', message: 'This sandbox was not found' }
    if (status === 503) return { kind: 'unavailable', message: 'Log history is unavailable right now' }
    return { kind: 'failed', message: 'Could not load log history' }
}

const sleep = (ms: number, signal?: AbortSignal) =>
    new Promise<void>((resolve, reject) => {
        const t = window.setTimeout(resolve, ms)
        signal?.addEventListener('abort', () => {
            window.clearTimeout(t)
            reject(new DOMException('Aborted', 'AbortError'))
        })
    })

export async function fetchSandboxLogHistory(sandboxId: string, params: PageParams, signal?: AbortSignal): Promise<HistoryPage> {
    const q = new URLSearchParams({ direction: 'older', limit: String(params.limit ?? PAGE_LIMIT) })
    if (params.from) q.set('from', params.from.toISOString())
    if (params.to) q.set('to', params.to.toISOString())
    if (params.cursor) q.set('cursor', params.cursor)
    if (params.filter && params.filter.length > 0) q.set('filter', JSON.stringify(params.filter))
    const url = `${getApiBaseUrl()}/v1/sandbox/${encodeURIComponent(sandboxId)}/logs/history?${q}`

    for (let attempt = 0; ; attempt++) {
        const res = await fetch(url, { credentials: 'include', signal })
        if (res.status === 429 && attempt === 0) {
            const after = Number(res.headers.get('Retry-After'))
            await sleep((Number.isFinite(after) && after > 0 ? Math.min(after, 5) : 1) * 1000, signal)
            continue
        }
        if (!res.ok) {
            let message = ''
            try {
                message = ((await res.json()) as { error?: string }).error ?? ''
            } catch {
                // not JSON
            }
            throw new HistoryRequestError(errorFor(res.status, message))
        }
        return (await res.json()) as HistoryPage
    }
}

export type HistoryInfo = { enabled: boolean; retentionDays: number }

const infoKey = (sandboxId: string | undefined) => ['sandbox-log-history-info', sandboxId] as const

/**
 * Whether history is on for this instance and the plan's window, read once
 * per sandbox (a one-row page) so the Live view and the range picker know
 * before any history is shown. History pages refresh it as they arrive.
 */
export function useSandboxLogHistoryInfo(sandboxId: string | undefined) {
    return useQuery({
        queryKey: infoKey(sandboxId),
        enabled: !!sandboxId,
        queryFn: async ({ signal }): Promise<HistoryInfo> => {
            const page = await fetchSandboxLogHistory(sandboxId!, { limit: 1 }, signal)
            return { enabled: page.enabled, retentionDays: page.retention_days }
        },
        staleTime: 5 * 60_000,
        retry: false,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
    })
}

const rowKey = (r: HistoryRow) => `${r.block_id}:${r.seq}`

export type HistoryView = {
    status: 'idle' | 'loading' | 'ready' | 'error'
    /** Oldest first. */
    rows: HistoryRow[]
    hasMore: boolean
    loadingOlder: boolean
    error: HistoryError | null
    olderError: HistoryError | null
    enabled: boolean | null
    retentionDays: number | null
}

const IDLE: HistoryView = {
    status: 'idle', rows: [], hasMore: false, loadingOlder: false, error: null, olderError: null, enabled: null, retentionDays: null,
}

/**
 * One range and filter of history, newest page first, with "Load older"
 * prepending the next page. `active` false leaves it idle (the Live view).
 */
export function useSandboxLogHistory(
    sandboxId: string | undefined,
    { from, to, filter, active }: { from: Date; to: Date; filter: SandboxLogFilter; active: boolean },
) {
    const queryClient = useQueryClient()
    const [view, setView] = useState<HistoryView>(IDLE)
    const [nonce, setNonce] = useState(0)
    const cursorRef = useRef('')
    const controllerRef = useRef<AbortController | null>(null)
    const busyRef = useRef(false)

    const fromMs = from.getTime()
    const toMs = to.getTime()
    const filterKey = JSON.stringify(filter)

    const remember = useCallback(
        (page: HistoryPage) => {
            if (!sandboxId) return
            queryClient.setQueryData(infoKey(sandboxId), { enabled: page.enabled, retentionDays: page.retention_days } satisfies HistoryInfo)
        },
        [queryClient, sandboxId],
    )

    useEffect(() => {
        controllerRef.current?.abort()
        cursorRef.current = ''
        if (!active || !sandboxId) {
            busyRef.current = false
            setView(IDLE)
            return
        }
        const controller = new AbortController()
        controllerRef.current = controller
        busyRef.current = true
        setView((v) => ({ ...IDLE, enabled: v.enabled, retentionDays: v.retentionDays, status: 'loading' }))
        fetchSandboxLogHistory(sandboxId, { from: new Date(fromMs), to: new Date(toMs), filter: JSON.parse(filterKey) }, controller.signal)
            .then((page) => {
                if (controller.signal.aborted) return
                remember(page)
                cursorRef.current = page.next_cursor
                setView({
                    status: 'ready',
                    rows: (page.rows ?? []).slice().reverse(),
                    hasMore: page.has_more,
                    loadingOlder: false,
                    error: null,
                    olderError: null,
                    enabled: page.enabled,
                    retentionDays: page.retention_days,
                })
            })
            .catch((e: unknown) => {
                if (controller.signal.aborted) return
                const detail = e instanceof HistoryRequestError ? e.detail : errorFor(0, '')
                setView((v) => ({ ...v, status: 'error', error: detail }))
            })
            .finally(() => {
                if (controllerRef.current === controller) busyRef.current = false
            })
        return () => controller.abort()
    }, [sandboxId, active, fromMs, toMs, filterKey, nonce, remember])

    const loadOlder = useCallback(() => {
        if (!sandboxId || busyRef.current || !cursorRef.current) return
        const controller = new AbortController()
        controllerRef.current = controller
        busyRef.current = true
        setView((v) => ({ ...v, loadingOlder: true, olderError: null }))
        fetchSandboxLogHistory(
            sandboxId,
            { from: new Date(fromMs), to: new Date(toMs), filter: JSON.parse(filterKey), cursor: cursorRef.current },
            controller.signal,
        )
            .then((page) => {
                if (controller.signal.aborted) return
                remember(page)
                cursorRef.current = page.next_cursor
                setView((v) => {
                    const seen = new Set(v.rows.map(rowKey))
                    const older = (page.rows ?? []).filter((r) => !seen.has(rowKey(r))).reverse()
                    return { ...v, rows: [...older, ...v.rows], hasMore: page.has_more, loadingOlder: false }
                })
            })
            .catch((e: unknown) => {
                if (controller.signal.aborted) return
                const detail = e instanceof HistoryRequestError ? e.detail : errorFor(0, '')
                setView((v) => ({ ...v, loadingOlder: false, olderError: detail }))
            })
            .finally(() => {
                if (controllerRef.current === controller) busyRef.current = false
            })
    }, [sandboxId, fromMs, toMs, filterKey, remember])

    // A "Load older" still in flight dies with the view.
    useEffect(() => () => controllerRef.current?.abort(), [])

    const retry = useCallback(() => setNonce((n) => n + 1), [])

    return { ...view, loadOlder, retry }
}
