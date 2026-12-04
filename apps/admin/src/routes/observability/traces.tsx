import { isSpanError } from '@/utils/span-status'
import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useEffect, useRef, useState } from 'react'
import { streamTraces } from '@/server/traces'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { TracesTable } from '@/components/traces/traces-table'
import { TraceSetupMenu } from '@/components/traces/trace-setup'
import { LogsViewControls, rangePhrase } from '@/components/logs/logs-view-controls'
import { LogTimeline } from '@/components/logs/log-timeline'
import { LogsSummary } from '@/components/logs/logs-summary'
import { EsqlFilterBar, useEsqlQuery } from '@/components/common/esql-filter-bar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { useNow, useTimelinePreference } from '@/hooks/use-timeline-preference'
import {
  TIME_RANGE_LABELS,
  calculateTimeRange,
  shouldBeLiveMode,
} from '@/lib/time-ranges'
import { ui } from '@everstack/ui'
import { safeBigIntToNumber } from '@/utils/trace-formatters'

const { TooltipProvider } = ui
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { timestampFromDate, create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { compileToClauses, parseEsql, type PresetId } from '@/utils/esql'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'

const TIMELINE_KEY = 'evs.traces.timeline'
const PAGE_SIZE = 100
const QUICK_FILTERS: PresetId[] = ['failed', 'slow', 'expensive', 'tool_error']

function traceMs(trace: Trace): number {
  const ts = trace.startTime
  if (!ts) return 0
  const seconds =
    typeof ts.seconds === 'bigint' ? safeBigIntToNumber(ts.seconds) : Number(ts.seconds || 0)
  return seconds * 1000 + Math.floor(Number(ts.nanos || 0) / 1_000_000)
}

function money(v: number): string {
  if (v <= 0) return '$0'
  if (v < 0.01) return `$${v.toFixed(4)}`
  return `$${v.toFixed(2)}`
}

// URL search params schema
const tracesSearchSchema = z.object({
  live: z.string().optional().default('true'),
  range: z
    .enum(
      Object.keys(TIME_RANGE_LABELS) as [TimeRangePreset, ...TimeRangePreset[]],
    )
    .optional()
    .default('15m'),
  from: z.string().optional(),
  to: z.string().optional(),
  queries: z.string().optional(), // JSON-encoded EVS query chips for the search bar
  q: z.string().optional(), // canonical ESQL string (source for Tier-2 span clauses)
  query: z.string().optional(),
  trace: z.string().optional(), // Selected trace ID
  span: z.string().optional(), // Selected span ID
  correlationId: z.string().optional(), // Filter by correlation_id
  panelCollapsed: z.string().optional(), // Left panel collapsed state
  treeExpanded: z.string().optional(), // Tree fully expanded state
  timeline: z.string().optional(), // Show classic timeline (waterfall-style) view
  graph: z.string().optional(), // Show agent trajectory graph view
  logs: z.string().optional(), // Show correlated OTLP logs for the trace
  // Multi-dimension filters (P0.3)
  statusCode: z.string().optional(), // OK, ERROR
  model: z.string().optional(),
  provider: z.string().optional(),
  userId: z.string().optional(),
  sessionId: z.string().optional(),
  threadId: z.string().optional(),
  environment: z.string().optional(),
  tags: z.string().optional(), // Comma-separated tags
  metadata: z.string().optional(), // Comma-separated "key=value" predicates
  minCost: z.string().optional(),
  maxCost: z.string().optional(),
  minDuration: z.string().optional(), // in ms
  maxDuration: z.string().optional(), // in ms
  showOperational: z.string().optional(), // 'true' to include operational/noise traces
})

export const Route = createFileRoute('/observability/traces')({
  component: Traces,
  validateSearch: tracesSearchSchema,
})

/** Tier-2 span clauses parsed from the canonical ESQL `?q=` param. */
function esqlSpanClauses(
  q: string | undefined,
): { scope: string; field: string; op: string; value: string }[] {
  if (!q) return []
  const parsed = parseEsql(q)
  if (!parsed.ok) return []
  return compileToClauses(parsed.query).clauses.map((c) => ({
    scope: c.scope,
    field: c.field,
    op: c.op,
    value: c.value,
  }))
}

function Traces() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()

  const isLiveMode = search.live === 'true'
  const timeRange = (search.range ||
    (search.from && search.to ? 'custom' : '15m')) as TimeRangePreset

  // Calculate custom range
  const customRange = useMemo(() => {
    if (search.from && search.to) {
      return {
        start: new Date(search.from),
        end: new Date(search.to),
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
    const customRangeChanged =
      JSON.stringify(prevCustomRangeRef.current) !== JSON.stringify(customRange)

    if (timeRangeChanged || customRangeChanged) {
      const shouldBeLive = shouldBeLiveMode(timeRange, customRange)

      // Only navigate if there's a mismatch
      if (isLiveMode !== shouldBeLive) {
        navigate({
          search: (prev) => ({
            ...prev,
            live: shouldBeLive ? 'true' : 'false',
          }),
          replace: true, // Use replace to avoid cluttering history
        })
      }

      // Update refs
      prevTimeRangeRef.current = timeRange
      prevCustomRangeRef.current = customRange
    }
  }, [timeRange, customRange, isLiveMode, navigate])

  // Real-time current time state for live mode (only for client-side filtering/display)
  const [currentTime, setCurrentTime] = useState(() => new Date())

  // Calculate stable time range for query key - for presets, round to nearest minute to ensure cache stability
  // This should NOT change in live mode to prevent query key changes and cancellations
  const { stableFrom, stableTo } = useMemo(() => {
    if (customRange) {
      // Custom range: use exact timestamps from URL
      return {
        stableFrom: customRange.start.toISOString(),
        stableTo: customRange.end.toISOString(),
      }
    }

    // Preset range: round to nearest minute for cache stability across route switches
    const now = new Date()
    now.setSeconds(0, 0) // Round to minute
    const result = calculateTimeRange(timeRange, null)

    return {
      stableFrom: result.from,
      stableTo: now.toISOString(), // Use rounded 'now' for consistent cache key
    }
  }, [timeRange, customRange])

  // Calculate dynamic time range for client-side filtering (uses currentTime in live mode)
  const { from, to } = useMemo(() => {
    if (customRange) {
      // Custom range: use exact timestamps from URL, or current time if live mode
      if (isLiveMode) {
        return {
          from: customRange.start.toISOString(),
          to: currentTime.toISOString(),
        }
      }
      return {
        from: customRange.start.toISOString(),
        to: customRange.end.toISOString(),
      }
    }

    // Preset range: use current time if live mode, otherwise calculate
    const now = isLiveMode ? currentTime : new Date()
    now.setSeconds(0, 0) // Round to minute
    const result = calculateTimeRange(timeRange, null)

    return {
      from: result.from,
      to: now.toISOString(),
    }
  }, [timeRange, customRange, isLiveMode, currentTime])

  // Check if instance has any historical data (for empty state messaging)
  const { hasInstanceData } = useInstanceHasData('traces')

  // Use streaming query hook
  // Use stableFrom/stableTo for query key to prevent cancellations in live mode
  // Memoize filter params for stable query key
  const filterParams = useMemo(
    () => ({
      statusCode: search.statusCode,
      model: search.model,
      provider: search.provider,
      userId: search.userId,
      sessionId: search.sessionId,
      threadId: search.threadId,
      query: search.query,
      environment: search.environment,
      tags: search.tags,
      metadata: search.metadata,
      minCost: search.minCost,
      maxCost: search.maxCost,
      minDuration: search.minDuration,
      maxDuration: search.maxDuration,
      showOperational: search.showOperational,
      q: search.q,
    }),
    [
      search.q,
      search.statusCode,
      search.model,
      search.provider,
      search.userId,
      search.sessionId,
      search.threadId,
      search.query,
      search.environment,
      search.tags,
      search.metadata,
      search.minCost,
      search.maxCost,
      search.minDuration,
      search.maxDuration,
      search.showOperational,
    ],
  )

  const {
    data: traces = [],
    isLoading,
    isFetching,
    error,
    refetch,
    fetchNextPage,
    hasMore,
    isFetchingMore,
  } = useStreamingQuery<Trace>({
    queryKeyPrefix: 'traces',
    from: stableFrom,
    to: stableTo,
    isLiveMode,
    enableInfiniteScroll: true,
    pageSize: PAGE_SIZE,
    queryKeyExtra: filterParams,
    streamFn: async function* (signal, offset = 0, limit = PAGE_SIZE) {
      // Always respect the specified time range
      // Don't pass correlationId to backend - we'll filter client-side to show all traces in range
      // For direct trace links, the TracesTable component uses getTrace() fallback
      // Capture current values to avoid closure issues
      const currentFrom = stableFrom
      const currentTo = stableTo

      const fromTime = timestampFromDate(new Date(currentFrom))
      const toTimestamp = isLiveMode
        ? undefined
        : timestampFromDate(new Date(currentTo))

      const request = create(ListTracesRequestSchema, {
        from: fromTime,
        to: toTimestamp,
        limit,
        offset,
        tenantId: '',
        model: search.model || '',
        provider: search.provider || '',
        statusCode: search.statusCode || '',
        correlationId: '', // Don't filter by correlationId - fetch all traces in range
        userId: search.userId || '',
        sessionId: search.sessionId || '',
        threadId: search.threadId || '',
        query: search.query || '',
        environment: search.environment || '',
        tags: search.tags
          ? search.tags
            .split(',')
            .map((t) => t.trim())
            .filter(Boolean)
          : [],
        metadata: search.metadata
          ? search.metadata
            .split(',')
            .map((m) => m.trim())
            .filter(Boolean)
          : [],
        minCost: search.minCost ? parseFloat(search.minCost) : undefined,
        maxCost: search.maxCost ? parseFloat(search.maxCost) : undefined,
        minDurationNs: search.minDuration
          ? BigInt(Math.round(parseFloat(search.minDuration) * 1_000_000))
          : undefined,
        maxDurationNs: search.maxDuration
          ? BigInt(Math.round(parseFloat(search.maxDuration) * 1_000_000))
          : undefined,
        includeOperational: search.showOperational === 'true',
        filters: esqlSpanClauses(search.q),
      })

      for await (const trace of streamTraces(request, { signal })) {
        if (trace) {
          yield trace
        }
      }
    },
    getItemId: (trace) => trace.traceId,
    getItemTimestamp: (trace) => {
      if (!trace.startTime) return 0
      // Convert protobuf timestamp to milliseconds
      const seconds =
        typeof trace.startTime.seconds === 'bigint'
          ? safeBigIntToNumber(trace.startTime.seconds)
          : Number(trace.startTime.seconds || 0)
      const nanos =
        typeof trace.startTime.nanos === 'bigint'
          ? safeBigIntToNumber(trace.startTime.nanos)
          : Number(trace.startTime.nanos || 0)
      return seconds * 1000 + Math.floor(nanos / 1000000)
    },
    queryOptions: {
      staleTime: isLiveMode ? 0 : 30000,
    },
  })

  // Update current time only when new traces arrive in live mode
  useEffect(() => {
    if (!isLiveMode || traces.length === 0) return

    // Update to current time only once per new trace batch
    setCurrentTime(new Date())
  }, [traces.length, isLiveMode])

  // Client-side sorting + time filtering
  const sortedTraces = useMemo(() => {
    const fromTime = new Date(from).getTime()
    const toTime = new Date(to).getTime()

    // Helper to convert Timestamp to milliseconds
    const timestampToMs = (ts: any): number => {
      if (!ts) return 0
      if (typeof ts.toDate === 'function') return ts.toDate().getTime()
      if (ts.seconds !== undefined) {
        // Protobuf timestamp with seconds and nanos
        const seconds =
          typeof ts.seconds === 'bigint'
            ? safeBigIntToNumber(ts.seconds)
            : Number(ts.seconds || 0)
        const nanos =
          typeof ts.nanos === 'bigint'
            ? safeBigIntToNumber(ts.nanos)
            : Number(ts.nanos || 0)
        return seconds * 1000 + Math.floor(nanos / 1000000)
      }
      return new Date(ts).getTime()
    }

    return [...traces]
      .filter((trace) => {
        if (!trace.startTime) return false
        const traceTime = timestampToMs(trace.startTime)

        // In live mode, only filter by 'from' to allow new traces to appear
        // In paused mode, filter by both 'from' and 'to' to prevent stale data
        if (isLiveMode) {
          return traceTime >= fromTime
        } else {
          return traceTime >= fromTime && traceTime <= toTime
        }
      })
      .sort((a, b) => {
        const aTime = timestampToMs(a.startTime)
        const bTime = timestampToMs(b.startTime)
        return bTime - aTime
      })
  }, [traces, from, to, isLiveMode])

  // Auto-select matching trace when correlationId is provided
  // We need to fetch the trace separately since we don't filter by correlationId in the main query
  useEffect(() => {
    if (search.correlationId && !search.trace && !isLoading) {
      // Make a separate request to find the trace by correlationId
      const findTraceByCorrelationId = async () => {
        try {
          const fromTime = timestampFromDate(new Date(stableFrom))
          const toTime = timestampFromDate(new Date(stableTo))
          const request = create(ListTracesRequestSchema, {
            from: fromTime,
            to: toTime,
            limit: 1,
            offset: 0,
            tenantId: '',
            model: '',
            provider: '',
            statusCode: '',
            correlationId: search.correlationId || '',
            includeOperational: true, // direct lookup: never hide the target
          })

          // Get just the first trace that matches
          for await (const trace of streamTraces(request)) {
            if (trace?.traceId) {
              navigate({
                search: (prev) => ({
                  ...prev,
                  trace: trace.traceId,
                  correlationId: undefined, // Clear correlationId to prevent re-fetching
                }),
                replace: true,
              })
              break
            }
          }
        } catch (error) {
          console.error('Error finding trace by correlationId:', error)
        }
      }

      findTraceByCorrelationId()
    }
  }, [
    search.correlationId,
    search.trace,
    isLoading,
    navigate,
    stableFrom,
    stableTo,
  ])

  // Only show loading if we're fetching AND don't have any data (prevents flash with cached data)
  // Also ensure we don't show loading if we have cached data or if we're in live mode
  const showLoading =
    !isLiveMode && (isLoading || isFetching) && traces.length === 0

  const [timelineOpen, toggleTimeline] = useTimelinePreference(TIMELINE_KEY)
  const [rangeOpen, setRangeOpen] = useState(false)
  const clock = useNow(isLiveMode && timelineOpen)
  const { committed, apply, hasPreset, togglePreset } = useEsqlQuery(
    search as Record<string, unknown>,
    navigate,
  )
  const filterCount = committed.nodes.length
  // Older traces in the window are still to load (the live tail never
  // reports the end, so a short first page counts as complete).
  const partial = hasMore && sortedTraces.length >= PAGE_SIZE

  const summary = useMemo(() => {
    let failed = 0
    let spent = 0
    const durations: number[] = []
    for (const trace of sortedTraces) {
      if (isSpanError(trace.status)) failed++
      spent += trace.totalCost || 0
      const ms = Number(trace.totalDuration) / 1_000_000
      if (ms > 0) durations.push(ms)
    }
    durations.sort((a, b) => a - b)
    const p50 = durations.length
      ? durations[Math.floor((durations.length - 1) / 2)]
      : null
    return { failed, spent, p50 }
  }, [sortedTraces])

  const points = useMemo(
    () =>
      sortedTraces.map((trace) => ({
        t: traceMs(trace),
        error: isSpanError(trace.status),
      })),
    [sortedTraces],
  )

  const setSearch = (patch: Record<string, unknown>) =>
    navigate({ search: (prev) => ({ ...prev, ...patch }) as never })
  const toggleLive = () =>
    setSearch(
      isLiveMode
        ? { live: 'false' }
        : { live: 'true', range: '15m', from: undefined, to: undefined },
    )

  // AI-written filters may map words onto the model and provider ids of the
  // loaded traces. Only those typed columns: never users, sessions, tags,
  // names, metadata or content. Read at generate time, so a ref keeps it fresh.
  const tracesRef = useRef(traces)
  tracesRef.current = traces
  const aiFilters = useMemo(
    () => ({
      context: () => ({
        models: tracesRef.current.flatMap((t) => [t.requestedModel, t.servedModel, t.llmModel]),
        providers: tracesRef.current.map((t) => t.provider),
      }),
    }),
    [],
  )

  return (
    <TooltipProvider>
      <div
        data-density="compact"
        className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden"
      >
        <PageTabsTrailing>
          <LogsViewControls
            search={search as Record<string, unknown>}
            navigate={(o) =>
              navigate({ search: () => o.search as never, replace: o.replace })
            }
            isLive={isLiveMode}
            isLoading={isFetching && !isLiveMode}
            onRefresh={() => refetch({ cancelRefetch: false })}
            timelineOpen={timelineOpen}
            onTimelineToggle={toggleTimeline}
            rangeOpen={rangeOpen}
            onRangeOpenChange={setRangeOpen}
            path="/observability/traces"
            tools={<TraceSetupMenu />}
            summary={[
              isLiveMode ? 'Live' : 'Paused',
              rangePhrase(timeRange, search.from, search.to),
              ...(filterCount > 0
                ? [`${filterCount} ${filterCount === 1 ? 'filter' : 'filters'}`]
                : []),
            ]}
          />
        </PageTabsTrailing>
        <EsqlFilterBar
          variant="row"
          search={search as Record<string, unknown>}
          navigate={navigate}
          placeholder="Filter traces: status:error, duration>2s, model:gpt-4o, or any text"
          quickFilters={QUICK_FILTERS}
          aiFilters={aiFilters}
        />
        {timelineOpen && (
          <LogTimeline
            noun={['trace', 'traces']}
            points={points}
            from={new Date(stableFrom).getTime()}
            to={
              isLiveMode
                ? Math.max(clock, Date.now())
                : new Date(stableTo).getTime()
            }
            isLive={isLiveMode}
            partial={partial}
            onZoom={(r) =>
              setSearch({
                range: 'custom',
                from: r.start.toISOString(),
                to: r.end.toISOString(),
                live: 'false',
              })
            }
          />
        )}
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          <TracesTable
            pageTraces={sortedTraces}
            isLiveMode={isLiveMode}
            isLoading={showLoading}
            selectedTraceId={search.trace}
            hasInstanceData={hasInstanceData}
            fetchNextPage={fetchNextPage}
            hasMore={hasMore}
            isFetchingMore={isFetchingMore}
            error={error}
          />
        </div>
        {(sortedTraces.length > 0 || !showLoading) &&
          hasInstanceData !== false && (
            <LogsSummary
              noun={['trace', 'traces']}
              total={sortedTraces.length}
              failed={summary.failed}
              p50={summary.p50}
              spent={summary.spent > 0 ? money(summary.spent) : undefined}
              partial={partial}
              rangeText={rangePhrase(timeRange, search.from, search.to)}
              isLive={isLiveMode}
              errorsOnly={hasPreset('failed')}
              filterCount={filterCount}
              onClearFilters={() => apply('')}
              onRangeClick={() => setRangeOpen(true)}
              onErrorsToggle={() => togglePreset('failed')}
              onLiveToggle={toggleLive}
            />
          )}
      </div>
    </TooltipProvider>
  )
}
