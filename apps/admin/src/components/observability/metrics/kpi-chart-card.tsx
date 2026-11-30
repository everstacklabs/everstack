import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import type { DeltaBadge } from './delta'
import {
  DeltaPill,
  TimeChart,
  WidgetError,
  WidgetTitle,
  type WidgetState,
} from './time-chart'

const { Card, CardContent } = ui

/**
 * Headline value with its previous-period badge over a chart of the same
 * metric. The value and the chart have separate states: the value comes from
 * the dashboard message, the chart from its own time-series query.
 */
export function KpiChartCard({
  title,
  info,
  value,
  valueState,
  badge,
  chartState,
  option,
  height = 168,
  large = false,
  onRetryValue,
  onRetryChart,
  stepMs,
  bucketRange,
  onBucketClick,
}: {
  title: string
  info?: string
  value: string
  valueState: 'loading' | 'error' | 'ready'
  badge: DeltaBadge | null
  chartState: WidgetState
  option: Record<string, unknown> | null
  height?: number
  large?: boolean
  onRetryValue?: () => void
  onRetryChart?: () => void
  stepMs?: number
  bucketRange?: { first: number; last: number }
  onBucketClick?: (bucketStartMs: number) => void
}) {
  return (
    <Card className="h-full border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <WidgetTitle title={title} info={info} />
            {valueState === 'loading' ? (
              <div
                className={cn(
                  'mt-1 w-24 animate-pulse rounded bg-brand-main-800/60',
                  large ? 'h-9' : 'h-7',
                )}
              />
            ) : valueState === 'error' ? (
              <div className="mt-1">
                <WidgetError compact onRetry={onRetryValue} />
              </div>
            ) : (
              <div
                className={cn(
                  'mt-1 font-mono font-semibold text-white tracking-normal light:text-brand-main-50',
                  large ? 'text-3xl' : 'text-xl',
                )}
              >
                {value}
              </div>
            )}
          </div>
          {valueState === 'ready' && <DeltaPill badge={badge} />}
        </div>

        <div className="mt-2">
          <TimeChart
            state={chartState}
            option={option}
            height={height}
            onRetry={onRetryChart}
            stepMs={stepMs}
            bucketRange={bucketRange}
            onBucketClick={onBucketClick}
          />
        </div>
      </CardContent>
    </Card>
  )
}
