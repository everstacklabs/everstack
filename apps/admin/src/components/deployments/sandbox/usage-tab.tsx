import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { CalendarDays, ChartNoAxesColumn, Download, RefreshCw } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelLine, SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useSession } from '@/hooks/auth/use-auth'
import { downloadText } from '@/lib/download-text'
import { replayMask } from '@/lib/replay-privacy'
import { listSandboxUsage, type SandboxUsageRow, type UsageSort } from '@/server/sandbox'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { LoadingTable } from '@/ui/loading-table'
import { costWords } from './sandbox-model'
import { computeTime, usageCsv } from './usage'

const { MonthCalendar, Popover, PopoverContent, PopoverTrigger, Tabs, Tooltip, TooltipProvider } = ui
const PAGE_SIZE = 50
const button = `${QUIET_BUTTON} disabled:pointer-events-none disabled:opacity-50`
const price = (usd: number) => (
  <Tooltip content={<span {...replayMask}>${usd}</span>}>
    <span {...replayMask} className="tabular-nums">{costWords(usd)}</span>
  </Tooltip>
)
const columns: ColumnConfig<SandboxUsageRow>[] = [
  {
    id: 'name', header: 'Sandbox', mobilePrimary: true, sizing: 'fluid', minWidth: 156, sortable: true,
    render: (row) => {
      const name = row.name || row.shortCode || row.sandboxId
      const label = 'min-w-0 truncate font-mono group-data-[slot=table-record]/record:whitespace-normal group-data-[slot=table-record]/record:wrap-anywhere'
      return (
        <div className="flex min-w-0 items-center gap-2 group-data-[slot=table-record]/record:flex-wrap" {...replayMask}>
          {row.deleted ? <span className={label}>{name}</span> : (
            <Link className={`${label} hover:underline`} to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: row.sandboxId }}>{name}</Link>
          )}
          {row.shortCode && row.name && <span className="font-mono text-xs text-brand-main-400">{row.shortCode}</span>}
          {row.deleted && <span className="text-xs text-brand-main-300">Deleted</span>}
        </div>
      )
    },
  },
  { id: 'runs', header: 'Runs', width: 80, render: (row) => row.runs },
  { id: 'seconds', header: 'Compute', width: 148, sortable: true, render: (row) => computeTime(row.computeSeconds) },
  { id: 'recorded', header: 'Recorded', width: 124, render: (row) => price(row.settledUsd) },
  { id: 'estimated', header: 'Estimated', width: 120, render: (row) => row.hasEstimate ? price(row.estimatedUsd) : '–' },
  { id: 'cost', header: 'Total cost', width: 134, sortable: true, render: (row) => price(row.totalUsd) },
]

type Page = { offset: number, revision?: string, asOf?: string }

function UsageMonth({ value, current, onChange }: { value: string, current: string, onChange: (month: string) => void }) {
  const [open, setOpen] = useState(false)
  const label = new Date(value + '-01T00:00:00Z').toLocaleDateString(undefined, {
    month: 'long', year: 'numeric', timeZone: 'UTC',
  })
  const choose = (month: string) => {
    if (month !== value) onChange(month)
    setOpen(false)
  }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" className={button}>
          <CalendarDays aria-hidden />
          <span className="sr-only">Usage month in UTC</span>
          {label}
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" collisionPadding={12} className="w-auto max-w-[calc(100vw-2rem)] p-2" aria-label="Choose usage month"
        onOpenAutoFocus={(event) => {
          const selected = (event.target as HTMLElement).querySelector<HTMLButtonElement>('[aria-pressed="true"]')
          if (selected) { event.preventDefault(); selected.focus() }
        }}>
        <MonthCalendar value={value} min="1970-01" max={current} onSelect={choose} />
        <div className="es-rule-t mt-2 flex items-center justify-between px-1 pt-2 text-xs text-brand-main-400">
          UTC
          <button type="button" className={button} onClick={() => choose(current)}>This month</button>
        </div>
      </PopoverContent>
    </Popover>
  )
}

