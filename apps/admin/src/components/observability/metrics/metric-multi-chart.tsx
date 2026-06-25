import { useMemo, useState } from 'react'
import dayjs from 'dayjs'
import { ui, recharts } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import type { MetricPoint } from './format'

const { Card, CardContent } = ui
const {
  LineChart,
  Line,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} = recharts

// Shared multi-series palette, defined once (brand primary + distinct hues).
const PALETTE = [
  '#826cf5', // brand purple
  '#22d3ee', // cyan
  '#34d399', // emerald
  '#fbbf24', // amber
  '#fb7185', // rose
  '#a78bfa', // violet
  '#60a5fa', // blue
  '#e879f9', // fuchsia
]

export type NamedSeries = {
  name: string
  data: MetricPoint[]
  color?: string
  dashed?: boolean
}

export function MetricMultiChart({
  title,
  series,
  timeFmt,
  height = 240,
  yFormatter = (v: number) => String(v),
  tooltipFormatter = (v: number) => String(v),
  summary,
  summaryLabel,
  syncId = 'metrics',
}: {
  title: string
  series: NamedSeries[]
  timeFmt: string
  height?: number
  yFormatter?: (v: number) => string
  tooltipFormatter?: (v: number) => string
  summary?: string
  summaryLabel?: string
  syncId?: string
}) {
  const [hidden, setHidden] = useState<Set<string>>(new Set())
  const showLegend = series.length > 1
  const colorOf = (s: NamedSeries, i: number) =>
    s.color ?? PALETTE[i % PALETTE.length]

  // Merge series into rows keyed by timestamp for recharts.
  const data = useMemo(() => {
    const map = new Map<number, Record<string, number>>()
    for (const s of series) {
      for (const p of s.data) {
        const row = map.get(p.timestamp) ?? { timestamp: p.timestamp }
        row[s.name] = p.value
        map.set(p.timestamp, row)
      }
    }
    return Array.from(map.values()).sort((a, b) => a.timestamp - b.timestamp)
  }, [series])

  const isEmpty = series.every((s) => s.data.length === 0)

  const toggle = (name: string) =>
    setHidden((prev) => {
      const next = new Set(prev)
      next.has(name) ? next.delete(name) : next.add(name)
      return next
    })

  return (
    <Card className="border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <span className="text-[11px] uppercase text-white/45">{title}</span>
          {summary !== undefined && (
            <span className="text-xs text-white/70">
              <span className="font-mono text-white">{summary}</span>
              {summaryLabel ? (
                <span className="ml-1 text-white/40">{summaryLabel}</span>
              ) : null}
            </span>
          )}
        </div>

        {isEmpty ? (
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
            >
              <CartesianGrid vertical={false} stroke="rgba(255,255,255,0.06)" />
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
                      <div className="space-y-0.5">
                        {payload.map((item: any) => (
                          <div
                            key={item.dataKey}
                            className="flex items-center justify-between gap-4 text-xs"
                          >
                            <span className="flex items-center gap-1.5 text-white/55">
                              <span
                                className="inline-block size-2 rounded-full"
                                style={{ background: item.color }}
                              />
                              {item.name}
                            </span>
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
              {series.map((s, i) => (
                <Line
                  key={s.name}
                  type="linear"
                  dataKey={s.name}
                  name={s.name}
                  stroke={colorOf(s, i)}
                  strokeWidth={1.75}
                  strokeDasharray={s.dashed ? '4 4' : undefined}
                  dot={false}
                  activeDot={{ r: 3, strokeWidth: 0, fill: colorOf(s, i) }}
                  hide={hidden.has(s.name)}
                  connectNulls
                  animationDuration={650}
                />
              ))}
            </LineChart>
          </ResponsiveContainer>
        )}

        {showLegend && (
          <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
            {series.map((s, i) => {
              const off = hidden.has(s.name)
              return (
                <button
                  key={s.name}
                  type="button"
                  onClick={() => toggle(s.name)}
                  className={cn(
                    'flex items-center gap-1.5 text-[11px] transition-opacity',
                    off ? 'opacity-35' : 'opacity-90',
                  )}
                >
                  <span
                    className="inline-block size-2 rounded-full"
                    style={{ background: colorOf(s, i) }}
                  />
                  <span className="font-mono text-white/70">{s.name}</span>
                </button>
              )
            })}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
