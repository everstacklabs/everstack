import { useCallback, useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useOutcomeSummary, useOutcomesClock } from '@/hooks/observability/use-outcomes'
import {
  DEFAULT_RANGE,
  RANGE_KEYS,
  liveStepMs,
  presetMs,
  resolveWindow,
  windowMs,
} from '@/components/observability/metrics/time-window'
import {
  OutcomesEmpty,
  OutcomesError,
  SkeletonGrid,
  type OutcomesContext,
  type ValueState,
} from '@/components/observability/outcomes/outcome-ui'
import {
  AgentFilter,
  OutcomesControls,
  downloadText,
} from '@/components/observability/outcomes/outcomes-toolbar'
import { OverviewTab } from '@/components/observability/outcomes/overview-tab'
import { TrendsTab } from '@/components/observability/outcomes/trends-tab'
import { ScoreExplorerTab } from '@/components/observability/outcomes/score-explorer-tab'
import {
  CATEGORY_ORDER,
  buildScoreRows,
  scoreRowsCsv,
  toNumber,
} from '@/components/observability/outcomes/scores'
import {
  OUTCOME_GRANULARITIES,
  allowedOutcomeGranularities,
  resolveOutcomeGranularity,
  tracesSearch,
  type OutcomeGranularity,
} from '@/components/observability/outcomes/window'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsList, TabsTrigger, TooltipProvider } = ui

const TABS = ['overview', 'trends', 'scores'] as const
type OutcomesTab = (typeof TABS)[number]

const TAB_LABELS: Record<OutcomesTab, string> = {
  overview: 'Overview',
  trends: 'Trends',
  scores: 'Score explorer',
}

// .catch keeps old links (?range=90d, ?status=watch) loading with defaults.
const outcomesSearchSchema = z.object({
  tab: z.enum(TABS).optional().default('overview').catch('overview'),
  range: z.enum(RANGE_KEYS).optional().default(DEFAULT_RANGE).catch(DEFAULT_RANGE),
  from: z.string().optional(),
  to: z.string().optional(),
  agent: z.string().optional().default('all'),
  granularity: z.enum(OUTCOME_GRANULARITIES).optional().catch(undefined),
  compare: z.string().optional().default('false'),
  // Score explorer
  q: z.string().optional(),
  category: z
    .enum(['all', ...CATEGORY_ORDER] as [string, ...string[]])
    .optional()
    .default('all')
    .catch('all'),
  sort: z.enum(['change', 'name', 'runs']).optional().default('change').catch('change'),
  score: z.string().optional(),
})

type OutcomesSearch = z.infer<typeof outcomesSearchSchema>

export const Route = createFileRoute('/observability/outcomes')({
  component: OutcomesPage,
  validateSearch: outcomesSearchSchema,
})

function OutcomesPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const navigateAny = useNavigate()
  const tab = search.tab
  const agentId = search.agent !== 'all' ? search.agent : undefined
  const compare = search.compare === 'true'

  const updateSearch = useCallback(
    (patch: Partial<OutcomesSearch>) =>
      navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  )

  const isCustom = search.range === 'custom' && !!search.from && !!search.to
  const { now, refresh } = useOutcomesClock(!isCustom, liveStepMs(presetMs(search.range)))
  const window_ = useMemo(
    () => resolveWindow(search.range, search.from, search.to, now),
    [search.range, search.from, search.to, now],
  )
  const rangeMs = windowMs(window_)
  const granularity = resolveOutcomeGranularity(search.granularity, rangeMs)
  const granularityOptions = useMemo(() => allowedOutcomeGranularities(rangeMs), [rangeMs])

  const { data: agents = [] } = useAgents({ limit: 200 })
  const agentOptions = useMemo(() => {
    const list = agents.map((a) => ({ id: a.id, label: a.name || a.id }))
    // An agent from the URL stays selectable even when it is not registered.
    if (agentId && !list.some((a) => a.id === agentId)) list.push({ id: agentId, label: agentId })
    return list
  }, [agents, agentId])
  const agentName = agentId ? agents.find((a) => a.id === agentId)?.name || undefined : undefined

  const summary = useOutcomeSummary({ start: window_.start, end: window_.end }, agentId)
  const data = summary.data
  const rows = useMemo(
    () => (data ? buildScoreRows(data.current.scores, data.previous.scores) : []),
    [data],
  )

  const openTraces = useCallback(
    (range?: { start: string; end: string }) => {
      navigateAny({
        to: '/observability/traces',
        search: tracesSearch({
          start: range?.start ?? window_.start,
          end: range?.end ?? window_.end,
          agentName,
        }),
      })
    },
    [navigateAny, window_.start, window_.end, agentName],
  )

  // Opening a score from another tab adds a history entry, so Back returns.
  const openScore = useCallback(
    (name: string) => navigate({ search: (prev) => ({ ...prev, tab: 'scores', score: name }) }),
    [navigate],
  )

  const ctx: OutcomesContext = useMemo(
    () => ({
      window: { start: window_.start, end: window_.end },
      agentId,
      agentName,
      granularity,
      compare,
      nowMs: now,
      openTraces,
      openScore,
    }),
    [window_.start, window_.end, agentId, agentName, granularity, compare, now, openTraces, openScore],
  )

  const valueState: ValueState = data ? 'ready' : summary.isError ? 'error' : 'loading'
  const retry = () => void summary.refetch()
  // Placeholder data belongs to the previous window: an empty 15m window must
  // not keep saying "no scores" while a longer range loads.
  const empty =
    !!data &&
    !summary.isPlaceholderData &&
    toNumber(data.current.dashboard?.totalEvaluations) === 0 &&
    data.current.scores.length === 0

  const exportData = (format: 'csv' | 'json') => {
    if (!data) return
    const stamp = new Date().toISOString().replace(/[:.]/g, '-')
    if (format === 'csv') {
      downloadText(`outcome-scores-${stamp}.csv`, scoreRowsCsv(rows), 'text/csv')
      return
    }
    const payload = { window: data.window, agentId: agentId ?? null, current: data.current, previous: data.previous }
    downloadText(
      `outcomes-${stamp}.json`,
      // int64 proto fields are bigint, which JSON.stringify rejects.
      JSON.stringify(payload, (_k, v: unknown) => (typeof v === 'bigint' ? v.toString() : v), 2),
      'application/json',
    )
  }

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
        <PageToolbar>
          <div className="flex min-w-0 flex-1 items-center justify-between gap-3">
          <Tabs
            value={tab}
            onValueChange={(value) => updateSearch({ tab: value as OutcomesTab })}
            className="w-auto"
          >
            <TabsList className="h-auto w-fit gap-1 rounded border border-brand-main-600 bg-brand-main-800/50 p-1">
              {TABS.map((t) => (
                <TabsTrigger
                  key={t}
                  value={t}
                  className="relative flex items-center gap-2 py-1 text-brand-secondary-100 transition-colors hover:text-white data-[state=active]:border-brand-secondary-500/30 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 light:hover:text-brand-main-50"
                >
                  {TAB_LABELS[t]}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
          <OutcomesControls
            timeRange={search.range}
            from={search.from}
            to={search.to}
            granularity={granularity}
            granularityOptions={granularityOptions}
            compare={compare}
            lastUpdatedAt={summary.dataUpdatedAt || undefined}
            canExport={!!data}
            onTimeRangeChange={(value) =>
              updateSearch({
                range: value as OutcomesSearch['range'],
                from: undefined,
                to: undefined,
                granularity: undefined,
              })
            }
            onCustomRangeChange={(range) =>
              updateSearch({
                range: 'custom',
                from: range.start.toISOString(),
                to: range.end.toISOString(),
                granularity: undefined,
              })
            }
            onGranularityChange={(value: OutcomeGranularity) => updateSearch({ granularity: value })}
            onCompareChange={(value) => updateSearch({ compare: value ? 'true' : 'false' })}
            onRefresh={refresh}
            onExport={exportData}
          />
        </div>
        </PageToolbar>
        <div className="shrink-0 space-y-2 border-b border-brand-main-700 bg-brand-main-900/50 px-4 py-2">
        <div className="flex items-center justify-between gap-3">
          <AgentFilter
            value={search.agent}
            options={agentOptions}
            onChange={(value) => updateSearch({ agent: value, score: undefined })}
          />
          {summary.dataUpdatedAt > 0 && (
            <span className="shrink-0 text-xs text-white/35 light:text-black/35">
              Updated {new Date(summary.dataUpdatedAt).toLocaleTimeString()}
            </span>
          )}
        </div>
      </div>

      <TooltipProvider>
        <div className="min-h-0 flex-1 overflow-y-auto">
          {valueState === 'error' ? (
            <OutcomesError onRetry={retry} />
          ) : empty ? (
            <OutcomesEmpty
              agentLabel={agentId ? (agentName ?? agentId) : undefined}
              previousRuns={toNumber(data?.previous.dashboard?.totalEvaluations)}
              onClearAgent={() => updateSearch({ agent: 'all' })}
            />
          ) : tab === 'overview' ? (
            <OverviewTab ctx={ctx} summary={data} valueState={valueState} rows={rows} onRetry={retry} />
          ) : valueState === 'loading' ? (
            <SkeletonGrid count={6} height={220} />
          ) : tab === 'trends' ? (
            <TrendsTab ctx={ctx} rows={rows} valueState={valueState} onRetry={retry} />
          ) : (
            <ScoreExplorerTab
              ctx={ctx}
              rows={rows}
              search={search.q ?? ''}
              category={search.category as Parameters<typeof ScoreExplorerTab>[0]['category']}
              sort={search.sort}
              selected={search.score}
              onSearchChange={(value) => updateSearch({ q: value || undefined })}
              onCategoryChange={(value) => updateSearch({ category: value })}
              onSortChange={(value) => updateSearch({ sort: value })}
              onSelect={(name) => updateSearch({ score: name })}
            />
          )}
        </div>
      </TooltipProvider>
    </div>
  )
}