export function SandboxUsageTab() {
  const { data: session } = useSession()
  const scope = [window.location.host, session?.user?.organizations?.[0]?.id, session?.user?.user?.id]
  return <TooltipProvider><UsageReport key={JSON.stringify(scope)} scope={scope} /></TooltipProvider>
}

function UsageReport({ scope }: { scope: Array<string | undefined> }) {
  const current = new Date().toISOString().slice(0, 7)
  const [month, setMonth] = useState(current)
  const [sort, setSort] = useState<UsageSort>('cost_desc')
  const [all, setAll] = useState(false)
  const [page, setPage] = useState<Page>({ offset: 0 })
  const [exporting, setExporting] = useState(false)
  const [failed, setFailed] = useState(false)
  const controller = useRef<AbortController | null>(null)
  const filters = { sort, month: all ? 'all' : month }
  const valid = all || (/^[0-9]{4}-(0[1-9]|1[0-2])$/.test(month) && month >= '1970-01' && month <= current)
  const request = { ...filters, ...page, limit: PAGE_SIZE }
  const { data, isFetching, error, refetch } = useQuery({
    queryKey: ['sandbox-usage', ...scope, request],
    queryFn: ({ signal }) => listSandboxUsage(request, signal),
    enabled: valid,
    refetchOnWindowFocus: false,
    retry: false,
    gcTime: 0,
  })

  useEffect(() => () => controller.current?.abort(), [month, all, sort, page])
  useEffect(() => {
    setExporting(false)
    setFailed(false)
  }, [month, all, sort, page])

  function refresh() {
    setFailed(false)
    if (page.asOf) setPage({ offset: 0 })
    else void refetch()
  }

  async function save() {
    if (!data || exporting) return
    controller.current = new AbortController()
    const { signal } = controller.current
    setExporting(true)
    setFailed(false)
    try {
      const csv = await usageCsv(data, filters, listSandboxUsage, signal)
      if (!signal.aborted) downloadText(`sandbox-usage-${filters.month}.csv`, csv, 'text/csv;charset=utf-8')
    } catch {
      if (!signal.aborted) setFailed(true)
    } finally {
      if (!signal.aborted) setExporting(false)
    }
  }
  const [column, direction] = sort.split('_')
  const sortDirection = direction === 'asc' ? 'asc' : 'desc'
  const move = (offset: number) => data && setPage({ offset, asOf: data.asOf, revision: data.revision })

  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-auto" aria-label="Sandbox compute usage">
      <div className="es-rule-b flex flex-wrap items-center gap-2 px-4 py-2">
        <Tabs value={all ? 'all' : 'month'} onValueChange={(v) => { setAll(v === 'all'); setPage({ offset: 0 }) }}>
          <SlidingTabsList aria-label="Usage period">
            <SlidingTabsTrigger value="month">Monthly</SlidingTabsTrigger>
            <SlidingTabsTrigger value="all">Lifetime</SlidingTabsTrigger>
          </SlidingTabsList>
        </Tabs>
        {!all && (
          <UsageMonth value={month} current={current} onChange={(next) => { setMonth(next); setPage({ offset: 0 }) }} />
        )}
        <div className="ml-auto flex flex-wrap items-center gap-1">
          <button type="button" onClick={refresh} disabled={!valid || isFetching || exporting} aria-label="Refresh usage" title="Refresh usage" className={button}>
            <RefreshCw className="size-3.5" aria-hidden />
          </button>
          <button type="button" onClick={save} disabled={!data?.total || !!error || isFetching || exporting} className={button}>
            <Download className="size-3.5" aria-hidden />{exporting ? 'Exporting…' : 'Export CSV'}
          </button>
        </div>
      </div>
      {failed && <p role="alert" className="px-4 pt-3 text-sm text-danger">Couldn’t finish the export. Refresh usage and try again.</p>}
      {!valid ? <p className="p-4 text-sm text-brand-main-200">Choose a month up to {current} (YYYY-MM).</p>
        : error ? <ListError title="Couldn’t load usage. Refresh to get the latest figures." error={error} onRetry={refresh} retrying={isFetching} />
        : !data ? (
          <>
            <div aria-hidden className="es-rule-b space-y-2 px-4 py-3">
              <div className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-4">
                {['Total compute cost', 'Recorded', 'Estimated', 'Compute time'].map((label) => (
                  <div key={label} className="text-xs text-brand-main-300">
                    {label}
                    <SkelLine className="mt-2 mb-1 w-16 max-w-full" />
                  </div>
                ))}
              </div>
              <div className="flex h-5 items-center"><SkelLine className="w-72 max-w-full opacity-60" /></div>
            </div>
            <LoadingTable
              label="Loading usage" tableId="deployments.sandbox-usage" columns={columns}
              sort={{ column, direction: sortDirection }}
            />
          </>
        )
        : !data.total ? (
          <ListEmpty icon={ChartNoAxesColumn} title="No compute usage">
            No sandbox used compute {all ? 'on this instance' : 'during this month (UTC)'}.
          </ListEmpty>
        ) : (
          <>
            <div className="es-rule-b space-y-2 px-4 py-3">
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm tabular-nums sm:grid-cols-4">
                {[
                  ['Total compute cost', price(data.totalUsd)], ['Recorded', price(data.settledUsd)],
                  ['Estimated', price(data.estimatedUsd)], ['Compute time', computeTime(data.computeSeconds)],
                ].map(([title, amount]) => (
                  <div key={String(title)} className="min-w-0 wrap-anywhere">
                    <dt className="text-xs text-brand-main-300">{title}</dt>
                    <dd className="mt-0.5 font-medium text-brand-main-50">{amount}</dd>
                  </div>
                ))}
              </dl>
              <p className="text-xs leading-5 text-brand-main-300">
                {data.runs} {data.runs === '1' ? 'run' : 'runs'} · Updated {new Date(data.asOf).toISOString().slice(0, 16).replace('T', ' ')} UTC.
                {' '}Compute only. Excludes storage and model usage.
                {!!data.estimatedCount && ' Open and finalizing runs are estimates.'}
                {!!data.deletedCount && ` Includes ${costWords(data.deletedUsd)} from ${data.deletedCount} deleted ${data.deletedCount === 1 ? 'sandbox' : 'sandboxes'}.`}
              </p>
            </div>
            <div className="min-w-0 md:min-h-52 md:flex-1 md:overflow-auto" key={`${sort}-${page.offset}`}>
              <ResponsiveTable
                tableId="deployments.sandbox-usage" columns={columns} data={data.rows} rowKey={(row) => row.sandboxId}
                sortColumn={column} sortDirection={sortDirection}
                onSortChange={(id, dir) => {
                  if (id !== 'cost' && id !== 'name' && id !== 'seconds') return
                  setSort(dir ? `${id}_${dir}` : id === 'cost' ? 'cost_asc' : 'cost_desc')
                  setPage({ offset: 0 })
                }}
                minTableWidth="100%" forceLeftAlign
              />
            </div>
            {data.total > PAGE_SIZE && (
              <div className="es-rule-t flex flex-wrap items-center gap-2 px-4 py-2 text-xs text-brand-main-300">
                <span className="mr-auto">{page.offset + 1}–{page.offset + data.rows.length} of {data.total}</span>
                <button type="button" className={button} disabled={!page.offset} onClick={() => move(page.offset - PAGE_SIZE)}>Previous</button>
                <button type="button" className={button} disabled={page.offset + data.rows.length >= data.total} onClick={() => move(page.offset + PAGE_SIZE)}>Next</button>
              </div>
            )}
          </>
        )}
    </section>
  )
}
