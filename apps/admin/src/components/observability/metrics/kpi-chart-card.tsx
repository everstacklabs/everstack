import dayjs from 'dayjs'
import { Info } from 'lucide-react'
import { ui, recharts } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { formatDelta, type MetricPoint, shiftPreviousSeries } from './format'

const { Card, CardContent, Badge, Tooltip: InfoTooltip } = ui
const {
  LineChart,
  Line,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} = recharts

export function KpiChartCard({
  title,
  info,
  value,
  delta,
  data,
  previousData = [],
  color,
  syncId = 'metrics',
  height = 168,
  large = false,
  timeFmt,
  yFormatter,
  tooltipFormatter,
  currentStart,
  previousStart,
  onPointClick,
}: {
  title: string
  info?: string
  value: string
  delta?: number
  data: MetricPoint[]
  previousData?: MetricPoint[]
  color: string
  syncId?: string
  height?: number
  large?: boolean
  timeFmt: string
  yFormatter: (value: number) => string
  tooltipFormatter: (value: number) => string
  currentStart?: string
  previousStart?: string
  onPointClick?: (timestamp: number) => void
}) {
  const shiftedPrevious = shiftPreviousSeries(
    previousData,
    currentStart,
    previousStart,
  )
  const isUp = (delta ?? 0) > 0
  const isDown = (delta ?? 0) < 0

  return (
    <Card className="border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <div className="flex items-center gap-1">
              <span className="text-[11px] uppercase text-white/45">{title}</span>
              {info && (
                <InfoTooltip
                  content={
                    <span className="block w-max max-w-[240px] px-2 py-1 text-left text-xs text-white">
                      {info}
                    </span>
                  }
                >
                  <Info className="size-3 shrink-0 text-white/30 transition-colors hover:text-white/60" />
                </InfoTooltip>
              )}
            </div>
            <div
              className={cn(
                'mt-1 font-mono font-semibold text-white tracking-normal',
                large ? 'text-3xl' : 'text-xl',
              )}
            >
              {value}
            </div>
          </div>
          {delta !== undefined && (
            <Badge
              variant="outline"
              className={cn(
                'rounded border px-1.5 py-0 text-[10px] font-mono',
                isUp &&
                  'border-emerald-500/30 bg-emerald-500/10 text-emerald-400',
                isDown && 'border-rose-500/30 bg-rose-500/10 text-rose-400',
                !isUp && !isDown && 'border-white/10 bg-white/5 text-white/45',
              )}
            >
              {formatDelta(delta)}
            </Badge>
          )}
        </div>

        <div className="mt-2">
          {data.length === 0 ? (
            <div
              className="flex items-center justify-center text-xs text-white/25"
              style={{ height }}
            >
              No data
            </div>
          ) : (
            <ResponsiveContainer width="100%" height={height}>
              <LineChart
                data={data}
                syncId={syncId}
                margin={{ top: 8, right: 8, left: 0, bottom: 0 }}
                onClick={(state: any) => {
                  if (state?.activeLabel && onPointClick) {
                    onPointClick(Number(state.activeLabel))
                  }
                }}
              >
                {/* Horizontal-only grid, respan.ai style. */}
                <CartesianGrid
                  vertical={false}
                  stroke="rgba(255,255,255,0.06)"
                />
                <XAxis
                  dataKey="timestamp"
                  type="number"
                  scale="time"
                  domain={['dataMin', 'dataMax']}
                  padding={{ left: 0, right: 0 }}
                  stroke="rgba(255,255,255,0.4)"
                  fontSize={10}
                  tickLine={false}
                  axisLine={{ stroke: 'rgba(255,255,255,0.08)' }}
                  minTickGap={48}
                  tickFormatter={(v: number) => dayjs(v).format(timeFmt)}
                />
                <YAxis
                  orientation="right"
                  domain={[0, (max: number) => (max > 0 ? max : 1)]}
                  stroke="rgba(255,255,255,0.4)"
                  fontSize={10}
                  tickLine={false}
                  axisLine={false}
                  width={52}
                  tickFormatter={yFormatter}
                />
                <Tooltip
                  cursor={{ stroke: 'rgba(255,255,255,0.25)', strokeWidth: 1 }}
                  content={({ active, payload, label }: any) => {
                    if (!active || !payload?.length) return null
                    return (
                      <div className="rounded border border-brand-main-600 bg-brand-main-900/95 p-2 shadow-xl">
                        <div className="mb-1 text-[10px] text-white/50">
                          {dayjs(label).format('MMM D, YYYY HH:mm')}
                        </div>
                        <div className="space-y-1">
                          {payload.map((item: any) => (
                            <div
                              key={item.dataKey}
                              className="flex items-center justify-between gap-4 text-xs"
                            >
                              <span className="text-white/55">{item.name}</span>
                              <span className="font-mono text-white">
                                {tooltipFormatter(Number(item.value ?? 0))}
                              </span>
                            </div>
                          ))}
                        </div>
                      </div>
                    )
                  }}
                />
                {shiftedPrevious.length > 0 && (
                  <Line
                    data={shiftedPrevious}
                    type="linear"
                    dataKey="value"
                    name="Previous"
                    stroke="rgba(255,255,255,0.38)"
                    strokeWidth={1.5}
                    strokeDasharray="4 4"
                    dot={false}
                    activeDot={false}
                    isAnimationActive={false}
                  />
                )}
                <Line
                  type="linear"
                  dataKey="value"
                  name="Current"
                  stroke={color}
                  strokeWidth={large ? 2 : 1.75}
                  dot={false}
                  activeDot={{ r: 3, strokeWidth: 0, fill: color }}
                  animationDuration={650}
                />
              </LineChart>
            </ResponsiveContainer>
          )}
        </div>
      </CardContent>
    </Card>
  )
}
