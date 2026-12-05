import { useCallback, useMemo, useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useDimensionValues,
  useMetricsClock,
  useMetricsDashboard,
  type MetricsQueryFilters,
} from '@/hooks/observability/use-metrics'
import { useProviderKeyNames } from '@/hooks/observability/use-provider-key-names'
import { MetricsBoard } from '@/components/observability/metrics/metrics-board'
import { MetricsToolbar } from '@/components/observability/metrics/metrics-toolbar'
import { DashboardsMenu } from '@/components/observability/metrics/dashboards-menu'
import { CustomDashboardView } from '@/components/observability/metrics/custom-dashboard-view'
import {
  type FilterDimension,
  type TraceLinkParams,
  type WidgetContext,
} from '@/components/observability/metrics/metric-widget'
import {
  GRANULARITIES,
  allowedGranularities,
  resolveGranularity,
} from '@/components/observability/metrics/buckets'
import {
  DEFAULT_RANGE,
  RANGE_KEYS,
  liveStepMs,
  presetMs,
  resolveWindow,
  windowMs,
} from '@/components/observability/metrics/time-window'
import {
  TAB_LABELS,
  TAB_WIDGETS,
  WIDGET_VISIBILITY_KEY,
  isWidgetVisible,
  parseWidgetVisibility,
  type MetricsTab,
  type WidgetVisibility,
} from '@/components/observability/metrics/widgets'
import {
  REQUEST_KINDS,
  type RequestKind,
} from '@/components/observability/metrics/catalog'

function isRequestKind(value: string): value is RequestKind {
  return (REQUEST_KINDS as readonly string[]).includes(value)
}
import { ui } from '@everstack/ui'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsList, TabsTrigger } = ui

const TABS = ['overview', 'requests', 'performance', 'costs'] as const

// .catch keeps old links (for example ?range=90d, which raw data no longer
// covers) loading with a default instead of failing validation.
const metricsSearchSchema = z.object({
  tab: z.enum(TABS).optional().default('overview').catch('overview'),
  range: z
    .enum(RANGE_KEYS)
    .optional()
    .default(DEFAULT_RANGE)
    .catch(DEFAULT_RANGE),
  from: z.string().optional(),
  to: z.string().optional(),
  env: z.string().optional(),
  kind: z.enum(REQUEST_KINDS).optional(),
  model: z.string().optional(),
  provider: z.string().optional(),
  granularity: z.enum(GRANULARITIES).optional().catch(undefined),
  compare: z.string().optional().default('false'),
  /** A custom dashboard id; when set it replaces the built-in tab. */
  dashboard: z.string().optional(),
})

export const Route = createFileRoute('/observability/metrics')({
  component: MetricsDashboardPage,
  validateSearch: metricsSearchSchema,
})

function MetricsDashboardPage() {
  const gate = useFeatureGate(FeatureKey.ADVANCED_ANALYTICS)

  if (gate.isBlocked) {
    return (
      <FeatureGateBanner
        featureName="Advanced Analytics"
        description="Enhanced usage analytics and deep insights for your AI gateway."
        requiredTier="Pro"
        upgradeUrl={gate.upgradeUrl}
        isCE={gate.isCE}
      />
    )
  }

  return <MetricsDashboardPageContent />
}

function readVisibility(): WidgetVisibility {
  if (typeof window === 'undefined') return {}
  try {
    return parseWidgetVisibility(
      window.localStorage.getItem(WIDGET_VISIBILITY_KEY),
    )
  } catch {
    return {}
  }
}

/** Keeps the current selection selectable even if it is not in the top values. */
function withSelected(
  options: string[] | undefined,
  selected: string,
): string[] {
  const list = options ?? []
  return selected !== 'all' && !list.includes(selected)
    ? [...list, selected].sort()
    : list
}

