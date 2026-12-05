import { useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import type { Unit } from './catalog'
import type { ChartAxis } from './series-model'
import {
  Legend,
  TimeChart,
  WidgetTitle,
  useTimeChartOption,
  type DrawnLine,
  type WidgetState,
} from './time-chart'

const { Card, CardContent } = ui

/** Several lines (or stacked areas) on one bucket axis, with a toggle legend. */
export function MetricMultiChart({
  title,
  info,
  state,
  lines,
  axis,
  unit,
  stacked = false,
  height = 240,
  nowMs,
  onRetry,
}: {
  title: string
  info?: string
  state: WidgetState
  lines: DrawnLine[]
  axis: ChartAxis | null
  unit: Unit
  stacked?: boolean
  height?: number
  nowMs?: number
  onRetry?: () => void
}) {
  const [hidden, setHidden] = useState<Set<string>>(new Set())
  const visible = useMemo(
    () => lines.filter((l) => !hidden.has(l.name)),
    [lines, hidden],
  )
  const option = useTimeChartOption(visible, axis, unit, stacked, nowMs)
  const legend = useMemo(
    () =>
      lines
        .filter((l) => !l.previous)
        .map((l) => ({ name: l.name, color: l.color })),
    [lines],
  )

  const toggle = (name: string) =>
    setHidden((prev) => {
      const next = new Set(prev)
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })

  return (
    <Card className="h-full border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <WidgetTitle title={title} info={info} />
        </div>
        <TimeChart state={state} option={option} height={height} onRetry={onRetry} />
        {state === 'ready' && (
          <Legend items={legend} hidden={hidden} onToggle={toggle} />
        )}
      </CardContent>
    </Card>
  )
}
