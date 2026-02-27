import { recharts } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { useMemo, useState, useRef } from 'react'
import dayjs from 'dayjs'
import { safeBigIntToNumber } from '@/utils/trace-formatters'

const {
  ComposedChart,
  Bar,
  Line,
  XAxis,
  YAxis,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  ReferenceArea,
  Scatter,
} = recharts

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
  const seconds =
    typeof trace.startTime.seconds === 'bigint'
      ? safeBigIntToNumber(trace.startTime.seconds)
      : Number(trace.startTime.seconds || 0)
  const nanos =
    typeof trace.startTime.nanos === 'bigint'
      ? safeBigIntToNumber(trace.startTime.nanos)
      : Number(trace.startTime.nanos || 0)
  return seconds * 1000 + Math.floor(nanos / 1_000_000)
}

function groupTracesByTimeInterval(
  traces: Trace[],
  from: string,
  to: string,
  isLiveMode?: boolean,
): {
  data: Array<{
    date: string
    timestamp: number
    total: number
    success: number
    error: number
  }>
  intervalMs: number
} {
  const fromDate = new Date(from)
  let toDate = new Date(to)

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

  const buckets = new Map<
    number,
    { total: number; success: number; error: number }
  >()
  const startTime = Math.floor(fromDate.getTime() / intervalMs) * intervalMs

  for (
    let current = startTime;
    current <= toDate.getTime();
    current += intervalMs
  ) {
    buckets.set(current, { total: 0, success: 0, error: 0 })
  }

  traces.forEach((trace) => {
    const timestampMs = getTimestampMs(trace)
    if (timestampMs < fromDate.getTime() || timestampMs > toDate.getTime())
      return

    const bucketTime = Math.floor(timestampMs / intervalMs) * intervalMs
    const bucket = buckets.get(bucketTime)
    if (!bucket) return

    bucket.total++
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
    intervalMs,
  }
}

export function TracesChart({
  traces,
  from,
  to,
  activeChart = 'total',
  onZoom,
  isLiveMode,
}: TracesChartProps) {
  const { data: chartData, intervalMs } = useMemo(
    () => groupTracesByTimeInterval(traces, from, to, isLiveMode),
    [traces, from, to, isLiveMode],
  )

  const errorPoints = useMemo(
    () => chartData.filter((d) => d.error > 0),
    [chartData],
  )
  const hasErrorPoints = errorPoints.length > 0

  const xTicks = useMemo(() => {
    if (chartData.length === 0) return []

    const minTimestamp = chartData[0].timestamp
    const maxTimestamp = chartData[chartData.length - 1]?.timestamp
    const totalRange = maxTimestamp - minTimestamp

    let arrayLength: number
    if (totalRange <= 960000) {
      arrayLength = 15
    } else {
      arrayLength = 12
    }

    if (chartData.length <= arrayLength) {
      return chartData.map((d) => d.timestamp)
    }

    const step = totalRange / arrayLength
    return Array.from({ length: arrayLength }, (_, i) => {
      const exactTick = minTimestamp + step * i
      const closest = chartData.reduce((prev, curr) => {
        return Math.abs(curr.timestamp - exactTick) <
          Math.abs(prev.timestamp - exactTick)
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
    error: { label: 'Errors', color: '#b91c1c' },
  }

  const CustomTooltip = ({ active, payload, label }: any) => {
    if (active && payload?.length) {
      const point = payload[0]?.payload
      if (!point) return null

      const displayDate = dayjs(point.timestamp).format('MMM D, YYYY HH:mm')

      return (
        <div className="rounded-lg border border-brand-main-600 bg-brand-main-800/95 backdrop-blur-sm p-3 shadow-lg">
          <div className="font-medium text-white text-xs mb-2">
            {displayDate}
          </div>
          <div className="space-y-1">
            <div className="flex items-center justify-between gap-4">
              <div className="flex items-center gap-1.5">
                <div
                  className="h-2 w-2 rounded-full"
                  style={{ backgroundColor: chartConfig.success.color }}
                />
                <span className="text-white/60 text-xs">Success</span>
              </div>
              <span className="text-white text-xs font-mono">
                {point.success}
              </span>
            </div>
            <div className="flex items-center justify-between gap-4">
              <div className="flex items-center gap-1.5">
                <div
                  className="h-2 w-2 rounded-full"
                  style={{ backgroundColor: chartConfig.error.color }}
                />
                <span className="text-white/60 text-xs">Errors</span>
              </div>
              <span className="text-white text-xs font-mono">
                {point.error}
              </span>
            </div>
          </div>
        </div>
      )
    }
    return null
  }

  // Drag-to-zoom state and handlers
  const [refAreaLeft, setRefAreaLeft] = useState<number | null>(null)
  const [refAreaRight, setRefAreaRight] = useState<number | null>(null)
  const dragStartRef = useRef<number | null>(null)
  const isDraggingRef = useRef(false)
  const justDraggedRef = useRef(false)

  const handleMouseDown = (e: any) => {
    if (e?.activeLabel == null) return
    dragStartRef.current = e.activeLabel
    isDraggingRef.current = false
    justDraggedRef.current = false
    setRefAreaLeft(e.activeLabel)
    setRefAreaRight(null)
  }

  const handleMouseMove = (e: any) => {
    if (dragStartRef.current === null || e?.activeLabel == null) return
    if (e.activeLabel !== dragStartRef.current) {
      isDraggingRef.current = true
      setRefAreaRight(e.activeLabel)
    }
  }

  const handleMouseUp = () => {
    if (
      isDraggingRef.current &&
      refAreaLeft !== null &&
      refAreaRight !== null &&
      onZoom &&
      chartData.length > 0
    ) {
      const [left, right] = [refAreaLeft, refAreaRight].sort((a, b) => a - b)
      if (left !== right) {
        onZoom(
          new Date(left).toISOString(),
          new Date(right + intervalMs).toISOString(),
        )
      }
      justDraggedRef.current = true
    }

    dragStartRef.current = null
    isDraggingRef.current = false
    setRefAreaLeft(null)
    setRefAreaRight(null)
  }

  const resetDragState = () => {
    dragStartRef.current = null
    isDraggingRef.current = false
    justDraggedRef.current = false
    setRefAreaLeft(null)
    setRefAreaRight(null)
  }

  const handleBarClick = (data: any) => {
    if (justDraggedRef.current) {
      justDraggedRef.current = false
      return
    }
    if (!data?.payload?.timestamp || !onZoom) return
    const start = data.payload.timestamp
    const end = start + intervalMs
    onZoom(new Date(start).toISOString(), new Date(end).toISOString())
  }

  const renderErrorDot = (props: any) => {
    const errorCount = Number(props?.payload?.error ?? 0)
    if (!Number.isFinite(errorCount) || errorCount <= 0) return <g />
    if (props?.cx == null || props?.cy == null) return <g />
    return (
      <circle
        cx={props.cx}
        cy={props.cy}
        r={4}
        fill={chartConfig.error.color}
        strokeWidth={0}
      />
    )
  }

}