function MetricsDashboardPageContent() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const navigateAny = useNavigate()
  const queryClient = useQueryClient()
  const timeRange = search.range
  const model = search.model ?? 'all'
  const provider = search.provider ?? 'all'
  const environment = search.env ?? 'all'
  const kind = search.kind ?? 'all'
  const activeTab = search.tab
  const compare = search.compare === 'true'
  const dashboardId = search.dashboard || undefined
  // Only for the upgrade link: whether dashboards can be created is the
  // server's can_create, since this check unlocks everything on Cloud.
  const dashboardsGate = useFeatureGate(FeatureKey.CUSTOM_DASHBOARDS)
  const [visibility, setVisibility] = useState<WidgetVisibility>(readVisibility)

  const updateSearch = useCallback(
    (patch: Partial<z.infer<typeof metricsSearchSchema>>) => {
      navigate({
        search: (prev) => ({ ...prev, ...patch }),
        replace: true,
      })
    },
    [navigate],
  )

  // Opening a dashboard adds a history entry so Back returns to where the
  // user was. Leaving one after a delete or unshare replaces it, so Back does
  // not land on a dashboard that is gone.
  const openDashboard = useCallback(
    (id: string) => navigate({ search: (prev) => ({ ...prev, dashboard: id }) }),
    [navigate],
  )
  const leaveDashboard = useCallback(
    () => navigate({ search: (prev) => ({ ...prev, dashboard: undefined }), replace: true }),
    [navigate],
  )

  const isCustom = timeRange === 'custom' && !!search.from && !!search.to
  const { now, refresh } = useMetricsClock(
    !isCustom,
    liveStepMs(presetMs(timeRange)),
  )
  const window_ = useMemo(
    () => resolveWindow(timeRange, search.from, search.to, now),
    [timeRange, search.from, search.to, now],
  )
  const rangeMs = windowMs(window_)
  const granularity = resolveGranularity(search.granularity, rangeMs)
  const granularityOptions = useMemo(
    () => allowedGranularities(rangeMs),
    [rangeMs],
  )

  const filters: MetricsQueryFilters = useMemo(
    () => ({
      startTime: window_.start,
      endTime: window_.end,
      model: model !== 'all' ? model : undefined,
      provider: provider !== 'all' ? provider : undefined,
      environment: environment !== 'all' ? environment : undefined,
      kind: kind !== 'all' ? kind : undefined,
      compare,
    }),
    [window_, model, provider, environment, kind, compare],
  )

  // Each option list ignores its own field, so picking a model does not
  // collapse the model list to that one model.
  const base = {
    startTime: filters.startTime,
    endTime: filters.endTime,
    model: filters.model,
    provider: filters.provider,
    environment: filters.environment,
    kind: filters.kind,
  }
  const modelOptions = useDimensionValues(
    { ...base, model: undefined },
    'model',
  )
  const providerOptions = useDimensionValues(
    { ...base, provider: undefined },
    'provider',
  )
  const environmentOptions = useDimensionValues(
    { ...base, environment: undefined },
    'environment',
  )

  const dashboard = useMetricsDashboard(filters)

  // useProviderKeyNames builds a new map every render; keep one instance per
  // content so widget memos do not rebuild their charts on every render.
  const keyNamesSig = JSON.stringify(useProviderKeyNames())
  const providerKeyNames = useMemo(
    () => JSON.parse(keyNamesSig) as WidgetContext['providerKeyNames'],
    [keyNamesSig],
  )

  const openTraces = useCallback(
    (params: TraceLinkParams) => {
      navigateAny({
        to: '/observability/traces',
        search: {
          live: 'false',
          range: 'custom',
          from: filters.startTime,
          to: filters.endTime,
          environment: filters.environment,
          model: filters.model,
          provider: filters.provider,
          ...params,
        },
      })
    },
    [
      navigateAny,
      filters.startTime,
      filters.endTime,
      filters.environment,
      filters.model,
      filters.provider,
    ],
  )

  // A row of a model, provider, environment or kind narrows this page.
  const setFilter = useCallback(
    (dim: FilterDimension, value: string) => {
      if (dim === 'model') updateSearch({ model: value })
      else if (dim === 'provider') updateSearch({ provider: value })
      else if (dim === 'environment') updateSearch({ env: value })
      else if (isRequestKind(value)) updateSearch({ kind: value })
    },
    [updateSearch],
  )

  const ctx: WidgetContext = useMemo(
    () => ({
      filters,
      granularity,
      providerKeyNames,
      openTraces,
      setFilter,
      nowMs: now,
    }),
    [filters, granularity, providerKeyNames, openTraces, setFilter, now],
  )

  const specs = TAB_WIDGETS[activeTab]
  const graphs = specs.map((s) => ({
    id: s.id,
    label: s.title,
    visible: isWidgetVisible(visibility, s.id),
  }))

  const setGraphVisible = (id: string, value: boolean) => {
    setVisibility((prev) => {
      const next = { ...prev, [id]: value }
      try {
        window.localStorage.setItem(WIDGET_VISIBILITY_KEY, JSON.stringify(next))
      } catch {
        // Storage can be unavailable (private mode); the toggle still applies.
      }
      return next
    })
  }

  // Export what the page has loaded for the current filters, read from the
  // query cache since each widget owns its own query.
  const getExportPayload = () => {
    const current = (key: readonly unknown[]) =>
      key.some(
        (part) =>
          typeof part === 'object' &&
          part !== null &&
          (part as { startTime?: string }).startTime === filters.startTime &&
          (part as { endTime?: string }).endTime === filters.endTime,
      )
    const entries = queryClient
      .getQueriesData({
        predicate: (q) =>
          typeof q.queryKey[0] === 'string' &&
          q.queryKey[0].startsWith('metrics-') &&
          current(q.queryKey),
      })
      .filter(([, data]) => data !== undefined)
      .map(([key, data]) => ({ query: key, data }))
    return { window: window_, granularity, filters, dashboard: dashboardId, queries: entries }
  }

  const renderToolbar = (part: 'filters' | 'controls') => (
    <MetricsToolbar
      part={part}
      provider={provider}
      model={model}
      environment={environment}
      kind={kind}
      granularity={granularity}
      granularityOptions={granularityOptions}
      compare={compare}
      timeRange={timeRange}
      from={search.from}
      to={search.to}
      providerOptions={withSelected(providerOptions.data, provider)}
      modelOptions={withSelected(modelOptions.data, model)}
      environmentOptions={withSelected(environmentOptions.data, environment)}
      graphs={dashboardId ? undefined : graphs}
      lastUpdatedAt={dashboard.dataUpdatedAt || undefined}
      getExportPayload={getExportPayload}
      onProviderChange={(value) =>
        updateSearch({ provider: value === 'all' ? undefined : value })
      }
      onModelChange={(value) =>
        updateSearch({ model: value === 'all' ? undefined : value })
      }
      onEnvironmentChange={(value) =>
        updateSearch({ env: value === 'all' ? undefined : value })
      }
      onKindChange={(value) =>
        updateSearch({
          kind: value === 'all' ? undefined : (value as RequestKind),
        })
      }
      onGranularityChange={(value) =>
        updateSearch({ granularity: value as (typeof GRANULARITIES)[number] })
      }
      onCompareChange={(value) =>
        updateSearch({ compare: value ? 'true' : 'false' })
      }
      onTimeRangeChange={(value) =>
        updateSearch({
          range: value as typeof timeRange,
          from: undefined,
          to: undefined,
          // A granularity picked for another range rarely suits this one.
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
      onGraphToggle={setGraphVisible}
      onRefresh={refresh}
    />
  )

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
        <PageToolbar>
          <div className="flex min-w-0 flex-1 items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <Tabs
              // No tab is selected while a dashboard is open, so clicking the
              // tab that was last open still leaves the dashboard.
              value={dashboardId ? '' : activeTab}
              // Automatic activation selects a tab on focus, which would
              // leave the dashboard when the user only tabs through.
              activationMode={dashboardId ? 'manual' : 'automatic'}
              onValueChange={(tab) => updateSearch({ tab: tab as MetricsTab, dashboard: undefined })}
              className="w-auto"
            >
              <TabsList className="w-fit bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
                {TABS.map((tab) => (
                  <TabsTrigger
                    key={tab}
                    className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white light:hover:text-brand-main-50 transition-colors py-1"
                    value={tab}
                  >
                    {TAB_LABELS[tab]}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
            <DashboardsMenu
              activeId={dashboardId}
              activeTab={activeTab}
              upgradeUrl={dashboardsGate.upgradeUrl}
              onOpen={(id) => void openDashboard(id)}
            />
          </div>
          {renderToolbar('controls')}
        </div>
        </PageToolbar>
        <div className="shrink-0 space-y-2 border-b border-brand-main-700 bg-brand-main-900/50 px-4 py-2">

        <div className="flex items-center justify-between gap-3">
          {renderToolbar('filters')}
          {dashboard.dataUpdatedAt > 0 && (
            <span className="shrink-0 text-xs text-white/35 light:text-black/35">
              Updated {new Date(dashboard.dataUpdatedAt).toLocaleTimeString()}
            </span>
          )}
        </div>
      </div>

      <div className="flex-1 min-h-0 overflow-y-auto">
        {dashboardId ? (
          <CustomDashboardView
            key={dashboardId}
            id={dashboardId}
            ctx={ctx}
            upgradeUrl={dashboardsGate.upgradeUrl}
            onExit={leaveDashboard}
          />
        ) : (
          <MetricsBoard key={activeTab} specs={specs} visibility={visibility} ctx={ctx} />
        )}
      </div>
    </div>
  )
}
