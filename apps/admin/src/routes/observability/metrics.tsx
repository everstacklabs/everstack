import { useState, useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useMetricsDashboard, useMetricsTimeSeries, type MetricsFilterOptions } from '@/hooks/observability/use-metrics'
import { ui, recharts } from '@everstack/ui'
import { Activity, Clock, DollarSign, AlertTriangle, Hash, Box, Cloud } from 'lucide-react'
import dayjs from 'dayjs'

type ProtoTimestamp = { seconds?: bigint | number; nanos?: number; toDate?: () => Date }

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
} = ui

const { BarChart, Bar, XAxis, YAxis, CartesianGrid, ResponsiveContainer, Tooltip } = recharts

export const Route = createFileRoute('/observability/metrics')({
    component: MetricsDashboardPage,
})

function tsToISO(ts: ProtoTimestamp | undefined): string {
    if (!ts) return ''
    if (typeof ts.toDate === 'function') return ts.toDate().toISOString()
    const seconds = typeof ts.seconds === 'bigint' ? Number(ts.seconds) : Number(ts.seconds ?? 0)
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

function MetricsDashboardPage() {
    const [timeRange, setTimeRange] = useState('24h')
    const [model, setModel] = useState<string>('all')
    const [provider, setProvider] = useState<string>('all')

    const filters = useMemo(() => {
        const hoursMap: Record<string, number> = { '1h': 1, '6h': 6, '24h': 24, '7d': 168, '30d': 720 }
        const hours = hoursMap[timeRange] ?? 24
        const now = new Date()
        // Round to the nearest minute so the value doesn't change on every render
        now.setSeconds(0, 0)
        const startTime = new Date(now.getTime() - hours * 60 * 60 * 1000).toISOString()
        const endTime = now.toISOString()

        return {
            startTime,
            endTime,
            model: model !== 'all' ? model : undefined,
            provider: provider !== 'all' ? provider : undefined,
            interval: hours <= 6 ? '5m' : hours <= 24 ? '1h' : hours <= 168 ? '6h' : '1d',
        } satisfies MetricsFilterOptions
    }, [timeRange, model, provider])

    const { data: dashboardResp, isLoading } = useMetricsDashboard(filters)
    const { data: timeseriesResp } = useMetricsTimeSeries(filters)

    const dashboard = dashboardResp?.dashboard
    const series = timeseriesResp?.series ?? []

    const findSeries = (name: string) =>
        series.find((s) => s.metricName === name)?.buckets?.map((b) => ({
            timestamp: new Date(tsToISO(b.timestamp)).getTime(),
            value: b.value ?? 0,
        })).sort((a, b) => a.timestamp - b.timestamp) ?? []

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {/* Filter bar */}
            <div className="flex items-center justify-end gap-3 px-6 py-3 border-b border-brand-main-500 rounded-md">
                <Select value={provider} onValueChange={setProvider}>
                    <SelectTrigger className="w-[140px] border-brand-main-700 bg-brand-main-900/60 text-white">
                        <SelectValue placeholder="All Providers" />
                    </SelectTrigger>
                    <SelectContent className="bg-brand-main-900/60 border-brand-main-700">
                        <SelectItem value="all">All Providers</SelectItem>
                        <SelectItem value="openai">OpenAI</SelectItem>
                        <SelectItem value="anthropic">Anthropic</SelectItem>
                        <SelectItem value="google">Google</SelectItem>
                        <SelectItem value="cohere">Cohere</SelectItem>
                    </SelectContent>
                </Select>
                <Select value={model} onValueChange={setModel}>
                    <SelectTrigger className="w-[160px] border-brand-main-700 bg-brand-main-900/60 text-white">
                        <SelectValue placeholder="All Models" />
                    </SelectTrigger>
                    <SelectContent className="bg-brand-main-900/60 border-brand-main-700">
                        <SelectItem value="all">All Models</SelectItem>
                        <SelectItem value="gpt-4o">gpt-4o</SelectItem>
                        <SelectItem value="gpt-4o-mini">gpt-4o-mini</SelectItem>
                        <SelectItem value="claude-3.5-sonnet">claude-3.5-sonnet</SelectItem>
                        <SelectItem value="claude-3-haiku">claude-3-haiku</SelectItem>
                    </SelectContent>
                </Select>
                <Select value={timeRange} onValueChange={setTimeRange}>
                    <SelectTrigger className="w-[100px] border-brand-main-700 bg-brand-main-900/60 text-white">
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent className="bg-brand-main-900/60 border-brand-main-700">
                        <SelectItem value="1h">1h</SelectItem>
                        <SelectItem value="6h">6h</SelectItem>
                        <SelectItem value="24h">24h</SelectItem>
                        <SelectItem value="7d">7d</SelectItem>
                        <SelectItem value="30d">30d</SelectItem>
                    </SelectContent>
                </Select>
            </div>

            {/* Content */}
            <div className="flex-1 min-h-0 overflow-y-auto px-6 py-4 space-y-4">
                {/* Summary Cards */}
                <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                    <MetricCard
                        icon={<Activity className="h-4 w-4" />}
                        label="Total Requests"
                        value={formatNumber(Number(dashboard?.totalRequests ?? 0))}
                        isLoading={isLoading}
                    />
                    <MetricCard
                        icon={<Clock className="h-4 w-4" />}
                        label="Avg Latency"
                        value={formatLatency(dashboard?.avgLatencyMs ?? 0)}
                        isLoading={isLoading}
                    />
                    <MetricCard
                        icon={<DollarSign className="h-4 w-4" />}
                        label="Total Cost"
                        value={formatCost(dashboard?.totalCost ?? 0)}
                        isLoading={isLoading}
                    />
                    <MetricCard
                        icon={<AlertTriangle className="h-4 w-4" />}
                        label="Error Rate"
                        value={`${((dashboard?.errorRate ?? 0) * 100).toFixed(1)}%`}
                        isLoading={isLoading}
                        variant={dashboard && dashboard.errorRate > 0.05 ? 'danger' : 'default'}
                    />
                </div>

                {/* Secondary metrics */}
                <div className="grid grid-cols-3 gap-4">
                    <MetricCard
                        icon={<Hash className="h-4 w-4" />}
                        label="Total Tokens"
                        value={formatNumber(Number(dashboard?.totalTokens ?? 0))}
                        isLoading={isLoading}
                    />
                    <MetricCard
                        icon={<Box className="h-4 w-4" />}
                        label="Unique Models"
                        value={String(dashboard?.uniqueModels ?? 0)}
                        isLoading={isLoading}
                    />
                    <MetricCard
                        icon={<Cloud className="h-4 w-4" />}
                        label="Unique Providers"
                        value={String(dashboard?.uniqueProviders ?? 0)}
                        isLoading={isLoading}
                    />
                </div>

                {/* Time series charts */}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                    <TimeSeriesCard title="Requests Over Time" data={findSeries('request_count')} unit="" timeRange={timeRange} />
                    <TimeSeriesCard title="Latency Over Time" data={findSeries('avg_latency_ms')} unit="ms" timeRange={timeRange} />
                    <TimeSeriesCard title="Cost Over Time" data={findSeries('total_cost')} unit="$" timeRange={timeRange} />
                    <TimeSeriesCard title="Tokens Over Time" data={findSeries('total_tokens')} unit="" timeRange={timeRange} />
                </div>
            </div>
        </div>
    )
}

