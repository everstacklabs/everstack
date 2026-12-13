import { ListEmpty } from '@/components/layout/shell/list-empty'
import { FilterMenu, ToolbarSearch, QUIET_ICON_BUTTON, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import { FloatingPanelContent, PanelNavigation } from '@/components/layout/shell/floating-panel'
import { useMemo } from 'react'
import { shortcutBlocked } from '../issues/shortcuts'
import { ArrowUpRight, ChevronRight, ArrowDownWideNarrow, SearchX } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { DELTA_TONE_TEXT_CLASS } from '../metrics/delta'
import { formatCount } from '../metrics/format'
import { DeltaPill } from '../metrics/time-chart'
import { changeBadge, type OutcomesContext } from './outcome-ui'
import { ScoreChartCard } from './score-chart-card'
import {
  CATEGORY_LABELS,
  CATEGORY_ORDER,
  SCORE_SORT_LABELS,
  filterRows,
  formatScore,
  isBoolean,
  polarityLabel,
  scoreInfo,
  seriesAggregation,
  sortRows,
  type OutcomeCategory,
  type ScoreRow,
  type ScoreSort,
} from './scores'

const {
  Badge,
  Button,
  Card,
  CardContent,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Sheet,
  SheetBody,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} = ui

const HEAD = 'h-8 px-2 text-[11px] font-normal text-brand-main-400'
const NUM = 'px-2 py-1.5 text-right font-mono tabular-nums whitespace-nowrap'

export function ScoreExplorerTab({
  ctx,
  rows,
  search,
  category,
  sort,
  selected,
  onSelect,
}: {
  ctx: OutcomesContext
  rows: ScoreRow[]
  search: string
  category: OutcomeCategory | 'all'
  sort: ScoreSort
  selected: string | undefined
  onSelect: (name: string | undefined) => void
}) {
  const shown = useMemo(
    () => sortRows(filterRows(rows, search, category), sort),
    [rows, search, category, sort],
  )
  const index = shown.findIndex((row) => row.name === selected)
  const previous = shown[index - 1]
  const next = shown[index + 1]
  const selectedRow = rows.find((r) => r.name === selected) ?? null

  return (
    <div className="space-y-3 p-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-brand-main-400">
          {shown.length === rows.length ? `${rows.length} scores` : `${shown.length} of ${rows.length} scores`}
        </span>
      </div>

      <Card className="rounded border-brand-main-700 bg-brand-main-950/80">
        <CardContent className="px-3">
          {shown.length === 0 ? (
            <ListEmpty compact icon={SearchX} title="No matching scores">
              Try a different search or change the filters.
            </ListEmpty>
          ) : (
            <Table className="text-xs">
              <TableHeader className="[&_tr]:border-b-[var(--es-edge)]">
                <TableRow className="bg-transparent hover:bg-transparent light:bg-transparent">
                  <TableHead className={cn(HEAD, 'w-full max-w-0')}>Score</TableHead>
                  <TableHead className={HEAD}>Category</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>Now</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>Previous</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>Change</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>Runs</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>P50</TableHead>
                  <TableHead className={cn(HEAD, 'text-right')}>P95</TableHead>
                  <TableHead className="h-8 w-6 px-0" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {shown.map((row) => {
                  const numeric = !isBoolean(row.dataType)
                  return (
                    <TableRow
                      key={row.name}
                      onClick={() => onSelect(row.name)}
                      className="group cursor-pointer border-b-[var(--es-edge)] bg-transparent hover:bg-[var(--es-hover)]"
                    >
                      <TableCell className="w-full max-w-0 px-2 py-1.5">
                        <div className="truncate text-brand-main-100">{row.def.label}</div>
                        <div className="truncate font-mono text-[10px] text-brand-main-450">
                          {row.name}
                        </div>
                      </TableCell>
                      <TableCell className="px-2 py-1.5 whitespace-nowrap text-brand-main-300">
                        {CATEGORY_LABELS[row.def.category]}
                      </TableCell>
                      <TableCell className={cn(NUM, 'text-white light:text-brand-main-50')}>
                        {formatScore(row.def, row.value)}
                      </TableCell>
                      <TableCell className={cn(NUM, 'text-brand-main-300')}>
                        {formatScore(row.def, row.previousValue)}
                      </TableCell>
                      <TableCell
                        className={cn(NUM, row.change ? DELTA_TONE_TEXT_CLASS[row.change.tone] : 'text-brand-main-450')}
                      >
                        {row.change?.text ?? ''}
                      </TableCell>
                      <TableCell className={cn(NUM, 'text-brand-main-300')}>
                        {formatCount(row.samples)}
                      </TableCell>
                      <TableCell className={cn(NUM, 'text-brand-main-300')}>
                        {numeric && row.current ? formatScore(row.def, row.current.p50 ?? 0) : ''}
                      </TableCell>
                      <TableCell className={cn(NUM, 'text-brand-main-300')}>
                        {numeric && row.current ? formatScore(row.def, row.current.p95 ?? 0) : ''}
                      </TableCell>
                      <TableCell className="w-6 px-0 text-right">
                        <ChevronRight className="ml-auto size-3.5 text-brand-main-450 transition-colors group-hover:text-brand-main-300" />
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
      <p className="px-0.5 text-[11px] text-brand-main-450">
        Booleans read as the share of runs where they were true, so they have no percentiles. Change
        is against the previous period of the same length.
      </p>

      <Sheet open={selectedRow !== null} onOpenChange={(open) => !open && onSelect(undefined)}>
        <FloatingPanelContent record="score" onKeyDown={(event) => {
          if (shortcutBlocked(event.nativeEvent, 'score')) return
          const row = event.key === 'k' ? previous : event.key === 'j' ? next : undefined
          if (row) { event.preventDefault(); onSelect(row.name) }
        }}>
          <div data-slot="sheet-toolbar" className="flex shrink-0 items-center gap-1.5 border-b border-[var(--es-edge)] px-3">
            <PanelNavigation item="score" previous={previous ? () => onSelect(previous.name) : undefined} next={next ? () => onSelect(next.name) : undefined} />
            <span className="ml-1 text-xs text-brand-main-400">Scores</span>
          </div>
          {selectedRow && <ScoreDetail ctx={ctx} row={selectedRow} />}
        </FloatingPanelContent>
      </Sheet>
    </div>
  )
}

function DetailStat({ label, value, children }: { label: string; value: string; children?: React.ReactNode }) {
  return (
    <div className="rounded-md bg-[var(--es-control-bg)] px-3 py-2 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
      <div className="text-[11px] text-brand-main-400">{label}</div>
      <div className="mt-0.5 flex items-center gap-2">
        <span className="font-mono text-sm text-white light:text-brand-main-50">{value}</span>
        {children}
      </div>
    </div>
  )
}

function ScoreDetail({ ctx, row }: { ctx: OutcomesContext; row: ScoreRow }) {
  const numeric = !isBoolean(row.dataType)
  const c = row.current
  return (
    <>
      <SheetHeader className="py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <SheetTitle className="text-sm font-medium text-white light:text-brand-main-50">{row.def.label}</SheetTitle>
          <SheetDescription className="font-mono text-xs">{row.name}</SheetDescription>
        </div>
      </SheetHeader>
      <SheetBody className="space-y-3 py-3">
        <p className="text-xs leading-relaxed text-brand-main-200">{row.def.description}</p>
        <div className="flex flex-wrap gap-1.5">
          <Badge variant="secondary">{CATEGORY_LABELS[row.def.category]}</Badge>
          <Badge variant="secondary">{polarityLabel(row.def)}</Badge>
          <Badge variant="secondary">
            {isBoolean(row.dataType) ? 'Share of runs where true' : 'Average per run'}
          </Badge>
        </div>

        <div className="grid grid-cols-2 gap-2 md:grid-cols-4">
          <DetailStat label="Now" value={formatScore(row.def, row.value)}>
            <DeltaPill badge={changeBadge(row.change)} />
          </DetailStat>
          <DetailStat label="Previous period" value={formatScore(row.def, row.previousValue)} />
          <DetailStat label="Runs" value={formatCount(row.samples)} />
          <DetailStat label="Previous runs" value={formatCount(row.previousSamples)} />
          {numeric && c && (
            <>
              <DetailStat label="P50" value={formatScore(row.def, c.p50 ?? 0)} />
              <DetailStat label="P95" value={formatScore(row.def, c.p95 ?? 0)} />
              <DetailStat label="Min" value={formatScore(row.def, c.min ?? 0)} />
              <DetailStat label="Max" value={formatScore(row.def, c.max ?? 0)} />
            </>
          )}
        </div>

        <div>
          <ScoreChartCard
            ctx={ctx}
            scoreName={row.name}
            aggregation={seriesAggregation(row.dataType)}
            def={row.def}
            value={row.value}
            valueState="ready"
            change={row.change}
            info={scoreInfo(row.def, row.samples)}
            height={200}
          />
        </div>

        <div className="flex items-center justify-between gap-3 rounded-md border border-[var(--es-edge)] px-3 py-2">
          <span className="text-xs text-brand-main-300">
            {ctx.agentName
              ? `Opens runs of ${ctx.agentName} in this range.`
              : ctx.agentId
                ? 'Opens all agent runs in this range: this agent id has no registered name for Traces to filter on.'
                : 'Opens agent runs in this range.'}{' '}
            Traces cannot be filtered by score yet.
          </span>
          <Button
            variant="outline"
            size="sm"
            className="h-7 shrink-0 gap-1 text-xs"
            onClick={() => ctx.openTraces()}
          >
            Open traces
            <ArrowUpRight className="size-3.5" />
          </Button>
        </div>
      </SheetBody>
    </>
  )
}

/** The score explorer shares the page's trailing controls and URL state. */
export function ScoreExplorerControls({
  rows,
  search,
  category,
  sort,
  onSearchChange,
  onCategoryChange,
  onSortChange,
  dimensions,
  onClearAll,
}: {
  rows: ScoreRow[]
  search: string
  category: OutcomeCategory | 'all'
  sort: ScoreSort
  onSearchChange: (value: string) => void
  onCategoryChange: (value: OutcomeCategory | 'all') => void
  onSortChange: (value: ScoreSort) => void
  dimensions: FilterDimension[]
  onClearAll: () => void
}) {
  const categories = CATEGORY_ORDER.filter((c) => rows.some((r) => r.def.category === c))
  return (
    <>
      <ToolbarSearch compact label="Find a score" placeholder="Find a score" value={search} onChange={onSearchChange} />
      <FilterMenu
        compact
        onClearAll={onClearAll}
        dimensions={[
          ...dimensions,
          {
            key: 'category',
            label: 'Category',
            value: category === 'all' ? undefined : category,
            options: categories.map((c) => ({ value: c, label: CATEGORY_LABELS[c] })),
            onChange: (value) => onCategoryChange((value as OutcomeCategory) || 'all'),
          },
        ]}
      />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" aria-label="Sort scores" className={QUIET_ICON_BUTTON}>
            <ArrowDownWideNarrow className="size-3.5" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {(Object.keys(SCORE_SORT_LABELS) as ScoreSort[]).map((value) => (
            <DropdownMenuItem key={value} onSelect={() => onSortChange(value)} aria-selected={sort === value}>
              {SCORE_SORT_LABELS[value]}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  )
}
