import { ArrowDown, ArrowUp, ArrowUpRight, ListFilter } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { ProviderDisplay } from '../../providers/provider-icon'
import { METRICS, type MetricId } from './catalog'
import { DELTA_TONE_TEXT_CLASS } from './delta'
import { cellDelta, formatCell, type TableSort } from './table-model'
import { WidgetError, WidgetSkeleton, WidgetTitle, type WidgetState } from './time-chart'

const { Card, CardContent, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, Tooltip } = ui

export type TableRowData = {
  key: string
  values: Record<string, number>
  previousValues: Record<string, number>
  provider: string
}

const ROW_HEIGHT = 33
const HEADER_HEIGHT = 32

/**
 * Metrics side by side per group, ranked on the server. Sorting re-queries,
 * because only the top rows come back; the caller owns the sort state.
 */
export function MetricsTableCard({
  title,
  info,
  state,
  keyLabel,
  metrics,
  rows,
  totalGroups,
  sort,
  onSort,
  compare,
  expectedRows,
  updating,
  rowLabel,
  rowProvider,
  drillHint,
  drillKind,
  onRowClick,
  onRetry,
}: {
  title: string
  info?: string
  state: WidgetState
  /** Header of the group column, for example "Model". */
  keyLabel: string
  metrics: MetricId[]
  rows: TableRowData[]
  totalGroups?: number
  sort: TableSort
  onSort: (metric: MetricId) => void
  compare: boolean
  /** Rows the query asks for; sizes the loading and empty states. */
  expectedRows: number
  /** A re-query (new sort or filters) is in flight over the shown rows. */
  updating: boolean
  rowLabel: (key: string) => string
  /** Provider whose mark leads the row, if any. */
  rowProvider?: (row: TableRowData) => string | undefined
  /** What a row click does, shown on hover. */
  drillHint?: string
  drillKind?: 'filter' | 'traces'
  onRowClick?: (key: string) => void
  onRetry?: () => void
}) {
  const bodyHeight = HEADER_HEIGHT + Math.min(expectedRows, 10) * ROW_HEIGHT
  const DrillIcon = drillKind === 'filter' ? ListFilter : ArrowUpRight

  return (
    <Card className="h-full border-brand-main-700 bg-brand-main-950/80 rounded">
      <CardContent className="px-3">
        <div className="mb-2 flex items-center justify-between gap-3">
          <WidgetTitle title={title} info={info} />
          {state === 'ready' && totalGroups !== undefined && totalGroups > rows.length && (
            <span className="shrink-0 text-[10px] text-white/35 light:text-black/35">
              Top {rows.length} of {totalGroups}
            </span>
          )}
        </div>

        {state === 'loading' ? (
          <WidgetSkeleton height={bodyHeight} />
        ) : state === 'error' ? (
          <WidgetError height={bodyHeight} onRetry={onRetry} />
        ) : state === 'empty' || rows.length === 0 ? (
          <div
            className="flex items-center justify-center text-xs text-white/25 light:text-black/25"
            style={{ height: bodyHeight }}
          >
            No data in this range
          </div>
        ) : (
          <div className={cn('transition-opacity', updating && 'opacity-60')}>
            <Table className="text-xs">
              <TableHeader className="[&_tr]:border-b-white/5 light:[&_tr]:border-b-black/5">
                <TableRow className="bg-transparent hover:bg-transparent light:bg-transparent">
                  <TableHead className="h-8 w-full max-w-0 px-2 text-[11px] font-normal text-white/45 light:text-black/45">
                    {keyLabel}
                  </TableHead>
                  {metrics.map((m) => {
                    const active = sort.by === m
                    const Arrow = sort.ascending ? ArrowUp : ArrowDown
                    return (
                      <TableHead key={m} className="h-8 px-2 text-right">
                        <Tooltip
                          content={
                            <span className="block w-max max-w-[240px] px-2 py-1 text-left text-xs text-white light:text-brand-main-50">
                              <span className="font-medium">{METRICS[m].label}.</span>{' '}
                              {METRICS[m].definition} Click to rank by it.
                            </span>
                          }
                        >
                          <button
                            type="button"
                            onClick={() => onSort(m)}
                            className={cn(
                              'inline-flex items-center gap-1 whitespace-nowrap text-[11px] font-normal transition-colors',
                              active
                                ? 'text-white/85 light:text-black/85'
                                : 'text-white/45 hover:text-white/75 light:text-black/45 light:hover:text-black/75',
                            )}
                          >
                            {active && <Arrow className="size-3" />}
                            {METRICS[m].column}
                          </button>
                        </Tooltip>
                      </TableHead>
                    )
                  })}
                  {onRowClick && <TableHead className="h-8 w-6 px-0" />}
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((row) => {
                  const provider = rowProvider?.(row)
                  const cells = (
                    <TableRow
                      key={row.key}
                      onClick={onRowClick ? () => onRowClick(row.key) : undefined}
                      className={cn(
                        'group border-b-white/5 bg-transparent light:border-b-black/5 light:bg-transparent',
                        onRowClick
                          ? 'cursor-pointer hover:bg-white/[0.04] light:hover:bg-black/[0.03]'
                          : 'hover:bg-transparent',
                      )}
                    >
                      <TableCell className="w-full max-w-0 px-2 py-1.5">
                        <div className="flex min-w-0 items-center gap-2">
                          {provider && (
                            <span className="shrink-0">
                              <ProviderDisplay providerName={provider} isActive={false} size="sm" />
                            </span>
                          )}
                          <span className="truncate font-mono text-white/85 light:text-black/85">
                            {rowLabel(row.key)}
                          </span>
                        </div>
                      </TableCell>
                      {metrics.map((m) => {
                        const text = formatCell(row.values, m)
                        const delta = compare && text ? cellDelta(row.values, row.previousValues, m) : null
                        return (
                          <TableCell key={m} className="px-2 py-1.5 text-right align-middle">
                            <div className="whitespace-nowrap font-mono tabular-nums text-white light:text-brand-main-50">
                              {text}
                            </div>
                            {delta && (
                              <div
                                className={cn(
                                  'whitespace-nowrap font-mono text-[10px] tabular-nums',
                                  DELTA_TONE_TEXT_CLASS[delta.tone],
                                )}
                              >
                                {delta.text}
                              </div>
                            )}
                          </TableCell>
                        )
                      })}
                      {onRowClick && (
                        <TableCell className="w-6 px-0 text-right">
                          <DrillIcon className="ml-auto size-3.5 text-white/0 transition-colors group-hover:text-white/50 light:group-hover:text-black/50" />
                        </TableCell>
                      )}
                    </TableRow>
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
                      {cells}
                    </Tooltip>
                  ) : (
                    cells
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
