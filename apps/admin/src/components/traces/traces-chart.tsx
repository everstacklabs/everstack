import { recharts } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { useMemo, useState, useRef } from 'react'
import dayjs from 'dayjs'
import { safeBigIntToNumber } from '@/utils/trace-formatters'

const { BarChart, Bar, XAxis, CartesianGrid, ResponsiveContainer, Tooltip, ReferenceArea } = recharts

interface TracesChartProps {
    traces: Trace[]
    from: string
    to: string
    activeChart?: 'total' | 'success' | 'error'
    onChartChange?: (chart: 'total' | 'success' | 'error') => void
    totals?: { total: number; success: number; error: number }
    onZoom?: (from: string, to: string) => void
    isLiveMode?: boolean
}

function getTimestampMs(trace: Trace): number {
    if (!trace.startTime) return 0
    const seconds = typeof trace.startTime.seconds === 'bigint' ? safeBigIntToNumber(trace.startTime.seconds) : Number(trace.startTime.seconds || 0)
    const nanos = typeof trace.startTime.nanos === 'bigint' ? safeBigIntToNumber(trace.startTime.nanos) : Number(trace.startTime.nanos || 0)
    return seconds * 1000 + Math.floor(nanos / 1_000_000)
}

function groupTracesByTimeInterval(
    traces: Trace[],
    from: string,
    to: string,
    isLiveMode?: boolean
): { data: Array<{ date: string; timestamp: number; total: number; success: number; error: number }>; intervalMs: number } {
    const fromDate = new Date(from)
    let toDate = new Date(to)

    // In live mode, ensure we include the latest trace even if it's slightly ahead of 'to'
    if (isLiveMode && traces.length > 0) {
        const maxTimestamp = Math.max(...traces.map(getTimestampMs))
        if (maxTimestamp > toDate.getTime()) {
            toDate = new Date(maxTimestamp)
        }
    }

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
        // Determine error status based on root span status only
        // errorCount includes non-critical errors (like cache misses) which shouldn't mark the trace as failed
        const hasError = trace.status?.toUpperCase() === 'ERROR'
        hasError ? bucket.error++ : bucket.success++
    })

    return {
        data: Array.from(buckets.entries())
            .map(([timestamp, { total, success, error }]) => ({
                timestamp,
                date: dayjs(timestamp).format(dateFormat),
                total,
                success,
                error,
            }))
            .sort((a, b) => a.timestamp - b.timestamp),
        intervalMs
    }
}

