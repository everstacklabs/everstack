import { useState, useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import {
  useOutcomeDashboard,
  useOutcomeTimeSeries,
  type OutcomeFilterOptions,
} from '@/hooks/observability/use-outcomes'
import { ui, recharts } from '@everstack/ui'
import {
  CheckCircle,
  Wrench,
  Shield,
  HeartPulse,
  Gauge,
  Container,
  BarChart3,
  Users,
} from 'lucide-react'
import dayjs from 'dayjs'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'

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
  XAxis,
  YAxis,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
} = recharts

export const Route = createFileRoute('/observability/reports')({
  component: OutcomeDashboardPage,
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

function formatPercent(v: number): string {
  return `${(v * 100).toFixed(1)}%`
}

function formatNumber(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return n.toFixed(0)
}

// Score definitions for the trend charts
const SCORE_CHARTS = [
  {
    name: 'task_completion.finished',
    label: 'Task Completion',
    aggregation: 'rate_true',
    color: '#22c55e',
    format: 'percent',
  },
  {
    name: 'tool_quality.success_rate',
    label: 'Tool Success Rate',
    aggregation: 'avg',
    color: '#3b82f6',
    format: 'percent',
  },
  {
    name: 'policy.compliant',
    label: 'Policy Compliance',
    aggregation: 'rate_true',
    color: '#a855f7',
    format: 'percent',
  },
  {
    name: 'task_completion.efficiency',
    label: 'Iteration Efficiency',
    aggregation: 'avg',
    color: '#f59e0b',
    format: 'percent',
  },
  {
    name: 'loop_health.looping',
    label: 'Loop Detection',
    aggregation: 'rate_true',
    color: '#ef4444',
    format: 'percent',
  },
  {
    name: 'sandbox_hygiene.exit_code_rate',
    label: 'Sandbox Success',
    aggregation: 'avg',
    color: '#06b6d4',
    format: 'percent',
  },
] as const

function OutcomeDashboardPage() {
  const [timeRange, setTimeRange] = useState('24h')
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
    return {
      startTime: new Date(now.getTime() - rangeMs).toISOString(),
      endTime: now.toISOString(),
      interval:
        rangeMs <= 6 * 60 * 60 * 1000
          ? '5m'
          : rangeMs <= 24 * 60 * 60 * 1000
            ? 'hour'
            : rangeMs <= 7 * 24 * 60 * 60 * 1000
              ? '6h'
              : '1d',
    } satisfies OutcomeFilterOptions
  }, [timeRange])

  const { data: dashResp, isLoading } = useOutcomeDashboard(filters)
  const dashboard = dashResp?.dashboard

  return (
    <div className="flex flex-col h-full w-full overflow-hidden">
      <div className="flex-shrink-0 border-b border-brand-main-700 bg-brand-main-900/50 px-3 py-1.5">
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
                value="trends"
              >
                Trends
              </TabsTrigger>
              <TabsTrigger
                className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
                value="scores"
              >
                Score Breakdown
              </TabsTrigger>
            </TabsList>
          </Tabs>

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

      <div className="flex-1 min-h-0 overflow-y-auto">
        {activeTab === 'overview' && (
          <OverviewTab
            dashboard={dashboard}
            isLoading={isLoading}
          />
        )}
        {activeTab === 'trends' && (
          <TrendsTab filters={filters} timeRange={timeRange} />
        )}
        {activeTab === 'scores' && (
          <ScoreBreakdownTab
            scores={dashResp?.scores ?? []}
            isLoading={isLoading}
          />
        )}
      </div>
    </div>
  )
}

// ── Overview Tab ────────────────────────────────────────────────────

