import { recharts } from '@everstacklabs/ui'
import { useMemo } from 'react'
import dayjs from 'dayjs'
import type { AnalyticsBucket } from '@/server/memory'

const { BarChart, Bar, XAxis, CartesianGrid, ResponsiveContainer, Tooltip } = recharts

interface MemoryAnalyticsChartProps {
    buckets: AnalyticsBucket[]
}

interface ChartPoint {
    timestamp: number
    date: string
    query: number
    store: number
    delete: number
    error: number
}

function getTickFormat(buckets: AnalyticsBucket[]): string {
    if (buckets.length < 2) return 'HH:mm'
    const first = new Date(buckets[0].timestamp).getTime()
    const last = new Date(buckets[buckets.length - 1].timestamp).getTime()
    const duration = last - first
    if (duration <= 86400000) return 'HH:mm'
    if (duration <= 604800000) return 'MMM D HH:mm'
    return 'MMM D'
}

export function MemoryAnalyticsChart({ buckets }: MemoryAnalyticsChartProps) {
    const chartData = useMemo<ChartPoint[]>(() => {
        return buckets.map((b) => {
            const ts = new Date(b.timestamp).getTime()
            return {
                timestamp: ts,
                date: dayjs(ts).format('MMM D HH:mm'),
                query: b.queryCount ?? 0,
                store: b.storeCount ?? 0,
                delete: b.deleteCount ?? 0,
                error: b.errorCount ?? 0,
            }
        })
    }, [buckets])

    const tickFormat = useMemo(() => getTickFormat(buckets), [buckets])

    const xTicks = useMemo(() => {
        if (chartData.length <= 12) return chartData.map((d) => d.timestamp)
        const min = chartData[0].timestamp
        const max = chartData[chartData.length - 1].timestamp
        const step = (max - min) / 12
        return Array.from({ length: 12 }, (_, i) => {
            const target = min + step * i
            return chartData.reduce((prev, curr) =>
                Math.abs(curr.timestamp - target) < Math.abs(prev.timestamp - target) ? curr : prev
            ).timestamp
        })
    }, [chartData])

    const xDomain = useMemo(() => {
        if (chartData.length === 0) return [0, 1]
        return [chartData[0].timestamp, chartData[chartData.length - 1].timestamp]
    }, [chartData])

    const chartConfig = {
        query: { label: 'Queries', color: 'var(--color-brand-secondary-600)' },
        store: { label: 'Stores', color: 'var(--chart-2)' },
        delete: { label: 'Deletes', color: 'var(--chart-3)' },
        error: { label: 'Errors', color: 'var(--chart-1)' },
    }

    const CustomTooltip = ({ active, payload }: any) => {
        if (active && payload?.length) {
            const point = payload[0].payload
            const displayDate = dayjs(point.timestamp).format('MMM D, HH:mm')

            return (
                <div className="rounded-md border border-brand-main-700 bg-brand-main-800 p-2 shadow-sm">
                    <div className="grid gap-1">
                        <div className="font-medium text-white">{displayDate}</div>
                        {Object.entries(chartConfig).map(([key, cfg]) => {
                            const val = point[key]
                            if (!val) return null
                            return (
                                <div key={key} className="flex items-center gap-2">
                                    <div
                                        className="h-2.5 w-2.5 rounded-full"
                                        style={{ backgroundColor: cfg.color }}
                                    />
                                    <span className="text-sm text-white">
                                        {val} {cfg.label.toLowerCase()}
                                    </span>
                                </div>
                            )
                        })}
                    </div>
                </div>
            )
        }
        return null
    }

    if (chartData.length === 0) {
        return (
            <div className="flex flex-col items-center justify-center h-[150px]">
                <p className="text-sm text-white/40">No analytics data for this time range.</p>
            </div>
        )
    }

    return (
        <div className="w-full bg-brand-main-950 select-none">
            <div className="py-4 px-2">
                <ResponsiveContainer width="100%" height={150}>
                    <BarChart data={chartData} margin={{ top: 5, right: 5, left: 5, bottom: 5 }}>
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
                            tickFormatter={(value: number) => dayjs(value).format(tickFormat)}
                        />
                        <Tooltip content={<CustomTooltip />} wrapperStyle={{ outline: 'none' }} />
                        <Bar
                            dataKey="query"
                            stackId="ops"
                            fill={chartConfig.query.color}
                            radius={[0, 0, 0, 0]}
                            barSize={8}
                        />
                        <Bar
                            dataKey="store"
                            stackId="ops"
                            fill={chartConfig.store.color}
                            radius={[0, 0, 0, 0]}
                            barSize={8}
                        />
                        <Bar
                            dataKey="delete"
                            stackId="ops"
                            fill={chartConfig.delete.color}
                            radius={[0, 0, 0, 0]}
                            barSize={8}
                        />
                        <Bar
                            dataKey="error"
                            stackId="ops"
                            fill={chartConfig.error.color}
                            radius={[4, 4, 0, 0]}
                            barSize={8}
                        />
                    </BarChart>
                </ResponsiveContainer>
            </div>
        </div>
    )
}
