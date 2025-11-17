import { recharts } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { useMemo } from 'react'
import dayjs from 'dayjs'

const { BarChart, Bar, XAxis, CartesianGrid, ResponsiveContainer, Tooltip } = recharts

interface TracesChartProps {
    traces: Trace[]
    from: string
    to: string
    activeChart?: 'total' | 'success' | 'error'
    onChartChange?: (chart: 'total' | 'success' | 'error') => void
    totals?: { total: number; success: number; error: number }
}

function getTimestampMs(trace: Trace): number {
    if (!trace.startTime) return 0
    const seconds = Number(trace.startTime.seconds || 0)
    const nanos = Number(trace.startTime.nanos || 0)
    return seconds * 1000 + Math.floor(nanos / 1_000_000)
}

function groupTracesByTimeInterval(
    traces: Trace[],
    from: string,
    to: string
): Array<{ date: string; timestamp: number; total: number; success: number; error: number }> {
    const fromDate = new Date(from)
    const toDate = new Date(to)
    const duration = toDate.getTime() - fromDate.getTime()

    let intervalMs: number
    let dateFormat: string

    if (duration <= 3600000) {
        intervalMs = 60000
        dateFormat = 'HH:mm'
    } else if (duration <= 86400000) {
        intervalMs = 300000
        dateFormat = 'HH:mm'
    } else if (duration <= 604800000) {
        intervalMs = 3600000
        dateFormat = 'MMM D HH:mm'
    } else if (duration <= 2592000000) {
        intervalMs = 21600000
        dateFormat = 'MMM D'
    } else {
        intervalMs = 86400000
        dateFormat = 'MMM D'
    }

    const buckets = new Map<number, { total: number; success: number; error: number }>()
    const startTime = Math.floor(fromDate.getTime() / intervalMs) * intervalMs

    for (let current = startTime; current <= toDate.getTime(); current += intervalMs) {
        buckets.set(current, { total: 0, success: 0, error: 0 })
    }

    traces.forEach((trace) => {
        const timestampMs = getTimestampMs(trace)
        if (timestampMs < fromDate.getTime() || timestampMs > toDate.getTime()) return

        const bucketTime = Math.floor(timestampMs / intervalMs) * intervalMs
        const bucket = buckets.get(bucketTime)
        if (!bucket) return

        bucket.total++
        const hasError = (trace as any).errorCount > 0 || trace.status === 'error'
        hasError ? bucket.error++ : bucket.success++
    })

    return Array.from(buckets.entries())
        .map(([timestamp, { total, success, error }]) => ({
            timestamp,
            date: dayjs(timestamp).format(dateFormat),
            total,
            success,
            error,
        }))
        .sort((a, b) => a.timestamp - b.timestamp)
}

export function TracesChart({ traces, from, to, activeChart = 'total' }: TracesChartProps) {
    const chartData = useMemo(() => groupTracesByTimeInterval(traces, from, to), [traces, from, to])

    const xTicks = useMemo(() => {
        if (chartData.length === 0) return []

        const minTimestamp = chartData[0].timestamp
        const maxTimestamp = chartData[chartData.length - 1]?.timestamp
        const totalRange = maxTimestamp - minTimestamp

        // Determine array length based on requested time range
        // Use a buffer (920000ms = ~15.33 min) to avoid flipping at the boundary
        let arrayLength: number
        if (totalRange <= 960000) { // 15 minutes or less
            arrayLength = 15
        } else {
            arrayLength = 12
        }

        if (chartData.length <= arrayLength) {
            return chartData.map(d => d.timestamp)
        }

        const step = totalRange / (arrayLength)
        return Array.from({ length: arrayLength }, (_, i) => {
            const exactTick = minTimestamp + (step * i)
            const closest = chartData.reduce((prev, curr) => {
                return Math.abs(curr.timestamp - exactTick) < Math.abs(prev.timestamp - exactTick)
                    ? curr
                    : prev
            })
            return closest.timestamp
        })
    }, [chartData])

    const xDomain = useMemo(() => {
        if (chartData.length === 0) return [0, 1]
        const startTime = chartData[0].timestamp
        const endTime = chartData[chartData.length - 1].timestamp
        const toTime = new Date(to).getTime()

        // Extend domain to 'to' time to ensure recent bars are visible
        const domainEnd = Math.max(endTime, toTime)

        return [startTime, domainEnd]
    }, [chartData, to])

    const getTickFormat = useMemo(() => {
        const duration = new Date(to).getTime() - new Date(from).getTime()
        if (duration <= 86400000) return 'HH:mm'
        if (duration <= 604800000) return 'MMM D HH:mm'
        return 'MMM D'
    }, [from, to])

    const chartConfig = {
        total: { label: 'Total', color: 'var(--color-brand-secondary-600)' },
        success: { label: 'Success', color: 'var(--chart-2)' },
        error: { label: 'Error', color: 'var(--chart-3)' },
    }

    const CustomTooltip = ({ active, payload }: any) => {
        if (active && payload?.length) {
            const point = payload[0].payload
            const displayDate = dayjs(point.timestamp).format('MMM D, HH:mm')

            return (
                <div className="rounded-md border border-brand-main-700 bg-brand-main-800 p-2 shadow-sm">
                    <div className="grid gap-1">
                        <div className="font-medium text-white">{displayDate}</div>
                        <div className="flex items-center gap-2">
                            <div
                                className="h-2.5 w-2.5 rounded-full"
                                style={{ backgroundColor: chartConfig[activeChart].color }}
                            />
                            <span className="text-sm text-white">
                                {point[activeChart]} {chartConfig[activeChart].label.toLowerCase()}
                            </span>
                        </div>
                    </div>
                </div>
            )
        }
        return null
    }

    return (
        <div className="w-full bg-brand-main-950">
            <div className="py-4 px-2">
                <ResponsiveContainer width="100%" className="focus:outline-none focus-within:[&_svg]:outline-none" height={150}>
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
                            tickFormatter={(value: number) => dayjs(value).format(getTickFormat)}
                        />
                        <Tooltip
                            content={<CustomTooltip />}
                            wrapperStyle={{ outline: 'none' }}
                            cursor={{ fill: 'oklch(0.25 0.138 281.71)', opacity: 0.5 }}
                        />
                        <Bar
                            dataKey={activeChart}
                            fill={chartConfig[activeChart].color}
                            radius={[4, 4, 0, 0]}
                        />
                    </BarChart>
                </ResponsiveContainer>
            </div>
        </div>
    )
}