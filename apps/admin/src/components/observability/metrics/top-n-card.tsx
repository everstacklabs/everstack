import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { formatDelta } from './format'

const { Card, CardContent, Badge } = ui

export type TopNRow = {
  key: string
  value: number
  requestCount?: bigint | number
  previousValue?: number
}

export function TopNCard({
  title,
  rows,
  totalGroups,
  valueFormatter,
  compare = false,
  onRowClick,
}: {
  title: string
  rows: TopNRow[]
  totalGroups?: bigint | number
  valueFormatter: (value: number) => string
  compare?: boolean
  onRowClick?: (key: string) => void
}) {
  const max = Math.max(...rows.map((r) => r.value), 0)
  return (
    <Card className="border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="p-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <div className="text-[11px] uppercase text-white/45">{title}</div>
          {totalGroups !== undefined && Number(totalGroups) > rows.length && (
            <span className="text-[10px] text-white/35">
              {Number(totalGroups)} groups
            </span>
          )}
        </div>

        {rows.length === 0 ? (
          <div className="flex h-[168px] items-center justify-center text-xs text-white/25">
            No data
          </div>
        ) : (
          <div className="space-y-1.5">
            {rows.map((row, index) => {
              const width = max > 0 ? Math.max((row.value / max) * 100, 4) : 0
              const delta =
                compare && row.previousValue
                  ? (row.value - row.previousValue) / row.previousValue
                  : undefined
              return (
                <button
                  key={row.key}
                  type="button"
                  onClick={() => onRowClick?.(row.key)}
                  className={cn(
                    'group relative w-full overflow-hidden rounded border border-white/5 bg-white/[0.025] px-2 py-2 text-left',
                    onRowClick && 'hover:border-brand-secondary-500/40',
                  )}
                >
                  <div
                    className="absolute inset-y-0 left-0 bg-brand-secondary-500/12"
                    style={{ width: `${width}%` }}
                  />
                  <div className="relative flex items-center justify-between gap-3">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="w-4 shrink-0 text-[10px] text-white/30">
                        {index + 1}
                      </span>
                      <span className="truncate font-mono text-xs text-white/85">
                        {row.key}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      {delta !== undefined && (
                        <Badge
                          variant="outline"
                          className={cn(
                            'rounded px-1 py-0 text-[10px] font-mono',
                            delta > 0 &&
                              'border-emerald-500/30 bg-emerald-500/10 text-emerald-400',
                            delta < 0 &&
                              'border-rose-500/30 bg-rose-500/10 text-rose-400',
                            delta === 0 &&
                              'border-white/10 bg-white/5 text-white/45',
                          )}
                        >
                          {formatDelta(delta)}
                        </Badge>
                      )}
                      <span className="font-mono text-xs text-white">
                        {valueFormatter(row.value)}
                      </span>
                    </div>
                  </div>
                </button>
              )
            })}
          </div>
        )}
      </CardContent>
    </Card>
  )
}
