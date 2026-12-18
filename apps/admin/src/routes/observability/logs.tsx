import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useEffect, useState } from 'react'
import { streamLogs } from '@/server/logs'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogsConsole } from '@/components/logs/logs-console'
import { LogsViewControls, rangePhrase } from '@/components/logs/logs-view-controls'
import { LogTimeline } from '@/components/logs/log-timeline'
import { LogsSummary } from '@/components/logs/logs-summary'
import { EsqlFilterBar, useEsqlQuery } from '@/components/common/esql-filter-bar'
import { compileLogQuery, logSearchTerm } from '@/utils/esql/logs'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'
import { timestampMs, useObservabilityRange } from '@/hooks/use-observability-range'
import { useNow, useTimelinePreference } from '@/hooks/use-timeline-preference'

// URL search params schema
const logsSearchSchema = z.object({
    live: z.string().optional().default('true'),
    range: z.enum(Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]]).optional().default('15m'),
    from: z.string().optional(),
    to: z.string().optional(),
    query: z.string().optional(),
    q: z.string().optional(),
    log: z.string().optional(), // Selected log correlation ID
    status: z.enum(['error']).optional(), // Show failed requests only
})

const PAGE_SIZE = 500
const TIMELINE_KEY = 'evs.logs.timeline'

function logMs(log: RequestLog): number {
    return timestampMs(log.timestamp)
}

export const Route = createFileRoute('/observability/logs')({
    component: Logs,
    validateSearch: logsSearchSchema,
})