function OverviewTab({
  dashboard,
  isLoading,
}: {
  dashboard?: any
  isLoading: boolean
}) {
  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-2 md:grid-cols-4 gap-2">
        <KPICard
          icon={<CheckCircle className="h-4 w-4" />}
          label="Task Completion"
          value={formatPercent(dashboard?.taskCompletionRate ?? 0)}
          color="text-emerald-400"
          bgColor="bg-emerald-500/10 border-emerald-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<Wrench className="h-4 w-4" />}
          label="Tool Success"
          value={formatPercent(dashboard?.toolSuccessRate ?? 0)}
          color="text-blue-400"
          bgColor="bg-blue-500/10 border-blue-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<Shield className="h-4 w-4" />}
          label="Policy Compliance"
          value={formatPercent(dashboard?.policyComplianceRate ?? 0)}
          color="text-purple-400"
          bgColor="bg-purple-500/10 border-purple-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<HeartPulse className="h-4 w-4" />}
          label="Loop Health"
          value={formatPercent(dashboard?.loopHealthRate ?? 0)}
          color="text-rose-400"
          bgColor="bg-rose-500/10 border-rose-500/20"
          isLoading={isLoading}
        />
      </div>

      <div className="grid grid-cols-2 md:grid-cols-4 gap-2">
        <KPICard
          icon={<Gauge className="h-4 w-4" />}
          label="Iteration Efficiency"
          value={formatPercent(dashboard?.iterationEfficiency ?? 0)}
          color="text-amber-400"
          bgColor="bg-amber-500/10 border-amber-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<Container className="h-4 w-4" />}
          label="Sandbox Success"
          value={formatPercent(dashboard?.sandboxSuccessRate ?? 0)}
          color="text-cyan-400"
          bgColor="bg-cyan-500/10 border-cyan-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<BarChart3 className="h-4 w-4" />}
          label="Total Evaluations"
          value={formatNumber(Number(dashboard?.totalEvaluations ?? 0))}
          color="text-white"
          bgColor="bg-brand-secondary-500/10 border-brand-secondary-500/20"
          isLoading={isLoading}
        />
        <KPICard
          icon={<Users className="h-4 w-4" />}
          label="Unique Sessions"
          value={formatNumber(Number(dashboard?.uniqueSessions ?? 0))}
          color="text-white"
          bgColor="bg-brand-secondary-500/10 border-brand-secondary-500/20"
          isLoading={isLoading}
        />
      </div>

      {Number(dashboard?.totalEvaluations ?? 0) === 0 && !isLoading && (
        <Card className="border-brand-main-600 bg-brand-main-900/50">
          <CardContent className="!py-8 text-center">
            <BarChart3 className="h-8 w-8 text-white/20 mx-auto mb-3" />
            <div className="text-white/50 text-sm">
              No evaluation data yet
            </div>
            <div className="text-white/30 text-xs mt-1">
              Outcome scores are generated automatically from agent turns.
              Run some agent sessions to see data here.
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  )
}

// ── Trends Tab ──────────────────────────────────────────────────────

function TrendsTab({
  filters,
  timeRange,
}: {
  filters: OutcomeFilterOptions
  timeRange: string
}) {
  return (
    <div className="p-3 space-y-3">
      <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
        {SCORE_CHARTS.map((chart) => (
          <ScoreTrendChart
            key={chart.name}
            filters={filters}
            scoreName={chart.name}
            label={chart.label}
            aggregation={chart.aggregation}
            color={chart.color}
            format={chart.format}
            timeRange={timeRange}
          />
        ))}
      </div>
    </div>
  )
}

function ScoreTrendChart({
  filters,
  scoreName,
  label,
  aggregation,
  color,
  format,
  timeRange,
}: {
  filters: OutcomeFilterOptions
  scoreName: string
  label: string
  aggregation: string
  color: string
  format: string
  timeRange: string
}) {
  const { data: tsResp } = useOutcomeTimeSeries(filters, scoreName, aggregation)
  const series = tsResp?.series ?? []

  const chartData = useMemo(() => {
    if (series.length === 0) return []
    const buckets = series[0]?.buckets ?? []
    return buckets
      .map((b: any) => ({
        timestamp: new Date(tsToISO(b.timestamp)).getTime(),
        value: b.value ?? 0,
      }))
      .sort((a: any, b: any) => a.timestamp - b.timestamp)
  }, [series])

  const latest = chartData.length > 0 ? chartData[chartData.length - 1].value : 0
  const gradientId = `gradient-${scoreName.replace(/\./g, '-')}`

}

// ── Score Breakdown Tab ─────────────────────────────────────────────

function ScoreBreakdownTab({
  scores,
  isLoading,
}: {
  scores: any[]
  isLoading: boolean
}) {
  if (isLoading) {
    return (
      <div className="p-3 space-y-2">
        {[...Array(6)].map((_, i) => (
          <div
            key={i}
            className="h-16 bg-brand-main-800/40 rounded animate-pulse"
          />
        ))}
      </div>
    )
  }

  if (scores.length === 0) {
    return (
      <div className="p-3">
        <Card className="border-brand-main-600 bg-brand-main-900/50">
          <CardContent className="!py-8 text-center">
            <div className="text-white/50 text-sm">No score data available</div>
          </CardContent>
        </Card>
      </div>
    )
  }

  return (
    <div className="p-3 space-y-2">
      <div className="grid grid-cols-12 gap-2 px-3 text-[10px] text-white/40 uppercase tracking-wide">
        <div className="col-span-3">Score</div>
        <div className="col-span-1 text-right">Count</div>
        <div className="col-span-1 text-right">Mean</div>
        <div className="col-span-1 text-right">Min</div>
        <div className="col-span-1 text-right">Max</div>
        <div className="col-span-1 text-right">P50</div>
        <div className="col-span-1 text-right">P95</div>
        <div className="col-span-1 text-right">Pass Rate</div>
        <div className="col-span-2"></div>
      </div>
      {scores.map((score: any) => (
        <ScoreRow key={score.scoreName} score={score} />
      ))}
    </div>
  )
}

function ScoreRow({ score }: { score: any }) {
  const passRate = score.passRate ?? 0
  const barWidth = Math.min(passRate * 100, 100)
  const barColor =
    passRate >= 0.8
      ? 'bg-emerald-500/60'
      : passRate >= 0.5
        ? 'bg-amber-500/60'
        : 'bg-red-500/60'

  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50">
      <CardContent className="!py-2 !px-3">
        <div className="grid grid-cols-12 gap-2 items-center">
          <div className="col-span-3">
            <div className="text-white text-xs font-medium truncate">
              {score.scoreName}
            </div>
            <div className="text-white/30 text-[10px]">{score.dataType}</div>
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {formatNumber(Number(score.count ?? 0))}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {(score.mean ?? 0).toFixed(2)}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {(score.min ?? 0).toFixed(2)}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {(score.max ?? 0).toFixed(2)}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {(score.p50 ?? 0).toFixed(2)}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {(score.p95 ?? 0).toFixed(2)}
          </div>
          <div className="col-span-1 text-right text-white/70 text-xs font-mono">
            {formatPercent(passRate)}
          </div>
          <div className="col-span-2">
            <div className="h-1.5 bg-brand-main-800 rounded-full overflow-hidden">
              <div
                className={`h-full ${barColor} rounded-full transition-all`}
                style={{ width: `${barWidth}%` }}
              />
            </div>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}

// ── Shared Components ───────────────────────────────────────────────

function KPICard({
  icon,
  label,
  value,
  color,
  bgColor,
  isLoading,
}: {
  icon: React.ReactNode
  label: string
  value: string
  color: string
  bgColor: string
  isLoading?: boolean
}) {
  return (
    <Card className="border-brand-main-600 bg-brand-main-900/50">
      <CardContent className="!py-3 !px-3">
        <div className="flex items-center gap-3">
          <div className={`p-2 rounded border ${bgColor}`}>
            <div className={color}>{icon}</div>
          </div>
          <div className="min-w-0 flex-1">
            <div className="text-[10px] text-white/45 uppercase tracking-wide truncate">
              {label}
            </div>
            {isLoading ? (
              <div className="h-5 w-16 bg-brand-main-800/60 rounded animate-pulse mt-1" />
            ) : (
              <div className={`text-lg font-semibold ${color}`}>{value}</div>
            )}
          </div>
        </div>
      </CardContent>
    </Card>
  )
}

function ScoreTooltip({ active, payload, label, format }: any) {
  if (active && payload?.length) {
    const value = payload[0]?.value ?? 0
    return (
      <div className="rounded-lg border border-brand-main-600 bg-brand-main-800/95 backdrop-blur-sm p-3 shadow-lg">
        <div className="font-medium text-white text-xs mb-1">
          {dayjs(label).format('MMM D, YYYY HH:mm')}
        </div>
        <div className="flex items-center gap-2">
          <div
            className="h-2 w-2 rounded-full"
            style={{ backgroundColor: payload[0]?.color || payload[0]?.stroke }}
          />
          <span className="text-white text-xs font-mono">
            {format === 'percent' ? formatPercent(value) : value.toFixed(3)}
          </span>
        </div>
      </div>
    )
  }
  return null
}
