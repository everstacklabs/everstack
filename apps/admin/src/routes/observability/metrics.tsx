import { replayMask } from '@/lib/replay-privacy'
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
import { downloadMetricsExport } from '@/components/observability/metrics/metrics-export'
import { DashboardsMenu } from '@/components/observability/metrics/dashboards-menu'
import { CustomDashboardView } from '@/components/observability/metrics/custom-dashboard-view'
import {
  type FilterDimension,
  type TraceLinkParams,
  type WidgetContext,
} from '@/components/observability/metrics/metric-widget'
import {
  GRANULARITIES,
  GRANULARITY_LABELS,
  allowedGranularities,
  resolveGranularity,
  type Granularity,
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
  type WidgetVisibility,
} from '@/components/observability/metrics/widgets'
import {
  REQUEST_KINDS,
  REQUEST_KIND_LABELS,
  type RequestKind,
} from '@/components/observability/metrics/catalog'
import { ui } from '@everstack/ui'
import { Download } from 'lucide-react'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import {
  FilterMenu,
  OverflowChecklist,
  OverflowMenu,
  type FilterDimension as ToolbarFilter,
} from '@/components/layout/shell/toolbar-controls'
import { ObservabilityTimeControls } from '@/components/observability/time-scope'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

function isRequestKind(value: string): value is RequestKind {
  return (REQUEST_KINDS as readonly string[]).includes(value)
}

const { TooltipProvider } = ui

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

/** What the page remembers between visits: its view, window and filters. */
const MEMORY_KEYS = ['tab', 'range', 'granularity', 'compare', 'env', 'kind', 'provider', 'model'] as const

export const Route = createFileRoute('/observability/metrics')({
  component: MetricsDashboardPage,
  validateSearch: metricsSearchSchema,
  beforeLoad: restorePageMemory('metrics', MEMORY_KEYS, (s) => metricsSearchSchema.safeParse(s).success),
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
): Array<{ value: string; label: string }> {
  const list = options ?? []
  const values =
    selected !== 'all' && !list.includes(selected)
      ? [...list, selected].sort()
      : list
  return values.map((v) => ({ value: v, label: v }))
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

  useRememberPage('metrics', search, MEMORY_KEYS)

  // Each dimension the page can narrow by; the menu counts active filters.
  const filterDimensions: ToolbarFilter[] = [
    {
      key: 'env',
      label: 'Environment',
      value: search.env,
      options: withSelected(environmentOptions.data, environment),
      loading: environmentOptions.isPending,
      onChange: (value) => updateSearch({ env: value }),
    },
    {
      key: 'kind',
      label: 'Kind',
      value: search.kind,
      options: REQUEST_KINDS.map((k) => ({ value: k, label: REQUEST_KIND_LABELS[k] })),
      onChange: (value) =>
        updateSearch({ kind: value && isRequestKind(value) ? value : undefined }),
    },
    {
      key: 'provider',
      label: 'Provider',
      value: search.provider,
      options: withSelected(providerOptions.data, provider),
      loading: providerOptions.isPending,
      onChange: (value) => updateSearch({ provider: value }),
    },
    {
      key: 'model',
      label: 'Model',
      value: search.model,
      options: withSelected(modelOptions.data, model),
      loading: modelOptions.isPending,
      onChange: (value) => updateSearch({ model: value }),
    },
  ]

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">

      <PageToolbar>
        <PageViews
          label="Metrics views"
          // No view is selected while a custom dashboard is open.
          value={dashboardId ? null : activeTab}
          tabs={TABS.map((tab) => ({ key: tab, label: TAB_LABELS[tab] }))}
          onChange={(tab) => updateSearch({ tab, dashboard: undefined })}
        />
      </PageToolbar>
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          <FilterMenu
            compact
            dimensions={filterDimensions}
            onClearAll={() => updateSearch({ env: undefined, kind: undefined, provider: undefined, model: undefined })}
          />

          <DashboardsMenu
            activeId={dashboardId}
            activeTab={activeTab}
            upgradeUrl={dashboardsGate.upgradeUrl}
            onOpen={(id) => void openDashboard(id)}
          />
          <TooltipProvider>
            <ObservabilityTimeControls<Granularity>
              range={timeRange}
              from={search.from}
              to={search.to}
              onRangeChange={(range) =>
                updateSearch({
                  range,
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
              granularity={{
                value: granularity,
                options: granularityOptions.map((g) => ({ value: g, label: GRANULARITY_LABELS[g] })),
                onChange: (value) => updateSearch({ granularity: value }),
              }}
              compare={{
                value: compare,
                hint: 'Overlay the previous period on charts and show each change in tables. Headline numbers always compare.',
                onChange: (value) => updateSearch({ compare: value ? 'true' : 'false' }),
              }}
              updatedAt={dashboard.dataUpdatedAt || undefined}
              isFetching={dashboard.isFetching}
              onRefresh={refresh}
            />
          </TooltipProvider>
          <OverflowMenu
            actions={[
              {
                key: 'csv',
                label: 'Export CSV',
                icon: <Download />,
                onSelect: () => downloadMetricsExport(getExportPayload(), 'csv'),
              },
              {
                key: 'json',
                label: 'Export JSON',
                icon: <Download />,
                onSelect: () => downloadMetricsExport(getExportPayload(), 'json'),
              },
            ]}
          >
            {!dashboardId && (
              <OverflowChecklist
                label="Graphs"
                items={graphs.map((g) => ({ id: g.id, label: g.label, checked: g.visible }))}
                onToggle={setGraphVisible}
              />
            )}
          </OverflowMenu>
        </div>
      </PageTabsTrailing>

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