function Logs() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    const isLiveMode = search.live === 'true'
    const timeRange = (search.range || '15m') as TimeRangePreset

    const { stableFrom, stableTo, from, to, refresh } = useObservabilityRange(
        timeRange,
        isLiveMode,
        search.from,
        search.to,
    )
    const { committed, parsed, source: query, apply, hasPreset, togglePreset } = useEsqlQuery(search, navigate, 'logs')
    const searchTerm = logSearchTerm(committed)

    // Check if instance has any historical data (for empty state messaging)
    const { hasInstanceData } = useInstanceHasData('logs')

    // Use streaming query hook
    const {
        data: logs = [],
        isLoading,
        isFetching,
        error,
        refetch,
        fetchNextPage,
        isFetchingMore,
        pageError,
        hasMore,
    } = useStreamingQuery<RequestLog>({
        queryKeyPrefix: 'logs',
        from: stableFrom,
        to: stableTo,
        isLiveMode,
        enableInfiniteScroll: true,
        pageSize: PAGE_SIZE,
        queryKeyExtra: { query },
        streamFn: async function* (signal, offset = 0, limit = PAGE_SIZE) {
            for await (const log of streamLogs(
                {
                    pageSize: limit,
                    query: searchTerm,
                    offset,
                    from: stableFrom,
                    to: isLiveMode ? undefined : stableTo, // Don't send 'to' in live mode to enable tail loop
                },
                { signal },
            )) {
                if (log) {
                    yield log
                }
            }
        },
        getItemId: (log) => log.correlationId,
        getItemTimestamp: (log) => timestampMs(log.timestamp),
        queryOptions: {
            staleTime: isLiveMode ? 0 : 30000, // In live mode, always refetch; in historical mode, cache for 30s
        },
    })

    const sortedLogs = useMemo(() => {
        const start = Date.parse(from)
        const end = Date.parse(to)
        return logs
            .filter((log) => {
                const time = timestampMs(log.timestamp)
                return time >= start && (isLiveMode || time <= end)
            })
            .sort((a, b) => timestampMs(b.timestamp) - timestampMs(a.timestamp))
    }, [logs, from, to, isLiveMode])

    // Only show loading if we're fetching AND don't have any data (prevents flash with cached data)
    const showLoading = !isLiveMode && (isLoading || isFetching) && logs.length === 0

    const [timelineOpen, toggleTimeline] = useTimelinePreference(TIMELINE_KEY)
    const [rangeOpen, setRangeOpen] = useState(false)
    const clock = useNow(isLiveMode && timelineOpen)

    // Older logs in the window are still to load (the live tail never
    // reports the end, so a short first page counts as complete).
    const partial = hasMore && sortedLogs.length >= PAGE_SIZE

    const matches = useMemo(() => parsed.ok ? compileLogQuery(parsed.query) : null, [parsed])
    const matchingLogs = useMemo(() => {
        if (!query) return sortedLogs
        return matches ? sortedLogs.filter(matches) : []
    }, [sortedLogs, query, matches])

    // A structured filter can miss every request in a full page. Keep
    // looking until the first match, then let the footer load older rows.
    const searchingHistory = Boolean(query && matches && !matchingLogs.length && hasMore && !pageError && !error)
    useEffect(() => {
        if (searchingHistory && !isFetchingMore) void fetchNextPage()
    }, [searchingHistory, isFetchingMore, fetchNextPage])

    const summary = useMemo(() => {
        let failed = 0
        const latencies: number[] = []
        for (const log of matchingLogs) {
            if (log.status === 'error') failed++
            const l = Number(log.latencyMs)
            if (l > 0) latencies.push(l)
        }
        latencies.sort((a, b) => a - b)
        const p50 = latencies.length ? latencies[Math.floor((latencies.length - 1) / 2)] : null
        return { failed, p50 }
    }, [matchingLogs])

    const points = useMemo(
        () => matchingLogs.map((log) => ({ t: logMs(log), error: log.status === 'error' })),
        [matchingLogs],
    )

    const setSearch = (patch: Record<string, unknown>, replace = false) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) as never, replace })
    const toggleLive = () =>
        setSearch(isLiveMode ? { live: 'false' } : { live: 'true', range: '15m', from: undefined, to: undefined })

    return (
        <div data-density="compact" className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <PageTabsTrailing>
                <LogsViewControls
                    search={search as Record<string, unknown>}
                    navigate={(o) => navigate({ search: () => o.search as never, replace: o.replace })}
                    isLive={isLiveMode}
                    isLoading={isFetching && !isLiveMode}
                    onRefresh={() => refresh(refetch)}
                    timelineOpen={timelineOpen}
                    onTimelineToggle={toggleTimeline}
                    rangeOpen={rangeOpen}
                    onRangeOpenChange={setRangeOpen}
                />
            </PageTabsTrailing>
            <EsqlFilterBar
                variant="row"
                resource="logs"
                search={search}
                navigate={navigate}
                quickFilters={['failed', 'slow', 'expensive']}
            />
            {!parsed.ok && <div role="alert" className="px-4 py-2 text-sm text-danger">{parsed.errors.join(' · ')}</div>}
            {timelineOpen && (
                <LogTimeline
                    points={points}
                    from={Date.parse(from)}
                    to={isLiveMode ? Math.max(clock, Date.now()) : Date.parse(to)}
                    isLive={isLiveMode}
                    partial={partial}
                    onZoom={(r) =>
                        setSearch({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString(), live: 'false' })
                    }
                />
            )}
            <div className="flex-1 min-h-0 overflow-hidden flex flex-col">
                {(error || pageError) && (
                    <div role="alert" className="px-3 py-2 text-sm text-rose-400">
                        {pageError ? 'Could not load older logs.' : 'Could not load logs.'}{' '}
                        <button
                            className="underline"
                            onClick={() => (pageError ? fetchNextPage() : refetch())}
                        >
                            Retry
                        </button>
                    </div>
                )}
                {(!error || matchingLogs.length > 0) && <LogsConsole
                    pageLogs={matchingLogs}
                    isLiveMode={isLiveMode}
                    isLoading={showLoading || searchingHistory}
                    selectedLogId={search.log}
                    hasInstanceData={hasInstanceData}
                    searching={Boolean(query)}
                    // A filter that leaves few rows would page through the
                    // whole window on its own; while filtered, older logs
                    // load from the footer instead.
                    fetchNextPage={query || pageError ? undefined : fetchNextPage}
                    isFetchingMore={isFetchingMore}
                />}
            </div>
            {(sortedLogs.length > 0 || (!showLoading && hasInstanceData !== false)) && (
                <LogsSummary
                    total={matchingLogs.length}
                    failed={summary.failed}
                    p50={summary.p50}
                    partial={partial}
                    rangeText={rangePhrase(timeRange, search.from, search.to)}
                    isLive={isLiveMode}
                    filterCount={committed.nodes.length}
                    onClearFilters={() => apply('')}
                    errorsOnly={hasPreset('failed')}
                    onRangeClick={() => setRangeOpen(true)}
                    onErrorsToggle={() => togglePreset('failed')}
                    onLiveToggle={toggleLive}
                    onLoadMore={query ? fetchNextPage : undefined}
                    isFetchingMore={isFetchingMore}
                />
            )}
        </div>
    )
}
