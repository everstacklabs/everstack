import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { ProviderDisplay } from '../../providers/provider-icon'
import { deltaBadge } from './delta'
import { comparableCosts, type PriceComparison } from './table-model'
import {
  DeltaPill,
  WidgetEmpty,
  WidgetError,
  WidgetSkeleton,
  WidgetTitle,
  type WidgetState,
} from './time-chart'

const { Card, CardContent, Tooltip } = ui

export type TopNRow = PriceComparison & {
  key: string
  value: number
  requestCount?: bigint | number
  previousValue?: number
  provider?: string
}

const BODY_HEIGHT = 168

export function TopNCard({
  title,
  info,
  state,
  rows,
  totalGroups,
  valueFormatter,
  lowerIsBetter,
  labelFormatter,
  compare = false,
  onRowClick,
  drillHint,
  onRetry,
}: {
  title: string
  info?: string
  state: WidgetState
  rows: TopNRow[]
  totalGroups?: bigint | number
  valueFormatter: (value: number) => string
  lowerIsBetter: boolean | null
  // Maps a row key to its display label (e.g. provider-key id -> human name).
  // Defaults to showing the raw key.
  labelFormatter?: (key: string) => string
  compare?: boolean
  onRowClick?: (key: string) => void
  /** What a row click does, shown on hover. */
  drillHint?: string
  onRetry?: () => void
}) {
  const max = Math.max(...rows.map((r) => r.value), 0)
  return (
    <Card className="h-full border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <WidgetTitle title={title} info={info} />
          {state === 'ready' &&
            totalGroups !== undefined &&
            Number(totalGroups) > rows.length && (
              <span className="text-[10px] text-brand-main-450">
                {Number(totalGroups)} groups
              </span>
            )}
        </div>

        {state === 'loading' ? (
          <WidgetSkeleton height={BODY_HEIGHT} />
        ) : state === 'error' ? (
          <WidgetError height={BODY_HEIGHT} onRetry={onRetry} />
        ) : state === 'empty' || rows.length === 0 ? (
          <WidgetEmpty height={BODY_HEIGHT} />
        ) : (
          <div className="space-y-1.5">
            {rows.map((row, index) => {
              const width = max > 0 ? Math.max((row.value / max) * 100, 4) : 0
              const canCompare = comparableCosts(row) && (!row.costCoverage || (row.previousValue ?? 0) > 0)
              const badge = compare && canCompare
                ? deltaBadge(row.value, row.previousValue, lowerIsBetter)
                : null
              const button = (
                <button
                  key={row.key}
                  type="button"
                  disabled={!onRowClick}
                  onClick={() => onRowClick?.(row.key)}
                  className={cn(
                    'group relative w-full overflow-hidden rounded border border-white/5 bg-white/[0.025] px-2 py-2 text-left light:border-black/5 light:bg-black/[0.025]',
                    onRowClick &&
                      'cursor-pointer transition-colors hover:bg-[var(--es-hover)]',
                  )}
                >
                  <div
                    className="absolute inset-y-0 left-0 bg-brand-main-50/[0.07]"
                    style={{ width: `${width}%` }}
                  />
                  <div className="relative flex items-center justify-between gap-3">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="w-4 shrink-0 text-[10px] text-brand-main-450">
                        {index + 1}
                      </span>
                      {row.provider && (
                        <span className="shrink-0">
                          <ProviderDisplay
                            providerName={row.provider}
                            isActive={false}
                            size="sm"
                          />
                        </span>
                      )}
                      <span className="truncate font-mono text-xs text-brand-main-100">
                        {labelFormatter ? labelFormatter(row.key) : row.key}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <DeltaPill badge={badge} />
                      <span className="font-mono text-xs text-white light:text-brand-main-50">
                        {valueFormatter(row.value)}{row.costCoverage && row.costCoverage.unpricedSpanCount > 0 ? ' (partial)' : ''}
                      </span>
                    </div>
                  </div>
                </button>
              )
              return onRowClick && drillHint ? (
                <Tooltip
                  key={row.key}
                  delayDuration={500}
                  side="left"
                  content={
                    <span className="block w-max px-2 py-1 text-xs text-white light:text-brand-main-50">
                      {drillHint}
                    </span>
                  }
                >
                  {button}
                </Tooltip>
              ) : (
                button
              )
            })}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
