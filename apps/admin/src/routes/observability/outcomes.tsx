import { replayMask } from '@/lib/replay-privacy'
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
import { downloadText } from '@/components/observability/outcomes/outcomes-export'
import { OverviewTab } from '@/components/observability/outcomes/overview-tab'
import { TrendsTab } from '@/components/observability/outcomes/trends-tab'
import { ScoreExplorerTab, ScoreExplorerControls } from '@/components/observability/outcomes/score-explorer-tab'
import {
  CATEGORY_ORDER,
  buildScoreRows,
  scoreRowsCsv,
  toNumber,
} from '@/components/observability/outcomes/scores'
import { GRANULARITY_LABELS } from '@/components/observability/metrics/buckets'
import {
  OUTCOME_GRANULARITIES,
  allowedOutcomeGranularities,
  resolveOutcomeGranularity,
  tracesSearch,
  type OutcomeGranularity,
} from '@/components/observability/outcomes/window'
import { Download } from 'lucide-react'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { FilterMenu, OverflowMenu, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import { ObservabilityTimeControls } from '@/components/observability/time-scope'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const { TooltipProvider } = ui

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

/** What the page remembers between visits: its view, window and agent. */
const MEMORY_KEYS = ['tab', 'range', 'granularity', 'compare', 'agent'] as const

export const Route = createFileRoute('/observability/outcomes')({
  component: OutcomesPage,
  validateSearch: outcomesSearchSchema,
  beforeLoad: restorePageMemory('outcomes', MEMORY_KEYS, (s) => outcomesSearchSchema.safeParse(s).success),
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

  // An unset agent is "all"; remember only a chosen one.
  useRememberPage('outcomes', { ...search, agent: agentId }, MEMORY_KEYS)

  const { data: agents = [], isPending: agentsPending } = useAgents({ limit: 200 })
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

  const filterDimensions: FilterDimension[] = [
    {
      key: 'agent',
      label: 'Agent',
      value: agentId,
      options: agentOptions.map((a) => ({ value: a.id, label: a.label })),
      loading: agentsPending,
      onChange: (value) => updateSearch({ agent: value ?? 'all', score: undefined }),
    },
  ]

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">

      <PageToolbar>
        <PageViews
          label="Outcomes views"
          value={tab}
          tabs={TABS.map((t) => ({ key: t, label: TAB_LABELS[t] }))}
          onChange={(value) => updateSearch({ tab: value })}
        />
      </PageToolbar>
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {tab === 'scores' && valueState === 'ready' && !empty ? (
            <ScoreExplorerControls
              rows={rows}
              search={search.q ?? ''}
              category={search.category as Parameters<typeof ScoreExplorerTab>[0]['category']}
              sort={search.sort}
              onSearchChange={(value) => updateSearch({ q: value || undefined })}
              onCategoryChange={(value) => updateSearch({ category: value })}
              onSortChange={(value) => updateSearch({ sort: value })}
              dimensions={filterDimensions}
              onClearAll={() => updateSearch({ agent: 'all', category: 'all', score: undefined })}
            />
          ) : (
            <FilterMenu compact dimensions={filterDimensions} />
          )}

          <TooltipProvider>
            <div
              className={
                tab === 'scores' ? 'contents max-sm:[&_button]:max-w-28 max-sm:[&_button>span]:truncate' : 'contents'
              }
            >
              <ObservabilityTimeControls<OutcomeGranularity>
                range={search.range}
                from={search.from}
                to={search.to}
                onRangeChange={(range) => updateSearch({ range, from: undefined, to: undefined, granularity: undefined })}
                onCustomRangeChange={(range) =>
                  updateSearch({
                    range: 'custom',
                    from: range.start.toISOString(),
                    to: range.end.toISOString(),
                    granularity: undefined,
                  })
                }
                granularity={{
                  value: granularity,
                  options: granularityOptions.map((g) => ({ value: g, label: GRANULARITY_LABELS[g] })),
                  onChange: (value) => updateSearch({ granularity: value }),
                }}
                compare={{
                  value: compare,
                  hint: 'Overlay the previous period on charts. Values always compare.',
                  onChange: (value) => updateSearch({ compare: value ? 'true' : 'false' }),
                }}
                updatedAt={summary.dataUpdatedAt || undefined}
                isFetching={summary.isFetching}
                onRefresh={refresh}
              />
            </div>
          </TooltipProvider>
          <OverflowMenu
            actions={[
              {
                key: 'csv',
                label: 'Export scores as CSV',
                icon: <Download />,
                disabled: !data,
                onSelect: () => exportData('csv'),
              },
              {
                key: 'json',
                label: 'Export JSON',
                icon: <Download />,
                disabled: !data,
                onSelect: () => exportData('json'),
              },
            ]}
          />
        </div>
      </PageTabsTrailing>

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
              onSelect={(name) => updateSearch({ score: name })}
            />
          )}
        </div>
      </TooltipProvider>
    </div>
  )
}
