import { createFileRoute } from '@tanstack/react-router'
import { useCallback, useMemo, useRef, useEffect, useState } from 'react'
import { streamLogs } from '@/server/logs'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogsConsole } from '@/components/logs/logs-console'
import { LogsViewControls, rangePhrase } from '@/components/logs/logs-view-controls'
import { LogTimeline } from '@/components/logs/log-timeline'
import { LogsSummary } from '@/components/logs/logs-summary'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { TIME_RANGE_LABELS, calculateTimeRange, shouldBeLiveMode } from '@/lib/time-ranges'
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { useNow, useTimelinePreference } from '@/hooks/use-timeline-preference'

// URL search params schema
const logsSearchSchema = z.object({
    live: z.string().optional().default('true'),
    range: z.enum(Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]]).optional().default('15m'),
    from: z.string().optional(),
    to: z.string().optional(),
    query: z.string().optional(),
    log: z.string().optional(), // Selected log correlation ID
    status: z.enum(['error']).optional(), // Show failed requests only
})

const PAGE_SIZE = 500
const TIMELINE_KEY = 'evs.logs.timeline'

function logMs(log: RequestLog): number {
    const s = log.timestamp?.seconds
    if (!s) return 0
    return (typeof s === 'bigint' ? safeBigIntToNumber(s) : Number(s)) * 1000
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

    const customRange = useMemo(() => {
        if (search.from && search.to) {
            return {
                start: new Date(search.from),
                end: new Date(search.to)
            }
        }
        return null
    }, [search.from, search.to])

    // Auto-switch between live and paused mode based on time range
    // Only auto-switch when time range changes, not when user manually toggles
    const prevTimeRangeRef = useRef(timeRange)
    const prevCustomRangeRef = useRef(customRange)

    useEffect(() => {
        // Check if time range actually changed (not just mode toggle)
        const timeRangeChanged = prevTimeRangeRef.current !== timeRange
        const customRangeChanged = JSON.stringify(prevCustomRangeRef.current) !== JSON.stringify(customRange)

        if (timeRangeChanged || customRangeChanged) {
            const shouldBeLive = shouldBeLiveMode(timeRange, customRange)

            // Only navigate if there's a mismatch
            if (isLiveMode !== shouldBeLive) {
                navigate({
                    search: (prev) => ({
                        ...prev,
                        live: shouldBeLive ? 'true' : 'false'
                    }),
                    replace: true, // Use replace to avoid cluttering history
                })
            }

            // Update refs
            prevTimeRangeRef.current = timeRange
            prevCustomRangeRef.current = customRange
        }
    }, [timeRange, customRange, isLiveMode, navigate])

    // Calculate time range - for presets, round to nearest minute to ensure cache stability
    const { stableFrom, stableTo } = useMemo(() => {
        if (customRange) {
            // Custom range: use exact timestamps from URL
            return {
                stableFrom: customRange.start.toISOString(),
                stableTo: customRange.end.toISOString()
            }
        }

        // Preset range: round to nearest minute for cache stability across route switches
        const now = new Date()
        now.setSeconds(0, 0) // Round to minute
        const result = calculateTimeRange(timeRange, null)

        return {
            stableFrom: result.from,
            stableTo: now.toISOString() // Use rounded 'now' for consistent cache key
        }
    }, [timeRange, customRange])

    // Check if instance has any historical data (for empty state messaging)
    const { hasInstanceData } = useInstanceHasData('logs')

    // Use streaming query hook
    const { data: logs = [], isLoading, isFetching, refetch, fetchNextPage, isFetchingMore, hasMore } = useStreamingQuery<RequestLog>({
        queryKeyPrefix: 'logs',
        from: stableFrom,
        to: stableTo,
        isLiveMode,
        enableInfiniteScroll: true,
        pageSize: PAGE_SIZE,
        streamFn: async function* (signal, offset = 0, limit = PAGE_SIZE) {
            // Capture current values to avoid closure issues
            const currentFrom = stableFrom
            const currentTo = stableTo

            for await (const log of streamLogs({
                pageSize: limit,
                offset: offset,
                from: currentFrom,
                to: isLiveMode ? undefined : currentTo, // Don't send 'to' in live mode to enable tail loop
            }, { signal })) {
                if (log) {
                    yield log
                }
            }
        },
        getItemId: (log) => log.correlationId,
        getItemTimestamp: (log) => log.timestamp?.seconds ? (typeof log.timestamp.seconds === 'bigint' ? safeBigIntToNumber(log.timestamp.seconds) : Number(log.timestamp.seconds)) * 1000 : 0,
        queryOptions: {
            staleTime: isLiveMode ? 0 : 30000, // In live mode, always refetch; in historical mode, cache for 30s
        }
    })

    // Track newly arrived ids to highlight for a short time
    const initializedRef = useRef(false)
    const seenRef = useRef<Set<string>>(new Set())
    const addedAtRef = useRef<Map<string, number>>(new Map())
    const now = Date.now()

    // Reset tracking refs when time range or mode changes (prevents stale data)
    useEffect(() => {
        initializedRef.current = false
        seenRef.current.clear()
        addedAtRef.current.clear()
    }, [stableFrom, stableTo, isLiveMode])

    if (logs.length > 0) {
        if (!initializedRef.current) {
            for (const log of logs) {
                if (log.correlationId) seenRef.current.add(log.correlationId)
            }
            initializedRef.current = true
        } else {
            for (const log of logs) {
                if (log.correlationId && !seenRef.current.has(log.correlationId)) {
                    seenRef.current.add(log.correlationId)
                    addedAtRef.current.set(log.correlationId, now)
                }
            }
        }
    }

    const sortedLogs = useMemo(() => {
        const fromTime = new Date(stableFrom).getTime()
        const toTime = new Date(stableTo).getTime()

        return [...logs]
            .filter(log => {
                if (!log.timestamp?.seconds) return false
                const logTime = (typeof log.timestamp.seconds === 'bigint' ? safeBigIntToNumber(log.timestamp.seconds) : Number(log.timestamp.seconds)) * 1000
                if (isLiveMode) {
                    return logTime >= fromTime
                } else {
                    return logTime >= fromTime && logTime <= toTime
                }
            })
            .sort((a, b) => {
                const aTime = a.timestamp?.seconds ? (typeof a.timestamp.seconds === 'bigint' ? safeBigIntToNumber(a.timestamp.seconds) : Number(a.timestamp.seconds)) * 1000 : 0
                const bTime = b.timestamp?.seconds ? (typeof b.timestamp.seconds === 'bigint' ? safeBigIntToNumber(b.timestamp.seconds) : Number(b.timestamp.seconds)) * 1000 : 0
                return bTime - aTime
            })
    }, [logs, stableFrom, stableTo, isLiveMode])

    // Only show loading if we're fetching AND don't have any data (prevents flash with cached data)
    const showLoading = !isLiveMode && (isLoading || isFetching) && logs.length === 0

    const [timelineOpen, toggleTimeline] = useTimelinePreference(TIMELINE_KEY)
    const [rangeOpen, setRangeOpen] = useState(false)
    const clock = useNow(isLiveMode && timelineOpen)
    const errorsOnly = search.status === 'error'

    // Older logs in the window are still to load (the live tail never
    // reports the end, so a short first page counts as complete).
    const partial = hasMore && sortedLogs.length >= PAGE_SIZE

    const query = search.query?.trim().toLowerCase() ?? ''
    const matchingLogs = useMemo(() => {
        if (!query) return sortedLogs
        return sortedLogs.filter(log => [
            log.correlationId, log.traceId, log.spanId, log.provider, log.model,
            log.requestedModel, log.servedModel, log.commandType, log.status,
            log.severity, log.logEvent, log.requestText, log.responseText,
            ...Object.values(log.customColumns),
        ].some(value => value.toLowerCase().includes(query)))
    }, [sortedLogs, query])

    const updateQuery = useCallback((value: string) => {
        void navigate({ search: prev => ({ ...prev, query: value || undefined }), replace: true })
    }, [navigate])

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

    const visibleLogs = useMemo(
        () => (errorsOnly ? matchingLogs.filter((log) => log.status === 'error') : matchingLogs),
        [matchingLogs, errorsOnly],
    )

    const setSearch = (patch: Record<string, unknown>, replace = false) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }) as never, replace })
    const toggleLive = () =>
        setSearch(isLiveMode ? { live: 'false' } : { live: 'true', range: '15m', from: undefined, to: undefined })

    return (
        <div data-density="compact" className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <PageToolbar>
                <ToolbarSearch
                    label="Search logs"
                    placeholder="Search loaded logs…"
                    value={search.query ?? ''}
                    onChange={updateQuery}
                    className="w-full sm:max-w-md"
                />
            </PageToolbar>
            <PageTabsTrailing>
                <LogsViewControls
                    search={search as Record<string, unknown>}
                    navigate={(o) => navigate({ search: () => o.search as never, replace: o.replace })}
                    isLive={isLiveMode}
                    isLoading={isFetching && !isLiveMode}
                    onRefresh={() => refetch({ cancelRefetch: false })}
                    timelineOpen={timelineOpen}
                    onTimelineToggle={toggleTimeline}
                    rangeOpen={rangeOpen}
                    onRangeOpenChange={setRangeOpen}
                />
            </PageTabsTrailing>
            {timelineOpen && (
                <LogTimeline
                    points={points}
                    from={new Date(stableFrom).getTime()}
                    to={isLiveMode ? Math.max(clock, Date.now()) : new Date(stableTo).getTime()}
                    isLive={isLiveMode}
                    partial={partial}
                    onZoom={(r) =>
                        setSearch({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString(), live: 'false' })
                    }
                />
            )}
            <div className="flex-1 min-h-0 overflow-hidden flex flex-col">
                <LogsConsole
                    pageLogs={visibleLogs}
                    isLiveMode={isLiveMode}
                    isLoading={showLoading}
                    selectedLogId={search.log}
                    hasInstanceData={hasInstanceData}
                    searching={Boolean(query)}
                    // A filter that leaves few rows would page through the
                    // whole window on its own; while filtered, older logs
                    // load from the footer instead.
                    fetchNextPage={errorsOnly || query ? undefined : fetchNextPage}
                    isFetchingMore={isFetchingMore}
                />
            </div>
            {(sortedLogs.length > 0 || (!showLoading && hasInstanceData !== false)) && (
                <LogsSummary
                    total={matchingLogs.length}
                    failed={summary.failed}
                    p50={summary.p50}
                    partial={partial}
                    rangeText={rangePhrase(timeRange, search.from, search.to)}
                    isLive={isLiveMode}
                    errorsOnly={errorsOnly}
                    onRangeClick={() => setRangeOpen(true)}
                    onErrorsToggle={() => setSearch({ status: errorsOnly ? undefined : 'error' })}
                    onLiveToggle={toggleLive}
                    onLoadMore={errorsOnly || query ? fetchNextPage : undefined}
                    isFetchingMore={isFetchingMore}
                />
            )}
        </div>
    )
}
