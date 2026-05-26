import { useState, useMemo, useEffect } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useMetricsDashboard,
  useMetricsTimeSeries,
  useMetricsGroupedTimeSeries,
  useMetricsDimensionOptions,
  type MetricsFilterOptions,
} from '@/hooks/observability/use-metrics'
import { ui, recharts } from '@everstacklabs/ui'
import {
  Activity,
  Clock,
  DollarSign,
  AlertTriangle,
  Hash,
  Box,
  Cloud,
  Gauge,
  TrendingUp,
  Zap,
  Coins,
  Repeat,
  Timer,
} from 'lucide-react'
import dayjs from 'dayjs'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { Iconify } from '@everstacklabs/ui'

type ProtoTimestamp = {
  seconds?: bigint | number
  nanos?: number
  toDate?: () => Date
}

const {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsTrigger,
} = ui

const {
  AreaChart,
  Area,
  Bar,
  BarChart,
  XAxis,
  YAxis,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  ComposedChart,
  Line,
  Legend,
} = recharts

export const Route = createFileRoute('/observability/metrics')({
  component: MetricsDashboardPage,
})

function tsToISO(ts: ProtoTimestamp | undefined): string {
  if (!ts) return ''
  if (typeof ts.toDate === 'function') return ts.toDate().toISOString()
  const seconds =
    typeof ts.seconds === 'bigint'
      ? Number(ts.seconds)
      : Number(ts.seconds ?? 0)
  return new Date(seconds * 1000).toISOString()
}

function formatNumber(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return n.toFixed(0)
}

function formatCost(n: number): string {
  return `$${n.toFixed(2)}`
}

function formatLatency(ms: number | null | undefined): string {
  // Defensive guard: a NaN/Infinity backend value (e.g. quantile() on an
  // empty tenant window) would otherwise render "NaNms". Belt to the
  // server-side ifNotFinite suspenders.
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—'
  if (ms >= 1000) return `${(ms / 1000).toFixed(1)}s`
  return `${ms.toFixed(0)}ms`
}

const PROVIDER_DISPLAY_NAMES: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  google: 'Google',
  azure: 'Azure',
  'azure-openai': 'Azure OpenAI',
  aws: 'AWS',
  'aws-bedrock': 'AWS Bedrock',
  'vertex-ai': 'Vertex AI',
  cohere: 'Cohere',
  mistral: 'Mistral',
  deepseek: 'DeepSeek',
  ollama: 'Ollama',
  openrouter: 'OpenRouter',
  huggingface: 'Hugging Face',
  qwen: 'Qwen',
  minimax: 'MiniMax',
  moonshot: 'Moonshot',
  groq: 'Groq',
  together: 'Together AI',
  fireworks: 'Fireworks AI',
  xai: 'xAI',
  perplexity: 'Perplexity',
  cerebras: 'Cerebras',
  'nvidia-nim': 'NVIDIA NIM',
}

function formatProviderName(name: string): string {
  return (
    PROVIDER_DISPLAY_NAMES[name.toLowerCase()] ??
    name.charAt(0).toUpperCase() + name.slice(1)
  )
}

function ProviderOptionLabel({ name }: { name: string }) {
  const asset = getProviderAsset(name)
  return (
    <span className="flex items-center gap-2">
      {asset.type === 'image' ? (
        <img src={asset.value} alt={name} className="size-4 object-contain" />
      ) : (
        <Iconify.Icon icon={asset.value} className="size-4" />
      )}
      {formatProviderName(name)}
    </span>
  )
}

// ─── Color palette for grouped/multi-series charts ──────────────────────────
const SERIES_COLORS = [
  '#8b5cf6', // brand-secondary-500
  '#06b6d4', // cyan-500
  '#3b82f6', // blue-500
  '#10b981', // emerald-500
  '#f59e0b', // amber-500
  '#a78bfa', // brand-secondary-400
  '#7c3aed', // brand-secondary-600
  '#c4b5fd', // brand-secondary-300
]

type GroupedSeriesBucket = { timestamp: number } & Record<string, number>

function groupedSeriesToChartData(
  series: Array<{
    metricName?: string
    buckets?: Array<{ timestamp?: ProtoTimestamp; value?: number }>
  }>,
): { data: GroupedSeriesBucket[]; keys: string[] } {
  const keys: string[] = []
  const timeMap = new Map<number, Record<string, number>>()

  for (const s of series) {
    const key = s.metricName || 'unknown'
    keys.push(key)
    for (const b of s.buckets ?? []) {
      const ts = new Date(tsToISO(b.timestamp)).getTime()
      const entry = timeMap.get(ts) ?? {}
      entry[key] = b.value ?? 0
      timeMap.set(ts, entry)
    }
  }

  const data = Array.from(timeMap.entries())
    .map(([timestamp, vals]) => ({ timestamp, ...vals }) as GroupedSeriesBucket)
    .sort((a, b) => a.timestamp - b.timestamp)

  return { data, keys: keys.sort() }
}

/** Derive input/output token time series from total_tokens using the dashboard ratio as fallback */
function deriveTokenSplit(
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>,
  dashboard: any,
): {
  inputTokens: Array<{ timestamp: number; value: number }>
  outputTokens: Array<{ timestamp: number; value: number }>
} {
  const directInput = findSeries('input_tokens')
  const directOutput = findSeries('output_tokens')

  // If the backend returns dedicated input/output series, use them
  if (directInput.length > 0 || directOutput.length > 0) {
    return { inputTokens: directInput, outputTokens: directOutput }
  }

  // Fallback: split total_tokens using the dashboard's input/output ratio
  const totalTokensSeries = findSeries('total_tokens')
  const totalInput = Number(dashboard?.totalInputTokens ?? 0)
  const totalOutput = Number(dashboard?.totalOutputTokens ?? 0)
  const total = totalInput + totalOutput

  if (total === 0 || totalTokensSeries.length === 0) {
    return { inputTokens: [], outputTokens: [] }
  }

  const inputRatio = totalInput / total
  const outputRatio = totalOutput / total

  return {
    inputTokens: totalTokensSeries.map((d) => ({
      timestamp: d.timestamp,
      value: d.value * inputRatio,
    })),
    outputTokens: totalTokensSeries.map((d) => ({
      timestamp: d.timestamp,
      value: d.value * outputRatio,
    })),
  }
}

