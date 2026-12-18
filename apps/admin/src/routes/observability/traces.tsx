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
import { formatTraceCost, summarizeTracePrices } from '@/utils/trace-price'
import { EsqlFilterBar, useEsqlQuery } from '@/components/common/esql-filter-bar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { useNow, useTimelinePreference } from '@/hooks/use-timeline-preference'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import { ui } from '@everstack/ui'
import { timestampMs, useObservabilityRange } from '@/hooks/use-observability-range'

const { TooltipProvider } = ui
import { z } from 'zod'
import type { TimeRangePreset } from '@/stores/logs-store'
import { timestampFromDate, create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { traceListFilters } from '@/utils/esql/list-filters'
import type { PresetId } from '@/utils/esql'
import { useStreamingQuery } from '@/hooks/use-streaming-query'
import { useInstanceHasData } from '@/hooks/use-instance-has-data'

const TIMELINE_KEY = 'evs.traces.timeline'
const PAGE_SIZE = 100
const QUICK_FILTERS: PresetId[] = ['failed', 'slow', 'expensive', 'tool_error']

function traceMs(trace: Trace): number {
  return timestampMs(trace.startTime)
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

function Traces() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()

  const isLiveMode = search.live === 'true'
  const timeRange = (search.range ||
    (search.from && search.to ? 'custom' : '15m')) as TimeRangePreset

  const { stableFrom, stableTo, from, to, refresh } = useObservabilityRange(
    timeRange,
    isLiveMode,
    search.from,
    search.to,
  )
  const { hasInstanceData } = useInstanceHasData('traces')
  const filterParams = useMemo(() => traceListFilters(search), [search])

  const {
    data: traces = [],
    isLoading,
    isFetching,
    error,
    refetch,
    fetchNextPage,
    pageError,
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
      if (filterParams.error) throw new Error(filterParams.error)
      const request = create(ListTracesRequestSchema, {
        ...filterParams.fields,
        from: timestampFromDate(new Date(stableFrom)),
        to: isLiveMode ? undefined : timestampFromDate(new Date(stableTo)),
        limit,
        offset,
        minDurationNs:
          filterParams.minDurationNs == null
            ? undefined
            : BigInt(filterParams.minDurationNs),
        maxDurationNs:
          filterParams.maxDurationNs == null
            ? undefined
            : BigInt(filterParams.maxDurationNs),
      })

      for await (const trace of streamTraces(request, { signal })) {
        if (trace) {
          yield trace
        }
      }
    },
    getItemId: (trace) => trace.traceId,
    getItemTimestamp: (trace) => timestampMs(trace.startTime),
    queryOptions: {
      staleTime: isLiveMode ? 0 : 30000,
    },
  })

  const sortedTraces = useMemo(() => {
    const start = Date.parse(from)
    const end = Date.parse(to)
    return traces
      .filter((trace) => {
        const time = timestampMs(trace.startTime)
        return time >= start && (isLiveMode || time <= end)
      })
      .sort((a, b) => timestampMs(b.startTime) - timestampMs(a.startTime))
  }, [traces, from, to, isLiveMode])

  // Auto-select matching trace when correlationId is provided
  // We need to fetch the trace separately since we don't filter by correlationId in the main query
  useEffect(() => {
    if (!search.q && search.correlationId && !search.trace && !isLoading) {
      const controller = new AbortController()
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
          for await (const trace of streamTraces(request, {
            signal: controller.signal,
          })) {
            if (trace?.traceId && !controller.signal.aborted) {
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
          if (!controller.signal.aborted)
            console.error('Error finding trace by correlationId:', error)
        }
      }

      void findTraceByCorrelationId()
      return () => controller.abort()
    }
  }, [
    search.q,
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
    const durations: number[] = []
    for (const trace of sortedTraces) {
      if (isSpanError(trace.status)) failed++
      const ms = Number(trace.totalDuration) / 1_000_000
      if (ms > 0) durations.push(ms)
    }
    durations.sort((a, b) => a - b)
    const p50 = durations.length
      ? durations[Math.floor((durations.length - 1) / 2)]
      : null
    const price = summarizeTracePrices(sortedTraces)
    const estimatedCost = price.amount == null
      ? price.status === 'unpriced' ? 'cost unavailable' : undefined
      : `${formatTraceCost(price.amount)} ${price.status === 'partial' ? 'known subtotal' : 'estimated cost'}`
    return { failed, estimatedCost, p50 }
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
            onRefresh={() => refresh(refetch)}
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
          quickFilters={QUICK_FILTERS}
          aiFilters={aiFilters}
        />
        {timelineOpen && (
          <LogTimeline
            noun={['trace', 'traces']}
            points={points}
            from={Date.parse(from)}
            to={
              isLiveMode
                ? Math.max(clock, Date.now())
                : Date.parse(to)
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
          {(pageError || (error && sortedTraces.length > 0)) && (
            <div role="alert" className="px-3 py-2 text-sm text-rose-400">
              {pageError
                ? 'Could not load older traces.'
                : 'Could not load traces.'}{' '}
              <button
                className="underline"
                onClick={() => (pageError ? fetchNextPage() : refetch())}
              >
                Retry
              </button>
            </div>
          )}
          <TracesTable
            onRetry={() => refetch({ cancelRefetch: false })}
            pageTraces={sortedTraces}
            isLiveMode={isLiveMode}
            isLoading={showLoading}
            selectedTraceId={search.trace}
            hasInstanceData={hasInstanceData}
            fetchNextPage={pageError ? undefined : fetchNextPage}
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
              estimatedCost={summary.estimatedCost}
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
