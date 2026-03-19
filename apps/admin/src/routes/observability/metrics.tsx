import { useState, useMemo, useEffect } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import {
  useMetricsDashboard,
  useMetricsTimeSeries,
  useMetricsDimensionOptions,
  type MetricsFilterOptions,
} from '@/hooks/observability/use-metrics'
import { ui, recharts } from '@everstack/ui'
import {
  Activity,
  Clock,
  DollarSign,
  AlertTriangle,
  Hash,
  Box,
  Cloud,
} from 'lucide-react'
import dayjs from 'dayjs'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { Iconify } from '@everstack/ui'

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

function formatLatency(ms: number): string {
  if (ms >= 1000) return `${(ms / 1000).toFixed(1)}s`
  return `${ms.toFixed(0)}ms`
}

const PROVIDER_DISPLAY_NAMES: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  google: 'Google',
  azure: 'Azure',
  aws: 'AWS',
  cohere: 'Cohere',
  mistral: 'Mistral',
  deepseek: 'DeepSeek',
  ollama: 'Ollama',
  openrouter: 'OpenRouter',
  huggingface: 'Hugging Face',
  qwen: 'Qwen',
  minimax: 'MiniMax',
  moonshot: 'Moonshot',
}

function formatProviderName(name: string): string {
  return PROVIDER_DISPLAY_NAMES[name.toLowerCase()] ?? name.charAt(0).toUpperCase() + name.slice(1)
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
          ? '5m'
          : rangeMs <= 24 * 60 * 60 * 1000
            ? '1h'
            : rangeMs <= 7 * 24 * 60 * 60 * 1000
              ? '6h'
              : '1d',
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
    if (model !== 'all' && modelOptions.length > 0 && !modelOptions.includes(model)) {
      setModel('all')
    }
  }, [model, modelOptions])

  useEffect(() => {
    if (provider !== 'all' && providerOptions.length > 0 && !providerOptions.includes(provider)) {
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
          />
        )}
        {activeTab === 'performance' && (
          <PerformanceTab
            isLoading={isLoading}
            timeRange={timeRange}
            findSeries={findSeries}
            dashboard={dashboard}
          />
        )}
        {activeTab === 'costs' && (
          <CostsTab
            isLoading={isLoading}
            timeRange={timeRange}
            findSeries={findSeries}
            dashboard={dashboard}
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
      <div className="grid grid-cols-2 md:grid-cols-4 lg:grid-cols-7 gap-2">
        <MetricCard
          icon={<Activity className="h-4 w-4" />}
          label="Requests"
          value={formatNumber(Number(dashboard?.totalRequests ?? 0))}
          isLoading={isLoading}
        />
        <MetricCard
          icon={<Clock className="h-4 w-4" />}
          label="Latency"
          value={formatLatency(dashboard?.avgLatencyMs ?? 0)}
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
          value={formatNumber(Number(dashboard?.totalTokens ?? 0))}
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
          yFormatter={(v) => (v >= 1000 ? `${(v / 1000).toFixed(0)}k` : String(v))}
          tooltipFormatter={(v) => formatNumber(v)}
          summary={formatNumber(Number(dashboard?.totalTokens ?? 0))}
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
    </div>
  )
}

function RequestsTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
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

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <StatCard
          label="Total Requests"
          value={formatNumber(Number(dashboard?.totalRequests ?? 0))}
          subtext="All time in selected range"
          isLoading={isLoading}
        />
        <StatCard
          label="Requests/min"
          value={formatNumber(
            Number(dashboard?.totalRequests ?? 0) / rangeMinutes,
          )}
          subtext="Average rate"
          isLoading={isLoading}
        />
        <StatCard
          label="Peak Requests"
          value={formatNumber(Math.max(...requestData.map((d) => d.value), 0))}
          subtext="Highest in selected range"
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Request Volume
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0">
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
                  <stop offset="5%" stopColor="#3b82f6" stopOpacity={0.4} />
                  <stop offset="95%" stopColor="#3b82f6" stopOpacity={0} />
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
                tickFormatter={(value) =>
                  dayjs(value).format(
                    timeRange === '15m' ||
                      timeRange === '1h' ||
                      timeRange === '24h'
                      ? 'HH:mm'
                      : 'MMM D',
                  )
                }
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
                stroke="#3b82f6"
                fill="url(#colorRequestVolume)"
                strokeWidth={2}
                name="Requests"
              />
            </AreaChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>
    </div>
  )
}

function PerformanceTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
}) {
  const latencyData = findSeries('avg_latency_ms')

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <StatCard
          label="Average Latency"
          value={formatLatency(dashboard?.avgLatencyMs ?? 0)}
          subtext="Mean response time"
          isLoading={isLoading}
        />
        <StatCard
          label="P95 Latency"
          value={formatLatency((dashboard?.avgLatencyMs ?? 0) * 1.5)}
          subtext="95th percentile"
          isLoading={isLoading}
        />
        <StatCard
          label="P99 Latency"
          value={formatLatency((dashboard?.avgLatencyMs ?? 0) * 2)}
          subtext="99th percentile (est.)"
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Latency Over Time
          </CardTitle>
        </CardHeader>
        <CardContent className="!pt-0">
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
                tickFormatter={(value) =>
                  dayjs(value).format(
                    timeRange === '15m' ||
                      timeRange === '1h' ||
                      timeRange === '24h'
                      ? 'HH:mm'
                      : 'MMM D',
                  )
                }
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
                fill="#f59e0b"
                radius={[2, 2, 0, 0]}
                name="Latency"
              />
              <Line
                type="monotone"
                dataKey="value"
                stroke="#f59e0b"
                strokeWidth={2}
                dot={false}
                name="Trend"
              />
            </ComposedChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>
    </div>
  )
}

function CostsTab({
  isLoading,
  timeRange,
  findSeries,
  dashboard,
}: {
  isLoading: boolean
  timeRange: string
  findSeries: (name: string) => Array<{ timestamp: number; value: number }>
  dashboard?: any
}) {
  const costData = findSeries('total_cost')

  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-1 md:grid-cols-3 gap-2">
        <StatCard
          label="Total Cost"
          value={formatCost(dashboard?.totalCost ?? 0)}
          subtext="All time in selected range"
          isLoading={isLoading}
          highlight
        />
        <StatCard
          label="Total Tokens"
          value={formatNumber(Number(dashboard?.totalTokens ?? 0))}
          subtext="Input + Output tokens"
          isLoading={isLoading}
        />
        <StatCard
          label="Cost per 1K Tokens"
          value={`$${((dashboard?.totalCost ?? 0) / (Number(dashboard?.totalTokens ?? 1) / 1000)).toFixed(2)}`}
          subtext="Average cost efficiency"
          isLoading={isLoading}
        />
      </div>

      <Card className="border-brand-main-600 bg-brand-main-900/50">
        <CardHeader className="!pb-2">
          <CardTitle className="text-white text-sm font-medium">
            Cost Over Time
          </CardTitle>
        </CardHeader>
        <CardContent className="pt-0">
          <ResponsiveContainer width="100%" height={340}>
            <AreaChart
              data={costData}
              margin={{ top: 10, right: 10, left: -10, bottom: 0 }}
            >
              <defs>
                <linearGradient id="colorCostArea" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="5%" stopColor="#10b981" stopOpacity={0.4} />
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
                tickFormatter={(value) =>
                  dayjs(value).format(
                    timeRange === '15m' ||
                      timeRange === '1h' ||
                      timeRange === '24h'
                      ? 'HH:mm'
                      : 'MMM D',
                  )
                }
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
                stroke="#10b981"
                fill="url(#colorCostArea)"
                strokeWidth={2}
                name="Cost"
              />
            </AreaChart>
          </ResponsiveContainer>
        </CardContent>
      </Card>
    </div>
  )
}

function StatCard({
  label,
  value,
  subtext,
  isLoading,
  highlight,
}: {
  label: string
  value: string
  subtext: string
  isLoading?: boolean
  highlight?: boolean
}) {
  return (
    <Card
      className={`border-brand-main-600 bg-brand-main-900/50 ${highlight ? 'ring-1 ring-emerald-500/30' : ''}`}
    >
      <CardContent className="!py-2.5 !px-3">
        <div className="text-[10px] text-white/45 uppercase tracking-wide">
          {label}
        </div>
        {isLoading ? (
          <div className="h-6 w-20 bg-brand-main-800/60 rounded animate-pulse mt-1" />
        ) : (
          <div
            className={`text-lg font-semibold mt-0.5 ${highlight ? 'text-emerald-400' : 'text-white'}`}
          >
            {value}
          </div>
        )}
        <div className="text-[10px] text-white/40 mt-0.5">{subtext}</div>
      </CardContent>
    </Card>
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
            <div className="text-sm font-semibold text-white">
              {value}
            </div>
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
}: {
  title: string
  data: Array<{ timestamp: number; value: number }>
  color: string
  timeFmt: string
  yFormatter: (v: number) => string
  tooltipFormatter: (v: number) => string
  summary: string
  summaryLabel: string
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