function deriveTokenTotals(
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>,
  dashboard: any,
): { inputTokens: number; outputTokens: number; totalTokens: number } {
  const directInput = findSeries('input_tokens')
  const directOutput = findSeries('output_tokens')

  if (directInput.length > 0 || directOutput.length > 0) {
    const inputTokens = directInput.reduce((sum, point) => sum + point.value, 0)
    const outputTokens = directOutput.reduce(
      (sum, point) => sum + point.value,
      0,
    )
    return {
      inputTokens,
      outputTokens,
      totalTokens: inputTokens + outputTokens,
    }
  }

  const dashboardInput = Number(dashboard?.totalInputTokens ?? 0)
  const dashboardOutput = Number(dashboard?.totalOutputTokens ?? 0)
  const dashboardTotal = Number(dashboard?.totalTokens ?? 0)

  return {
    inputTokens: dashboardInput,
    outputTokens: dashboardOutput,
    totalTokens:
      dashboardTotal > 0 ? dashboardTotal : dashboardInput + dashboardOutput,
  }
}

function deriveDivisionSeries(
  numerator: Array<{ timestamp: number; value: number }>,
  denominator: Array<{ timestamp: number; value: number }>,
): Array<{ timestamp: number; value: number }> {
  const denomMap = new Map(denominator.map((d) => [d.timestamp, d.value]))
  return numerator
    .map((n) => {
      const d = denomMap.get(n.timestamp) ?? 0
      return { timestamp: n.timestamp, value: d > 0 ? n.value / d : 0 }
    })
    .sort((a, b) => a.timestamp - b.timestamp)
}

function GroupedChart({
  title,
  series,
  timeFmt,
  variant = 'stacked-bar',
  height = 240,
  yFormatter,
  tooltipFormatter,
}: {
  title: string
  series: Array<{
    metricName?: string
    buckets?: Array<{ timestamp?: ProtoTimestamp; value?: number }>
  }>
  timeFmt: string
  variant?: 'stacked-bar' | 'stacked-area' | 'multi-line'
  height?: number
  yFormatter?: (v: number) => string
  tooltipFormatter?: (v: number) => string
}) {
  const { data, keys } = useMemo(
    () => groupedSeriesToChartData(series),
    [series],
  )
  const [hiddenKeys, setHiddenKeys] = useState<Set<string>>(new Set())

  const handleLegendClick = (entry: any) => {
    const key = (entry.dataKey ?? entry.value) as string
    setHiddenKeys((prev) => {
      const next = new Set(prev)
      next.has(key) ? next.delete(key) : next.add(key)
      return next
    })
  }

  const fmtY =
    yFormatter ??
    ((v: number) =>
      v >= 1000 ? `${(v / 1000).toFixed(1)}k` : String(Math.round(v)))
  const fmtTip = tooltipFormatter ?? ((v: number) => formatNumber(v))

  if (data.length === 0) {
    return (
      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            {title}
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0 !pb-2">
          <div
            className="flex items-center justify-center text-white/20 text-xs"
            style={{ height }}
          >
            No data
          </div>
        </CardContent>
      </Card>
    )
  }

  const renderSeries = () =>
    keys.map((key, i) => {
      const color = SERIES_COLORS[i % SERIES_COLORS.length]
      const hidden = hiddenKeys.has(key)
      if (variant === 'stacked-bar') {
        return (
          <Bar
            key={key}
            dataKey={key}
            stackId="a"
            fill={color}
            hide={hidden}
            name={key}
          />
        )
      }
      if (variant === 'stacked-area') {
        return (
          <Area
            key={key}
            type="monotone"
            dataKey={key}
            stackId="a"
            stroke={color}
            fill={color}
            fillOpacity={0.3}
            strokeWidth={1.5}
            hide={hidden}
            name={key}
          />
        )
      }
      // multi-line
      return (
        <Line
          key={key}
          type="monotone"
          dataKey={key}
          stroke={color}
          strokeWidth={2}
          dot={false}
          hide={hidden}
          name={key}
        />
      )
    })

  const ChartComponent =
    variant === 'stacked-bar'
      ? BarChart
      : variant === 'stacked-area'
        ? AreaChart
        : ComposedChart

  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50">
      <CardHeader className="!pb-2">
        <CardTitle className="text-white text-sm font-medium">
          {title}
        </CardTitle>
      </CardHeader>
      <CardContent className="!pt-0 !pb-2">
        <ResponsiveContainer width="100%" height={height}>
          <ChartComponent
            data={data}
            margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
          >
            <CartesianGrid
              strokeDasharray="3 3"
              stroke="rgba(255,255,255,0.06)"
            />
            <XAxis
              dataKey="timestamp"
              stroke="rgba(255,255,255,0.4)"
              fontSize={11}
              tickLine={false}
              axisLine={{ stroke: 'rgba(255,255,255,0.1)' }}
              tickFormatter={(value) => dayjs(value).format(timeFmt)}
            />
            <YAxis
              stroke="rgba(255,255,255,0.4)"
              fontSize={11}
              tickLine={false}
              axisLine={false}
              tickFormatter={fmtY}
            />
            <Tooltip
              content={({ active, payload, label }) => {
                if (!active || !payload?.length) return null
                return (
                  <div className="rounded-lg border border-brand-main-600 bg-brand-main-800/95 backdrop-blur-sm p-3 shadow-lg">
                    <div className="font-medium text-white text-xs mb-2">
                      {dayjs(label).format('MMM D, YYYY HH:mm')}
                    </div>
                    <div className="space-y-1">
                      {payload
                        .filter((p: any) => !hiddenKeys.has(p.dataKey))
                        .map((item: any, idx: number) => (
                          <div
                            key={idx}
                            className="flex items-center justify-between gap-4"
                          >
                            <div className="flex items-center gap-1.5">
                              <div
                                className="h-2 w-2 rounded-full"
                                style={{
                                  backgroundColor: item.color || item.stroke,
                                }}
                              />
                              <span className="text-white/60 text-xs">
                                {item.name}
                              </span>
                            </div>
                            <span className="text-white text-xs font-mono">
                              {fmtTip(item.value as number)}
                            </span>
                          </div>
                        ))}
                    </div>
                  </div>
                )
              }}
            />
            <Legend
              wrapperStyle={{ paddingTop: '8px' }}
              onClick={handleLegendClick}
              formatter={(value, entry: any) => (
                <span
                  className={`text-xs cursor-pointer select-none ${hiddenKeys.has(entry.dataKey) ? 'text-white/30 line-through' : 'text-white/70'}`}
                >
                  {value}
                </span>
              )}
            />
            {renderSeries()}
          </ChartComponent>
        </ResponsiveContainer>
      </CardContent>
    </Card>
  )
}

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

