import { useCallback, useMemo, useRef, type ReactNode } from 'react'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ChartNoAxesColumn, Info, RotateCw } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelBlock } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import type { Unit } from './catalog'
import { buildTimeChartOption, type DrawnLine } from './chart-option'
import type { ChartAxis } from './series-model'
import { DELTA_TONE_CLASS, type DeltaBadge } from './delta'

const { Badge, Button, EChart, Tooltip } = ui

type ChartInstance = Parameters<NonNullable<Parameters<typeof EChart>[0]['onReady']>>[0]

export { buildTimeChartOption, lineColor, type ChartMode, type DrawnLine } from './chart-option'

export type WidgetState = 'loading' | 'error' | 'empty' | 'ready'

export function widgetState(q: {
  isPending: boolean
  isError: boolean
  hasData: boolean
  isEmpty: boolean
}): WidgetState {
  if (q.hasData) return q.isEmpty ? 'empty' : 'ready'
  if (q.isError) return 'error'
  if (q.isPending) return 'loading'
  return 'empty'
}

export function TimeChart({
  state,
  option,
  height,
  onRetry,
  stepMs,
  bucketRange,
  onBucketClick,
}: {
  state: WidgetState
  option: Record<string, unknown> | null
  height: number
  onRetry?: () => void
  /** Bucket size of the drawn axis; needed to resolve a click to a bucket. */
  stepMs?: number
  /** First and last bucket start drawn; a click never resolves outside them. */
  bucketRange?: { first: number; last: number }
  /** Called with the start of the bucket nearest to a click in the plot area. */
  onBucketClick?: (bucketStartMs: number) => void
}) {
  // The series draw no symbols, and ECharts only reports clicks on symbols,
  // so a series click handler would fire on almost nothing. Listen on the
  // canvas and convert the pixel to a time instead. The handler is attached
  // once per chart instance, so it reads the latest props through a ref.
  const clickRef = useRef({ stepMs, bucketRange, onBucketClick })
  clickRef.current = { stepMs, bucketRange, onBucketClick }
  const handleReady = useCallback((instance: ChartInstance) => {
    instance.getZr().on('click', (event: { offsetX: number; offsetY: number }) => {
      const { stepMs: step, bucketRange: range, onBucketClick: onClick } = clickRef.current
      if (!onClick || !step) return
      const point = [event.offsetX, event.offsetY]
      if (!instance.containPixel({ gridIndex: 0 }, point)) return
      const converted = instance.convertFromPixel({ gridIndex: 0 }, point) as unknown
      const x = Array.isArray(converted) ? Number(converted[0]) : NaN
      if (!Number.isFinite(x)) return
      // Points sit on bucket starts, which are multiples of the step. The
      // plot area extends past the last point to the window end, so clamp.
      const nearest = Math.round(x / step) * step
      onClick(range ? Math.min(Math.max(nearest, range.first), range.last) : nearest)
    })
  }, [])

  if (state === 'loading') return <WidgetSkeleton height={height} />
  if (state === 'error') return <WidgetError height={height} onRetry={onRetry} />
  if (state === 'empty' || !option) return <WidgetEmpty height={height} />
  return (
    <EChart
      option={option}
      height={height}
      group="metrics"
      notMerge
      onReady={handleReady}
    />
  )
}

export function WidgetEmpty({ height }: { height: number }) {
  return (
    <div className="grid min-w-0 items-center" style={{ minHeight: height }}>
      <ListEmpty compact icon={ChartNoAxesColumn} title="No data in this range">
        Try a wider time range or change the filters.
      </ListEmpty>
    </div>
  )
}

export function WidgetSkeleton({ height }: { height: number }) {
  return (
    <div aria-hidden className="w-full" style={{ height }}>
      <SkelBlock className="size-full" />
    </div>
  )
}

export function WidgetError({
  height,
  onRetry,
  compact = false,
}: {
  height?: number
  onRetry?: () => void
  compact?: boolean
}) {
  return (
    <div
      className={cn(
        'flex items-center justify-center gap-2 text-xs text-danger',
        compact ? 'justify-start' : 'flex-col',
      )}
      style={height ? { height } : undefined}
    >
      <span>Could not load</span>
      {onRetry && (
        <Button
          variant="outline"
          size="sm"
          className="h-6 gap-1 px-2 text-xs"
          onClick={onRetry}
        >
          <RotateCw className="size-3" />
          Retry
        </Button>
      )}
    </div>
  )
}

export function WidgetTitle({ title, info }: { title: string; info?: string }) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      <span className="truncate text-[13px] text-brand-main-400">
        {title}
      </span>
      {info && (
        <Tooltip
          content={
            <span className="block w-max max-w-[240px] px-2 py-1 text-left text-xs text-white light:text-brand-main-50">
              {info}
            </span>
          }
        >
          <Info className="size-3 shrink-0 text-brand-main-450 transition-colors hover:text-brand-main-300" />
        </Tooltip>
      )}
    </div>
  )
}

export function DeltaPill({ badge }: { badge: DeltaBadge | null }) {
  if (!badge) return null
  return (
    <Badge
      variant="outline"
      className={cn(
        'rounded border px-1.5 py-0 text-[10px] font-mono',
        DELTA_TONE_CLASS[badge.kind === 'new' ? 'new' : badge.tone],
      )}
    >
      {badge.kind === 'new' ? 'new' : badge.text}
    </Badge>
  )
}

export function Legend({
  items,
  hidden,
  onToggle,
}: {
  items: Array<{ name: string; color: string }>
  hidden: Set<string>
  onToggle: (name: string) => void
}): ReactNode {
  if (items.length < 2) return null
  return (
    <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
      {items.map((s) => {
        const off = hidden.has(s.name)
        return (
          <button
            key={s.name}
            type="button"
            onClick={() => onToggle(s.name)}
            className={cn(
              'flex items-center gap-1.5 text-[11px] transition-opacity',
              off ? 'opacity-35' : 'opacity-90',
            )}
          >
            <span
              className="inline-block size-2 rounded-full"
              style={{ background: s.color }}
            />
            <span className="font-mono text-brand-main-200">{s.name}</span>
          </button>
        )
      })}
    </div>
  )
}

/** Memoised option for a set of drawn lines. */
export function useTimeChartOption(
  lines: DrawnLine[] | null,
  axis: ChartAxis | null,
  unit: Unit,
  stacked: boolean,
  nowMs: number | undefined,
  compact = false,
) {
  // Theme colours live in the lines (rebuilt on theme change) and the
  // tooltip reads its panel colours at hover time.
  return useMemo(
    () =>
      lines && axis ? buildTimeChartOption({ lines, axis, unit, stacked, nowMs, compact }) : null,
    [lines, axis, unit, stacked, nowMs, compact],
  )
}