export function TracesChart({ traces, from, to, activeChart = 'total', onZoom, isLiveMode }: TracesChartProps) {
    const { data: chartData, intervalMs } = useMemo(() => groupTracesByTimeInterval(traces, from, to, isLiveMode), [traces, from, to, isLiveMode])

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
        // In live mode, we might have extended the data beyond 'to', so use the max of both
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
        error: { label: 'Error', color: 'var(--chart-1)' },
    }

    const CustomTooltip = ({ active, payload }: any) => {
        if (active && payload?.length) {
            const point = payload[0].payload
            const displayDate = dayjs(point.timestamp).format('MMM D, HH:mm')

            return (
                <div className="rounded-md border border-brand-main-700 bg-brand-main-800 p-2 shadow-sm">
                    <div className="grid gap-1">
                        <div className="font-medium text-white">{displayDate}</div>
                        {activeChart === 'total' ? (
                            <>
                                <div className="flex items-center gap-2">
                                    <div
                                        className="h-2.5 w-2.5 rounded-full"
                                        style={{ backgroundColor: chartConfig.success.color }}
                                    />
                                    <span className="text-sm text-white">
                                        {point.success} success
                                    </span>
                                </div>
                                <div className="flex items-center gap-2">
                                    <div
                                        className="h-2.5 w-2.5 rounded-full"
                                        style={{ backgroundColor: chartConfig.error.color }}
                                    />
                                    <span className="text-sm text-white">
                                        {point.error} errors
                                    </span>
                                </div>
                            </>
                        ) : (
                            <div className="flex items-center gap-2">
                                <div
                                    className="h-2.5 w-2.5 rounded-full"
                                    style={{ backgroundColor: chartConfig[activeChart].color }}
                                />
                                <span className="text-sm text-white">
                                    {point[activeChart]} {chartConfig[activeChart].label.toLowerCase()}
                                </span>
                            </div>
                        )}
                    </div>
                </div>
            )
        }
        return null
    }

    const [refAreaLeft, setRefAreaLeft] = useState<number | null>(null)
    const [refAreaRight, setRefAreaRight] = useState<number | null>(null)
    const dragStartRef = useRef<number | null>(null)
    const isDraggingRef = useRef(false)
    const justDraggedRef = useRef(false)

    const onMouseDown = (e: any) => {
        if (!e?.activeLabel) return
        dragStartRef.current = e.activeLabel
        isDraggingRef.current = false
        justDraggedRef.current = false
        setRefAreaLeft(e.activeLabel)
        setRefAreaRight(null)
    }

    const onMouseMove = (e: any) => {
        if (dragStartRef.current === null || !e?.activeLabel) return
        // Only mark as dragging when the mouse moves to a different data point
        if (e.activeLabel !== dragStartRef.current) {
            isDraggingRef.current = true
            setRefAreaRight(e.activeLabel)
        }
    }

    const onMouseUp = () => {
        if (isDraggingRef.current && refAreaLeft !== null && refAreaRight !== null) {
            const [left, right] = [refAreaLeft, refAreaRight].sort((a, b) => a - b)
            if (left !== right && onZoom) {
                // Include the full last bucket by adding intervalMs to the right boundary
                onZoom(new Date(left).toISOString(), new Date(right + intervalMs).toISOString())
            }
            justDraggedRef.current = true
        }
        dragStartRef.current = null
        isDraggingRef.current = false
        setRefAreaLeft(null)
        setRefAreaRight(null)
    }

    const handleBarClick = (data: any) => {
        // Suppress click if it fired right after a drag-zoom
        if (justDraggedRef.current) {
            justDraggedRef.current = false
            return
        }
        if (!data?.payload?.timestamp || !onZoom) return
        const start = data.payload.timestamp
        const end = start + intervalMs
        onZoom(new Date(start).toISOString(), new Date(end).toISOString())
    }

    const resetDragState = () => {
        dragStartRef.current = null
        isDraggingRef.current = false
        justDraggedRef.current = false
        setRefAreaLeft(null)
        setRefAreaRight(null)
    }

    const CustomCursor = (props: any) => {
        const { x, y, width, height } = props
        const newWidth = 9
        // Calculate center based on passed x and width, then offset for new width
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
        <div className="w-full bg-brand-main-950 select-none [&_svg]:cursor-crosshair">
            <div className="py-4 px-2">
                <ResponsiveContainer width="100%" className="focus:outline-none focus-within:[&_svg]:outline-none" height={150}>
                    <BarChart
                        data={chartData}
                        margin={{ top: 5, right: 5, left: 5, bottom: 5 }}
                        onMouseDown={onMouseDown}
                        onMouseMove={onMouseMove}
                        onMouseUp={onMouseUp}
                        onMouseLeave={resetDragState}
                    >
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
                            cursor={<CustomCursor />}
                        />
                        {activeChart === 'total' ? (
                            <>
                                <Bar
                                    dataKey="success"
                                    stackId="total"
                                    fill={chartConfig.success.color}
                                    radius={[0, 0, 0, 0]}
                                    barSize={8}
                                    onClick={handleBarClick}
                                    className='cursor-pointer'
                                />
                                <Bar
                                    dataKey="error"
                                    stackId="total"
                                    fill={chartConfig.error.color}
                                    radius={[4, 4, 4, 4]}
                                    barSize={8}
                                    onClick={handleBarClick}
                                    className='cursor-pointer'
                                />
                            </>
                        ) : (
                            <Bar
                                dataKey={activeChart}
                                fill={chartConfig[activeChart].color}
                                radius={[0, 0, 0, 0]}
                                barSize={8}
                                onClick={handleBarClick}
                                className='cursor-pointer'
                            />
                        )}
                        {refAreaLeft && refAreaRight ? (
                            <ReferenceArea
                                x1={refAreaLeft}
                                x2={refAreaRight}
                                strokeOpacity={0.3}
                                fill="var(--color-brand-secondary-500)"
                                fillOpacity={0.1}
                            />
                        ) : null}
                    </BarChart>
                </ResponsiveContainer>
            </div>
        </div>
    )
}