function MetricsDashboardPageContent() {
  const [timeRange, setTimeRange] = useState('24h')
  const [model, setModel] = useState<string>('all')
  const [provider, setProvider] = useState<string>('all')
  const [activeTab, setActiveTab] = useState('overview')

  const filters = useMemo(() => {
    const msMap: Record<string, number> = {
      '15m': 15 * 60 * 1000,
      '1h': 60 * 60 * 1000,
      '24h': 24 * 60 * 60 * 1000,
      '3d': 3 * 24 * 60 * 60 * 1000,
      '7d': 7 * 24 * 60 * 60 * 1000,
      '14d': 14 * 24 * 60 * 60 * 1000,
      '30d': 30 * 24 * 60 * 60 * 1000,
      '90d': 90 * 24 * 60 * 60 * 1000,
    }
    const rangeMs = msMap[timeRange] ?? 24 * 60 * 60 * 1000
    const now = new Date()
    now.setSeconds(0, 0)
    const startTime = new Date(now.getTime() - rangeMs).toISOString()
    const endTime = now.toISOString()

    return {
      startTime,
      endTime,
      model: model !== 'all' ? model : undefined,
      provider: provider !== 'all' ? provider : undefined,
      interval:
        rangeMs <= 6 * 60 * 60 * 1000
          ? 'hour'
          : rangeMs <= 24 * 60 * 60 * 1000
            ? 'hour'
            : rangeMs <= 7 * 24 * 60 * 60 * 1000
              ? '6hour'
              : 'day',
    } satisfies MetricsFilterOptions
  }, [timeRange, model, provider])

  const { data: dashboardResp, isLoading } = useMetricsDashboard(filters)
  const { data: timeseriesResp } = useMetricsTimeSeries(filters)

  const { data: modelOptionsResp } = useMetricsDimensionOptions(
    { ...filters, model: undefined },
    'model',
  )
  const { data: providerOptionsResp } = useMetricsDimensionOptions(
    { ...filters, provider: undefined },
    'provider',
  )

  const dashboard = dashboardResp?.dashboard
  const series = timeseriesResp?.series ?? []

  const findSeries = (name: string) =>
    series
      .find((s) => s.metricName === name)
      ?.buckets?.map((b) => ({
        timestamp: new Date(tsToISO(b.timestamp)).getTime(),
        value: b.value ?? 0,
      }))
      .sort((a, b) => a.timestamp - b.timestamp) ?? []

  const combinedSeries = useMemo(() => {
    const requestData = findSeries('request_count')
    const latencyData = findSeries('avg_latency_ms')
    const costData = findSeries('total_cost')
    const tokensData = findSeries('total_tokens')

    if (requestData.length === 0) return []

    const timeMap = new Map<
      number,
      { requests: number; latency: number; cost: number; tokens: number }
    >()

    const ensureEntry = (timestamp: number) => {
      const existing = timeMap.get(timestamp)
      if (existing) return existing
      const base = { requests: 0, latency: 0, cost: 0, tokens: 0 }
      timeMap.set(timestamp, base)
      return base
    }

    requestData.forEach((d) => {
      const entry = ensureEntry(d.timestamp)
      entry.requests = d.value
    })
    latencyData.forEach((d) => {
      const entry = ensureEntry(d.timestamp)
      entry.latency = d.value
    })
    costData.forEach((d) => {
      const entry = ensureEntry(d.timestamp)
      entry.cost = d.value
    })
    tokensData.forEach((d) => {
      const entry = ensureEntry(d.timestamp)
      entry.tokens = d.value
    })

    return Array.from(timeMap.entries())
      .map(([timestamp, data]) => ({ timestamp, ...data }))
      .sort((a, b) => a.timestamp - b.timestamp)
  }, [series])

  const modelOptions = useMemo(() => {
    const options = modelOptionsResp?.series?.map((s) => s.metricName) ?? []
    return options.filter((opt) => opt && opt !== 'unknown').sort()
  }, [modelOptionsResp])

  const providerOptions = useMemo(() => {
    const options = providerOptionsResp?.series?.map((s) => s.metricName) ?? []
    return options.filter((opt) => opt && opt !== 'unknown').sort()
  }, [providerOptionsResp])

  // Auto-reset stale selections when the available options change
  // e.g. selecting a provider that doesn't serve the currently selected model
  useEffect(() => {
    if (
      model !== 'all' &&
      modelOptions.length > 0 &&
      !modelOptions.includes(model)
    ) {
      setModel('all')
    }
  }, [model, modelOptions])

  useEffect(() => {
    if (
      provider !== 'all' &&
      providerOptions.length > 0 &&
      !providerOptions.includes(provider)
    ) {
      setProvider('all')
    }
  }, [provider, providerOptions])

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <div className="shrink-0 border-b border-brand-main-700 bg-brand-main-900/50 px-3 py-1.5">
        <div className="flex items-center justify-between gap-3">
          <Tabs
            value={activeTab}
            onValueChange={setActiveTab}
            className="w-auto"
          >
            <TabsList className="w-fit bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
              <TabsTrigger
                className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
                value="overview"
              >
                Overview
              </TabsTrigger>
              <TabsTrigger
                className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
                value="requests"
              >
                Requests
              </TabsTrigger>
              <TabsTrigger
                className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
                value="performance"
              >
                Performance
              </TabsTrigger>
              <TabsTrigger
                className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
                value="costs"
              >
                Costs
              </TabsTrigger>
            </TabsList>
          </Tabs>

          <div className="flex items-center gap-2">
            <Select value={provider} onValueChange={setProvider}>
              <SelectTrigger className="min-w-[160px] w-auto h-8 bg-brand-main-800/50 border-brand-main-600 text-white text-sm">
                <SelectValue placeholder="All Providers" />
              </SelectTrigger>
              <SelectContent className="bg-brand-main-900 border-brand-main-600">
                <SelectItem
                  value="all"
                  className="text-white/70 focus:bg-brand-main-800 focus:text-white text-sm"
                >
                  All Providers
                </SelectItem>
                {providerOptions.map((opt) => (
                  <SelectItem
                    key={opt}
                    value={opt}
                    className="text-white/70 focus:bg-brand-main-800 focus:text-white text-sm"
                  >
                    <ProviderOptionLabel name={opt} />
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={model} onValueChange={setModel}>
              <SelectTrigger className="min-w-[180px] w-auto h-8 bg-brand-main-800/50 border-brand-main-600 text-white text-sm">
                <SelectValue placeholder="All Models" />
              </SelectTrigger>
              <SelectContent className="w-auto bg-brand-main-900 border-brand-main-600">
                <SelectItem
                  value="all"
                  className="text-white/70 focus:bg-brand-main-800 focus:text-white text-sm"
                >
                  All Models
                </SelectItem>
                {modelOptions.map((opt) => (
                  <SelectItem
                    key={opt}
                    value={opt}
                    className="text-white/70 focus:bg-brand-main-800 focus:text-white text-sm"
                  >
                    {opt}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={timeRange} onValueChange={setTimeRange}>
              <SelectTrigger className="w-[160px] h-8 bg-brand-main-800/50 border-brand-main-600 text-white text-sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="bg-brand-main-900 border-brand-main-600">
                {Object.entries(TIME_RANGE_LABELS)
                  .filter(([key]) => key !== 'custom')
                  .map(([key, label]) => (
                    <SelectItem
                      key={key}
                      value={key}
                      className="text-white/70 focus:bg-brand-main-800 focus:text-white text-sm"
                    >
                      {label}
                    </SelectItem>
                  ))}
              </SelectContent>
            </Select>
          </div>
        </div>
      </div>

      <div className="flex-1 min-h-0 overflow-y-auto">
        {activeTab === 'overview' && (
          <OverviewTab
            dashboard={dashboard}
            isLoading={isLoading}
            combinedSeries={combinedSeries}
            timeRange={timeRange}
            findSeries={findSeries}
          />
        )}
        {activeTab === 'requests' && (
          <RequestsTab
            isLoading={isLoading}
            timeRange={timeRange}
            findSeries={findSeries}
            dashboard={dashboard}
            filters={filters}
          />
        )}
        {activeTab === 'performance' && (
          <PerformanceTab
            isLoading={isLoading}
            timeRange={timeRange}
            findSeries={findSeries}
            dashboard={dashboard}
            filters={filters}
          />
        )}
        {activeTab === 'costs' && (
          <CostsTab
            isLoading={isLoading}
            timeRange={timeRange}
            findSeries={findSeries}
            dashboard={dashboard}
            filters={filters}
          />
        )}
      </div>
    </div>
  )
}

function OverviewTab({
  dashboard,
  isLoading,
  combinedSeries,
  timeRange,
  findSeries,
}: {
  dashboard?: any
  isLoading: boolean
  combinedSeries: Array<{
    timestamp: number
    requests: number
    latency: number
    cost: number
    tokens: number
  }>
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
}) {
  const [hiddenSeries, setHiddenSeries] = useState<Set<string>>(new Set())
  const tokenTotals = useMemo(
    () => deriveTokenTotals(findSeries, dashboard),
    [dashboard, findSeries],
  )

  const handleLegendClick = (entry: any) => {
    const key = entry.dataKey as string
    setHiddenSeries((prev) => {
      const next = new Set(prev)
      if (next.has(key)) {
        next.delete(key)
      } else {
        next.add(key)
      }
      return next
    })
  }

  const timeFmt =
    timeRange === '15m' || timeRange === '1h' || timeRange === '24h'
      ? 'HH:mm'
      : 'MMM D'

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-3 lg:grid-cols-5 gap-2">
        <MetricCard
          icon={<Activity className="h-4 w-4" />}
          label="Requests"
          value={formatNumber(Number(dashboard?.totalRequests ?? 0))}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Clock className="h-4 w-4" />}
          label="Latency (avg)"
          value={formatLatency(dashboard?.avgLatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Gauge className="h-4 w-4" />}
          label="Latency P95"
          value={formatLatency(dashboard?.p95LatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<DollarSign className="h-4 w-4" />}
          label="Cost"
          value={formatCost(dashboard?.totalCost ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<AlertTriangle className="h-4 w-4" />}
          label="Errors"
          value={`${((dashboard?.errorRate ?? 0) * 100).toFixed(1)}%`}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Tokens"
          value={formatNumber(tokenTotals.totalTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Input Tokens"
          value={formatNumber(tokenTotals.inputTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Output Tokens"
          value={formatNumber(tokenTotals.outputTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Box className="h-4 w-4" />}
          label="Models"
          value={String(dashboard?.uniqueModels ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Cloud className="h-3 w-3" />}
          label="Providers"
          value={String(dashboard?.uniqueProviders ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Repeat className="h-4 w-4" />}
          label="Agent Turns"
          value={formatNumber(Number(dashboard?.totalAgentTurns ?? 0))}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Timer className="h-4 w-4" />}
          label="Avg Turn Latency"
          value={formatLatency(dashboard?.avgAgentTurnMs ?? 0)}
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Request Volume & Cost Overview
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0 !pb-2">
          <ResponsiveContainer width="100%" height={240}>
            <ComposedChart
              data={combinedSeries}
              margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
            >
              <defs>
                <linearGradient id="colorRequests" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="5%" stopColor="#3b82f6" stopOpacity={0.3} />
                  <stop offset="95%" stopColor="#3b82f6" stopOpacity={0} />
                </linearGradient>
                <linearGradient id="colorCost" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="5%" stopColor="#10b981" stopOpacity={0.3} />
                  <stop offset="95%" stopColor="#10b981" stopOpacity={0} />
                </linearGradient>
              </defs>
              <CartesianGrid
                strokeDasharray="3 3"
                stroke="rgba(255,255,255,0.06)"
              />
              <XAxis
                dataKey="timestamp"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={{ stroke: 'rgba(255,255,255,0.1)' }}
                tickFormatter={(value) => dayjs(value).format(timeFmt)}
              />
              <YAxis
                yAxisId="left"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={false}
                tickFormatter={(v) =>
                  v >= 1000 ? `${(v / 1000).toFixed(0)}k` : v
                }
              />
              <YAxis
                yAxisId="right"
                orientation="right"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={false}
                tickFormatter={(v) => `$${v.toFixed(2)}`}
              />
              <Tooltip content={<CustomTooltip />} />
              <Legend
                wrapperStyle={{ paddingTop: '10px' }}
                onClick={handleLegendClick}
                formatter={(value, entry: any) => (
                  <span
                    className={`text-xs cursor-pointer select-none ${
                      hiddenSeries.has(entry.dataKey)
                        ? 'text-white/30 line-through'
                        : 'text-white/70'
                    }`}
                  >
                    {value}
                  </span>
                )}
              />
              <Area
                yAxisId="left"
                type="monotone"
                dataKey="requests"
                name="Requests"
                stroke="#3b82f6"
                fill="url(#colorRequests)"
                strokeWidth={2}
                hide={hiddenSeries.has('requests')}
              />
              <Area
                yAxisId="right"
                type="monotone"
                dataKey="cost"
                name="Cost ($)"
                stroke="#10b981"
                fill="url(#colorCost)"
                strokeWidth={2}
                hide={hiddenSeries.has('cost')}
              />
            </ComposedChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <MetricChartCard
          title="Latency Trend"
          data={findSeries('avg_latency_ms')}
          color="#f59e0b"
          timeFmt={timeFmt}
          yFormatter={(v) => `${v.toFixed(0)}ms`}
          tooltipFormatter={(v) => formatLatency(v)}
          summary={formatLatency(dashboard?.avgLatencyMs ?? 0)}
          summaryLabel="avg"
        />
        <MetricChartCard
          title="Token Usage"
          data={findSeries('total_tokens')}
          color="#8b5cf6"
          timeFmt={timeFmt}
          yFormatter={(v) =>
            v >= 1000 ? `${(v / 1000).toFixed(0)}k` : String(v)
          }
          tooltipFormatter={(v) => formatNumber(v)}
          summary={formatNumber(tokenTotals.totalTokens)}
          summaryLabel="total"
        />
        <MetricChartCard
          title="Error Rate"
          data={findSeries('error_rate')}
          color="#ef4444"
          timeFmt={timeFmt}
          yFormatter={(v) => `${(v * 100).toFixed(1)}%`}
          tooltipFormatter={(v) => `${(v * 100).toFixed(2)}%`}
          summary={`${((dashboard?.errorRate ?? 0) * 100).toFixed(1)}%`}
          summaryLabel="avg"
        />
      </div>

      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <MetricChartCard
          title="Cost per Request"
          data={deriveDivisionSeries(
            findSeries('total_cost'),
            findSeries('request_count'),
          )}
          color="#10b981"
          timeFmt={timeFmt}
          yFormatter={(v) => `$${v.toFixed(3)}`}
          tooltipFormatter={(v) => `$${v.toFixed(4)}`}
          summary={`$${(Number(dashboard?.totalRequests ?? 0) > 0 ? (dashboard?.totalCost ?? 0) / Number(dashboard?.totalRequests ?? 1) : 0).toFixed(4)}`}
          summaryLabel="avg"
        />
        <MetricChartCard
          title="Input Tokens"
          data={deriveTokenSplit(findSeries, dashboard).inputTokens}
          color="#7c3aed"
          timeFmt={timeFmt}
          yFormatter={(v) =>
            v >= 1000 ? `${(v / 1000).toFixed(0)}k` : String(v)
          }
          tooltipFormatter={(v) => formatNumber(v)}
          summary={formatNumber(tokenTotals.inputTokens)}
          summaryLabel="total"
        />
        <MetricChartCard
          title="Output Tokens"
          data={deriveTokenSplit(findSeries, dashboard).outputTokens}
          color="#a78bfa"
          timeFmt={timeFmt}
          yFormatter={(v) =>
            v >= 1000 ? `${(v / 1000).toFixed(0)}k` : String(v)
          }
          tooltipFormatter={(v) => formatNumber(v)}
          summary={formatNumber(tokenTotals.outputTokens)}
          summaryLabel="total"
        />
      </div>
    </div>
  )
}

function RequestsTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
  filters,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
  filters: MetricsFilterOptions
}) {
  const requestData = findSeries('request_count')
  const rangeMinutesMap: Record<string, number> = {
    '15m': 15,
    '1h': 60,
    '24h': 1440,
    '3d': 4320,
    '7d': 10080,
    '14d': 20160,
    '30d': 43200,
    '90d': 129600,
  }
  const rangeMinutes = rangeMinutesMap[timeRange] ?? 1440

  const { data: requestsByProvider } = useMetricsGroupedTimeSeries(
    filters,
    'request_count',
    'provider',
  )
  const errorRateData = findSeries('error_rate')

  const timeFmt =
    timeRange === '15m' || timeRange === '1h' || timeRange === '24h'
      ? 'HH:mm'
      : 'MMM D'

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <MetricCard
          icon={<Activity className="h-4 w-4" />}
          label="Total Requests"
          value={formatNumber(Number(dashboard?.totalRequests ?? 0))}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Gauge className="h-4 w-4" />}
          label="Requests/min"
          value={formatNumber(
            Number(dashboard?.totalRequests ?? 0) / rangeMinutes,
          )}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<TrendingUp className="h-4 w-4" />}
          label="Peak Requests"
          value={formatNumber(Math.max(...requestData.map((d) => d.value), 0))}
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Request Volume
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0 !pb-2">
          <ResponsiveContainer width="100%" height={240}>
            <AreaChart
              data={requestData}
              margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
            >
              <defs>
                <linearGradient
                  id="colorRequestVolume"
                  x1="0"
                  y1="0"
                  x2="0"
                  y2="1"
                >
                  <stop offset="5%" stopColor="#8b5cf6" stopOpacity={0.4} />
                  <stop offset="95%" stopColor="#8b5cf6" stopOpacity={0} />
                </linearGradient>
              </defs>
              <CartesianGrid
                strokeDasharray="3 3"
                stroke="rgba(255,255,255,0.06)"
              />
              <XAxis
                dataKey="timestamp"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                tickFormatter={(value) => dayjs(value).format(timeFmt)}
              />
              <YAxis
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={false}
                tickFormatter={(v) =>
                  v >= 1000 ? `${(v / 1000).toFixed(1)}k` : v
                }
              />
              <Tooltip content={<CustomTooltip />} />
              <Area
                type="monotone"
                dataKey="value"
                stroke="#8b5cf6"
                fill="url(#colorRequestVolume)"
                strokeWidth={2}
                name="Requests"
              />
            </AreaChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
        <GroupedChart
          title="Request Volume by Provider"
          series={requestsByProvider?.series ?? []}
          timeFmt={timeFmt}
          variant="stacked-bar"
          height={240}
        />
        <MetricChartCard
          title="Error Rate Over Time"
          data={errorRateData}
          color="#ef4444"
          timeFmt={timeFmt}
          yFormatter={(v) => `${(v * 100).toFixed(1)}%`}
          tooltipFormatter={(v) => `${(v * 100).toFixed(2)}%`}
          summary={`${((dashboard?.errorRate ?? 0) * 100).toFixed(1)}%`}
          summaryLabel="avg"
          height={240}
        />
      </div>
    </div>
  )
}

function PerformanceTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
  filters,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
  filters: MetricsFilterOptions
}) {
  const latencyData = findSeries('avg_latency_ms')
  const minLatency =
    latencyData.length > 0 ? Math.min(...latencyData.map((d) => d.value)) : 0
  const maxLatency =
    latencyData.length > 0 ? Math.max(...latencyData.map((d) => d.value)) : 0

  const { data: latencyByProvider } = useMetricsGroupedTimeSeries(
    filters,
    'avg_latency_ms',
    'provider',
  )
  const { data: latencyByModel } = useMetricsGroupedTimeSeries(
    filters,
    'avg_latency_ms',
    'model',
  )

  const timeFmt =
    timeRange === '15m' || timeRange === '1h' || timeRange === '24h'
      ? 'HH:mm'
      : 'MMM D'

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-2">
        <MetricCard
          icon={<Clock className="h-4 w-4" />}
          label="Avg Latency"
          value={formatLatency(dashboard?.avgLatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Gauge className="h-4 w-4" />}
          label="P50 Latency"
          value={formatLatency(dashboard?.p50LatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Gauge className="h-4 w-4" />}
          label="P95 Latency"
          value={formatLatency(dashboard?.p95LatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Gauge className="h-4 w-4" />}
          label="P99 Latency"
          value={formatLatency(dashboard?.p99LatencyMs ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Zap className="h-4 w-4" />}
          label="Min Latency"
          value={formatLatency(minLatency)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<AlertTriangle className="h-4 w-4" />}
          label="Max Latency"
          value={formatLatency(maxLatency)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Repeat className="h-4 w-4" />}
          label="Agent Turns"
          value={formatNumber(Number(dashboard?.totalAgentTurns ?? 0))}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Timer className="h-4 w-4" />}
          label="Avg Turn Latency"
          value={formatLatency(dashboard?.avgAgentTurnMs ?? 0)}
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Latency Over Time
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0 !pb-2">
          <ResponsiveContainer width="100%" height={240}>
            <ComposedChart
              data={latencyData}
              margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
            >
              <CartesianGrid
                strokeDasharray="3 3"
                stroke="rgba(255,255,255,0.06)"
              />
              <XAxis
                dataKey="timestamp"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                tickFormatter={(value) => dayjs(value).format(timeFmt)}
              />
              <YAxis
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={false}
                tickFormatter={(v) => `${v.toFixed(0)}ms`}
              />
              <Tooltip content={<CustomTooltip />} />
              <Bar
                dataKey="value"
                fill="#a78bfa"
                radius={[2, 2, 0, 0]}
                name="Latency"
              />
              <Line
                type="monotone"
                dataKey="value"
                stroke="#8b5cf6"
                strokeWidth={2}
                dot={false}
                name="Trend"
              />
            </ComposedChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
        <GroupedChart
          title="Latency by Provider"
          series={latencyByProvider?.series ?? []}
          timeFmt={timeFmt}
          variant="multi-line"
          height={240}
          yFormatter={(v) => `${v.toFixed(0)}ms`}
          tooltipFormatter={(v) => formatLatency(v)}
        />
        <GroupedChart
          title="Latency by Model"
          series={latencyByModel?.series ?? []}
          timeFmt={timeFmt}
          variant="multi-line"
          height={240}
          yFormatter={(v) => `${v.toFixed(0)}ms`}
          tooltipFormatter={(v) => formatLatency(v)}
        />
      </div>
    </div>
  )
}

function CostsTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
  filters,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
  filters: MetricsFilterOptions
}) {
  const costData = findSeries('total_cost')
  const tokenTotals = useMemo(
    () => deriveTokenTotals(findSeries, dashboard),
    [dashboard, findSeries],
  )
  const totalRequests = Number(dashboard?.totalRequests ?? 0)
  const costPerRequest =
    totalRequests > 0 ? (dashboard?.totalCost ?? 0) / totalRequests : 0

  const { data: costByProvider } = useMetricsGroupedTimeSeries(
    filters,
    'total_cost',
    'provider',
  )

  const { inputTokens: inputTokenData, outputTokens: outputTokenData } =
    deriveTokenSplit(findSeries, dashboard)
  const tokenSplitData = useMemo(() => {
    const timeMap = new Map<
      number,
      { timestamp: number; input_tokens: number; output_tokens: number }
    >()
    for (const d of inputTokenData) {
      timeMap.set(d.timestamp, {
        timestamp: d.timestamp,
        input_tokens: d.value,
        output_tokens: 0,
      })
    }
    for (const d of outputTokenData) {
      const entry = timeMap.get(d.timestamp)
      if (entry) {
        entry.output_tokens = d.value
      } else {
        timeMap.set(d.timestamp, {
          timestamp: d.timestamp,
          input_tokens: 0,
          output_tokens: d.value,
        })
      }
    }
    return Array.from(timeMap.values()).sort(
      (a, b) => a.timestamp - b.timestamp,
    )
  }, [inputTokenData, outputTokenData])

  const timeFmt =
    timeRange === '15m' || timeRange === '1h' || timeRange === '24h'
      ? 'HH:mm'
      : 'MMM D'

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-2">
        <MetricCard
          icon={<DollarSign className="h-4 w-4" />}
          label="Total Cost"
          value={formatCost(dashboard?.totalCost ?? 0)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Total Tokens"
          value={formatNumber(tokenTotals.totalTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Coins className="h-4 w-4" />}
          label="Cost/1K Tokens"
          value={`$${(tokenTotals.totalTokens > 0 ? (dashboard?.totalCost ?? 0) / (tokenTotals.totalTokens / 1000) : 0).toFixed(2)}`}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Input Tokens"
          value={formatNumber(tokenTotals.inputTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Hash className="h-4 w-4" />}
          label="Output Tokens"
          value={formatNumber(tokenTotals.outputTokens)}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Coins className="h-4 w-4" />}
          label="Cost/Request"
          value={`$${costPerRequest.toFixed(4)}`}
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Cost Over Time
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0 !pb-2">
          <ResponsiveContainer width="100%" height={240}>
            <AreaChart
              data={costData}
              margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
            >
              <defs>
                <linearGradient id="colorCostArea" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="5%" stopColor="#8b5cf6" stopOpacity={0.4} />
                  <stop offset="95%" stopColor="#8b5cf6" stopOpacity={0} />
                </linearGradient>
              </defs>
              <CartesianGrid
                strokeDasharray="3 3"
                stroke="rgba(255,255,255,0.06)"
              />
              <XAxis
                dataKey="timestamp"
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                tickFormatter={(value) => dayjs(value).format(timeFmt)}
              />
              <YAxis
                stroke="rgba(255,255,255,0.4)"
                fontSize={11}
                tickLine={false}
                axisLine={false}
                tickFormatter={(v) => `$${v.toFixed(0)}`}
              />
              <Tooltip content={<CustomTooltip />} />
              <Area
                type="monotone"
                dataKey="value"
                stroke="#8b5cf6"
                fill="url(#colorCostArea)"
                strokeWidth={2}
                name="Cost"
              />
            </AreaChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-2">
        <GroupedChart
          title="Cost by Provider"
          series={costByProvider?.series ?? []}
          timeFmt={timeFmt}
          variant="stacked-area"
          height={240}
          yFormatter={(v) => `$${v.toFixed(2)}`}
          tooltipFormatter={(v) => formatCost(v)}
        />
        <Card className="border-brand-main-600 bg-brand-main-900/50">
          <CardHeader className="!pb-2">
            <CardTitle className="text-white text-sm font-medium">
              Token Usage Over Time
            </CardTitle>
          </CardHeader>
          <CardContent className="!pt-0 !pb-2">
            {tokenSplitData.length === 0 ? (
              <div className="flex items-center justify-center h-[240px] text-white/20 text-xs">
                No data
              </div>
            ) : (
              <ResponsiveContainer width="100%" height={240}>
                <AreaChart
                  data={tokenSplitData}
                  margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
                >
                  <defs>
                    <linearGradient
                      id="colorInputTokens"
                      x1="0"
                      y1="0"
                      x2="0"
                      y2="1"
                    >
                      <stop offset="5%" stopColor="#7c3aed" stopOpacity={0.4} />
                      <stop offset="95%" stopColor="#7c3aed" stopOpacity={0} />
                    </linearGradient>
                    <linearGradient
                      id="colorOutputTokens"
                      x1="0"
                      y1="0"
                      x2="0"
                      y2="1"
                    >
                      <stop offset="5%" stopColor="#a78bfa" stopOpacity={0.4} />
                      <stop offset="95%" stopColor="#a78bfa" stopOpacity={0} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid
                    strokeDasharray="3 3"
                    stroke="rgba(255,255,255,0.06)"
                  />
                  <XAxis
                    dataKey="timestamp"
                    stroke="rgba(255,255,255,0.4)"
                    fontSize={11}
                    tickLine={false}
                    tickFormatter={(value) => dayjs(value).format(timeFmt)}
                  />
                  <YAxis
                    stroke="rgba(255,255,255,0.4)"
                    fontSize={11}
                    tickLine={false}
                    axisLine={false}
                    tickFormatter={(v) =>
                      v >= 1000 ? `${(v / 1000).toFixed(0)}k` : String(v)
                    }
                  />
                  <Tooltip content={<CustomTooltip />} />
                  <Legend
                    wrapperStyle={{ paddingTop: '8px' }}
                    formatter={(value) => (
                      <span className="text-xs text-white/70">{value}</span>
                    )}
                  />
                  <Area
                    type="monotone"
                    dataKey="input_tokens"
                    stackId="tokens"
                    stroke="#7c3aed"
                    fill="url(#colorInputTokens)"
                    strokeWidth={1.5}
                    name="Input Tokens"
                  />
                  <Area
                    type="monotone"
                    dataKey="output_tokens"
                    stackId="tokens"
                    stroke="#a78bfa"
                    fill="url(#colorOutputTokens)"
                    strokeWidth={1.5}
                    name="Output Tokens"
                  />
                </AreaChart>
              </ResponsiveContainer>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  )
}

function MetricCard({
  icon,
  label,
  value,
  isLoading,
}: {
  icon: React.ReactNode
  label: string
  value: string
  isLoading?: boolean
}) {
  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50 rounded">
      <CardContent className="">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <div className="p-2.5 rounded bg-brand-secondary-600/20 border border-brand-secondary-500/30">
              <div className="text-brand-secondary-300">{icon}</div>
            </div>
            <div className="min-w-0">
              <div className="text-xs text-white uppercase tracking-wide truncate">
                {label}
              </div>
            </div>
          </div>
          {isLoading ? (
            <div className="h-4 w-10 bg-brand-main-800/60 rounded animate-pulse" />
          ) : (
            <div className="text-sm font-semibold text-white">{value}</div>
          )}
        </div>
      </CardContent>
    </Card>
  )
}

function MetricChartCard({
  title,
  data,
  color,
  timeFmt,
  yFormatter,
  tooltipFormatter,
  summary,
  summaryLabel,
  height = 140,
}: {
  title: string
  data: Array<{ timestamp: number; value: number }>
  color: string
  timeFmt: string
  yFormatter: (v: number) => string
  tooltipFormatter: (v: number) => string
  summary: string
  summaryLabel: string
  height?: number
}) {
  const gradientId = `gradient-${title.replace(/\s+/g, '-')}`

}

function CustomTooltip({ active, payload, label }: any) {
  if (active && payload?.length) {
    return (
      <div className="rounded-lg border border-brand-main-600 bg-brand-main-800/95 backdrop-blur-sm p-3 shadow-lg">
        <div className="font-medium text-white text-xs mb-2">
          {dayjs(label).format('MMM D, YYYY HH:mm')}
        </div>
        <div className="space-y-1">
          {payload.map((item: any, index: number) => (
            <div
              key={index}
              className="flex items-center justify-between gap-4"
            >
              <div className="flex items-center gap-1.5">
                <div
                  className="h-2 w-2 rounded-full"
                  style={{ backgroundColor: item.color || item.stroke }}
                />
                <span className="text-white/60 text-xs">
                  {item.name || item.dataKey}
                </span>
              </div>
              <span className="text-white text-xs font-mono">
                {item.value !== undefined && item.value !== null
                  ? typeof item.value === 'number'
                    ? item.dataKey?.includes('cost') || item.name?.includes('$')
                      ? `$${item.value.toFixed(2)}`
                      : item.value >= 1000
                        ? `${(item.value / 1000).toFixed(1)}k`
                        : item.value.toFixed(2)
                    : item.value
                  : 'N/A'}
              </span>
            </div>
          ))}
        </div>
      </div>
    )
  }
  return null
}