function MetricCard({ icon, label, value, isLoading, variant = 'default' }: {
    icon: React.ReactNode
    label: string
    value: string
    isLoading?: boolean
    variant?: 'default' | 'danger'
}) {
    return (
        <Card className="border-brand-main-500 rounded-md">
            <CardContent className="">
                <div className="flex items-center gap-2 text-white/60 text-sm mb-1">
                    {icon}
                    {label}
                </div>
                <div className={`text-2xl font-bold ${variant === 'danger' ? 'text-red-400' : 'text-white'}`}>
                    {isLoading ? (
                        <div className="h-8 w-20 bg-brand-main-900/60 rounded animate-pulse" />
                    ) : (
                        value
                    )}
                </div>
            </CardContent>
        </Card>
    )
}

function TimeSeriesCard({ title, data, unit, timeRange }: {
    title: string
    data: Array<{ timestamp: number; value: number }>
    unit: string
    timeRange: string
}) {
    const formatValue = (v: number) =>
        unit === '$' ? `$${v.toFixed(2)}` : `${v.toFixed(1)}${unit}`

    const tickFormat = useMemo(() => {
        const hoursMap: Record<string, number> = { '1h': 1, '6h': 6, '24h': 24, '7d': 168, '30d': 720 }
        const hours = hoursMap[timeRange] ?? 24
        if (hours <= 24) return 'HH:mm'
        if (hours <= 168) return 'MMM D HH:mm'
        return 'MMM D'
    }, [timeRange])

    const xTicks = useMemo(() => {
        if (data.length === 0) return []
        if (data.length <= 8) return data.map(d => d.timestamp)
        const min = data[0].timestamp
        const max = data[data.length - 1].timestamp
        const range = max - min
        const step = range / 7
        return Array.from({ length: 8 }, (_, i) => {
            const target = min + step * i
            return data.reduce((prev, curr) =>
                Math.abs(curr.timestamp - target) < Math.abs(prev.timestamp - target) ? curr : prev
            ).timestamp
        })
    }, [data])

    const xDomain = useMemo(() => {
        if (data.length === 0) return [0, 1]
        return [data[0].timestamp, data[data.length - 1].timestamp]
    }, [data])

    const yTickFormatter = (v: number) => {
        if (unit === '$') {
            if (v >= 1000) return `$${(v / 1000).toFixed(0)}k`
            if (v >= 1) return `$${v.toFixed(0)}`
            return `$${v.toFixed(2)}`
        }
        if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(0)}M`
        if (v >= 1_000) return `${(v / 1_000).toFixed(0)}k`
        return `${v}`
    }

    const CustomTooltip = ({ active, payload }: any) => {
        if (active && payload?.length) {
            const point = payload[0].payload
            return (
                <div className="rounded-md border border-brand-main-700 bg-brand-main-800 p-2 shadow-sm">
                    <div className="font-medium text-white text-xs">{dayjs(point.timestamp).format('MMM D, HH:mm')}</div>
                    <div className="flex items-center gap-2 mt-1">
                        <div className="h-2.5 w-2.5 rounded-full" style={{ backgroundColor: 'var(--color-brand-secondary-600)' }} />
                        <span className="text-sm text-white">{formatValue(point.value)}</span>
                    </div>
                </div>
            )
        }
        return null
    }

    const CustomCursor = (props: any) => {
        const { x, y, width, height } = props
        const newWidth = 9
        const centerX = x + width / 2
        const newX = centerX - newWidth / 2
        return (
            <rect
                x={newX}
                y={y}
                width={newWidth}
                height={height}
                fill="oklch(0.25 0.138 281.71)"
                opacity={0.5}
                style={{ pointerEvents: 'none' }}
            />
        )
    }

    return (
        <Card className="border-brand-main-500 rounded-md">
            <CardHeader className="pb-2">
                <div className="flex items-center justify-between">
                    <CardTitle className="text-white text-sm">{title}</CardTitle>
                    <span className="text-xs text-white/40">
                        {data.length > 0 ? formatValue(data.reduce((s, d) => s + d.value, 0)) : formatValue(0)}
                    </span>
                </div>
            </CardHeader>
            <CardContent>
                <div className="w-full bg-brand-main-950">
                    <ResponsiveContainer width="100%" height={150}>
                        <BarChart data={data} margin={{ top: 5, right: 5, left: 5, bottom: 5 }}>
                            <CartesianGrid strokeDasharray="3 3" stroke="var(--color-brand-main-600)" />
                            <XAxis
                                dataKey="timestamp"
                                type="number"
                                scale="time"
                                domain={xDomain}
                                ticks={xTicks}
                                stroke="var(--color-brand-main-400)"
                                strokeWidth={0}
                                fontSize={12}
                                tickLine={false}
                                axisLine
                                tickMargin={8}
                                tick={{ fill: 'rgba(255,255,255,0.5)' }}
                                tickFormatter={(value: number) => dayjs(value).format(tickFormat)}
                            />
                            <YAxis
                                stroke="var(--color-brand-main-400)"
                                strokeWidth={0}
                                fontSize={11}
                                tickLine={false}
                                axisLine={false}
                                tick={{ fill: 'rgba(255,255,255,0.5)' }}
                                tickFormatter={yTickFormatter}
                                width={40}
                            />
                            <Tooltip
                                content={<CustomTooltip />}
                                wrapperStyle={{ outline: 'none' }}
                                cursor={<CustomCursor />}
                            />
                            <Bar
                                dataKey="value"
                                fill="var(--color-brand-secondary-600)"
                                radius={[2, 2, 0, 0]}
                                barSize={8}
                            />
                        </BarChart>
                    </ResponsiveContainer>
                </div>
                {data.length === 0 && (
                    <div className="text-center text-white/30 text-xs py-2">No data</div>
                )}
            </CardContent>
        </Card>
    )
}
