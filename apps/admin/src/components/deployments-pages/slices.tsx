import { useState, type ReactNode } from 'react'
import { Gauge, History, ScrollText, Search, ChartNoAxesCombined } from 'lucide-react'
import { SkelLine } from '@everstack/ui/rows'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { metricName, usageDollars } from '@/components/hosting/usage-format'
import { NewerGatewayError, type ScopeMetrics, type ScopeUsage } from '@/server/hosting-scopes'
import { useLogTrail, useScopeActivity, useScopeLogs, useScopeMetrics, useScopeUsage, type ActivityRow, type LogRow } from './adapters'
import { CountTrail, Figures, MetricsChart, Slice, type TrailLabel } from './parts'
import { featureHref, scopeName, type Scope } from './scope'

const numbers = new Intl.NumberFormat('en-US')
const clock = (ts: string) => new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })

/** Time, the copy or source a line came from, and the line. */
function Lines({ rows, wide = false }: { rows: LogRow[]; wide?: boolean }) {
  return (
    <div className={cn('dp-lines', wide && 'dp-lines-wide')} {...replayMask}>
      {rows.map((row) => (
        <div key={row.id} className={cn('dp-line', row.level === 'error' && 'dp-line-bad', row.level === 'warn' && 'dp-line-warn')}>
          <span className="dp-line-at">{clock(row.ts)}</span>
          <span className="dp-line-who">{row.who}</span>
          <span className="dp-line-text">{row.line}</span>
        </div>
      ))}
    </div>
  )
}

function Waiting({ rows = 3 }: { rows?: number }) {
  return <div className="dp-wait" aria-busy="true">{Array.from({ length: rows }, (_, i) => <SkelLine key={i} />)}</div>
}

function Failed({ error, what }: { error: Error | null; what: string }) {
  if (error instanceof NewerGatewayError) return <p className="dp-empty">This page needs a newer gateway.</p>
  return <p className="dp-empty">Couldn’t load {what}.</p>
}

export type TrailNames = { instance: string; environment?: { label: string; to: string; mark?: ReactNode }; resource?: { label: string; mark?: ReactNode } }

function trailLabels(names: TrailNames, scope: Scope): TrailLabel[] {
  const out: TrailLabel[] = [{ level: 'instance', label: names.instance, to: featureHref({ level: 'instance' }, 'logs') }]
  if (names.environment) out.push({ level: 'environment', label: names.environment.label, mark: names.environment.mark, to: names.environment.to })
  if (names.resource && scope.level === 'narrow' && scope.resolved.resource) out.push({ level: 'resource', label: names.resource.label, mark: names.resource.mark })
  return out
}

/** "3,906 of 20,004 lines in acme, last hour": this scope's share of the instance. */
function logsMeta(steps: { level: string; count: number | null }[] | undefined, instance: string) {
  if (!steps?.length) return 'Last hour'
  const all = steps.find((s) => s.level === 'instance')?.count
  const here = steps[steps.length - 1]?.count
  if (here === null || here === undefined) return 'Last hour'
  return all ? `${numbers.format(here)} of ${numbers.format(all)} lines in ${instance}, last hour` : `${numbers.format(here)} lines, last hour`
}

/** Logs: one component. A slice and its full page are this with a different size. */
export function LogsFeature({ scope, full = false, names, back, machineNames }: {
  scope: Scope
  full?: boolean
  names: TrailNames
  back?: { to: string; label: string }
  machineNames?: Map<string, string>
}) {
  const [search, setSearch] = useState('')
  const [errorsOnly, setErrorsOnly] = useState(false)
  const logs = useScopeLogs(scope, { limit: full ? 200 : 6, search: full ? search : '', errorsOnly: full && errorsOnly, names: machineNames })
  const trail = useLogTrail(scope)
  if (!logs.available) return null
  const body = logs.isPending ? <Waiting rows={full ? 8 : 4} />
    : logs.isError ? <Failed error={logs.error} what="lines" />
      : !logs.data?.length ? <p className="dp-empty">No lines in the last hour.</p>
        : <Lines rows={logs.data} wide={!(scope.level === 'narrow' && scope.resolved.resource) && scope.level !== 'thing'} />
  const filters = full ? (
    <>
      <label className="dp-search">
        <Search aria-hidden size={14} />
        <input type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder={`Search ${scopeName(scope)} lines`} {...replayMask} />
      </label>
      <button type="button" className={cn('dp-select', errorsOnly && 'dp-pressed')} aria-pressed={errorsOnly} onClick={() => setErrorsOnly((v) => !v)}>
        {errorsOnly ? 'Errors only' : 'Any level'}
      </button>
    </>
  ) : undefined
  return (
    <Slice
      icon={<ScrollText size={full ? 17 : 15} />}
      title="Logs"
      meta={full ? undefined : logsMeta(trail.data, names.instance)}
      grow={featureHref(scope, 'logs')}
      full={full}
      back={back}
      trail={full && trail.data ? <CountTrail steps={trail.data} labels={trailLabels(names, scope)} unit="lines in the last hour" /> : undefined}
      filters={filters}
      testId="slice-logs"
    >
      {body}
    </Slice>
  )
}

function Feed({ rows }: { rows: ActivityRow[] }) {
  return (
    <div className="dp-feed" {...replayMask}>
      {rows.map((row) => (
        <div key={row.id} className="dp-feed-row">
          <span className={cn('dp-feed-icon', row.tone === 'bad' && 'dp-bad-tile')} aria-hidden><History size={13} /></span>
          <span className="dp-feed-text">{row.text}</span>
          <span className="dp-meta dp-feed-at">{ago(row.at)}</span>
        </div>
      ))}
    </div>
  )
}

function ago(ts: string) {
  const diff = Date.now() - Date.parse(ts)
  if (!Number.isFinite(diff)) return ''
  if (diff < 60_000) return 'just now'
  if (diff < 3_600_000) return `${Math.round(diff / 60_000)} min ago`
  if (diff < 86_400_000) return `${Math.round(diff / 3_600_000)} h ago`
  return `${Math.round(diff / 86_400_000)} d ago`
}

export function ActivityFeature({ scope, full = false, back, own }: { scope: Scope; full?: boolean; back?: { to: string; label: string }; own: string }) {
  const activity = useScopeActivity(scope, full ? 100 : 4)
  if (!activity.available) return null
  const body = activity.isPending ? <Waiting />
    : activity.isError ? <Failed error={activity.error} what="activity" />
      : !activity.data?.length ? <p className="dp-empty">Nothing has happened here yet.</p>
        : <Feed rows={activity.data} />
  return (
    <Slice icon={<History size={full ? 17 : 15} />} title="Activity" meta={full ? undefined : `${own} only`} grow={featureHref(scope, 'activity')}
      full={full} back={back} testId="slice-activity">
      {body}
    </Slice>
  )
}

function perMinute(metrics: ScopeMetrics) {
  // The last full hour of requests, as a rate.
  const to = Date.parse(metrics.to)
  let sum = 0
  for (const s of metrics.series) {
    if (s.metric !== 'requests') continue
    for (const p of s.points) if (Date.parse(p.bucket) >= to - 3_600_000) sum += p.value
  }
  return Math.round(sum / 60)
}

function failedTotal(metrics: ScopeMetrics) {
  let sum = 0
  for (const s of metrics.series) if (s.metric === 'failed_requests') for (const p of s.points) sum += p.value
  return sum
}

const mb = (bytes: number) => `${Math.round(bytes / 1_048_576)} MB`

function machineFigures(metrics: ScopeMetrics) {
  const live = metrics.machines
  if (!live.length) return []
  const cpu = live.map((m) => `${Math.round(m.cpu_percent)}%`)
  const used = live.reduce((n, m) => n + m.memory_usage, 0)
  const limit = live.reduce((n, m) => n + m.memory_limit, 0)
  return [
    { label: 'CPU', value: cpu.length > 2 ? `${cpu.slice(0, 2).join(', ')} and more` : cpu.join(' and ') },
    { label: 'Memory', value: limit ? `${numbers.format(Math.round(used / 2 ** 20))} of ${mb(limit)}` : mb(used) },
  ]
}

/**
 * Metrics: the page's one chart for apps and workers (requests and failed
 * requests with release marks); numbers only for a sandbox.
 */
export function MetricsFeature({ scope, chart, full = false, back, lastVisit, copies }: {
  scope: Scope
  chart: boolean
  full?: boolean
  back?: { to: string; label: string }
  lastVisit?: string | null
  copies?: number
}) {
  const metrics = useScopeMetrics(scope)
  if (!metrics.available) return null
  const data = metrics.data
  const who = copies && copies > 1 ? (copies === 2 ? 'both copies' : `all ${copies} copies`) : undefined
  const meta = chart ? ['Requests a minute, last 24 hours', who].filter(Boolean).join(', ') : 'Now'
  const figures = data ? [
    ...(chart ? [
      { label: 'Requests', value: `${numbers.format(perMinute(data))} a minute` },
      { label: 'Failed, last 24 hours', value: numbers.format(failedTotal(data)), tone: failedTotal(data) > 0 ? 'bad' as const : undefined },
    ] : []),
    ...machineFigures(data),
  ] : []
  const body = metrics.isPending ? <Waiting />
    : metrics.isError ? <Failed error={metrics.error} what="metrics" />
      : (
        <>
          {chart && data && <MetricsChart metrics={data} lastVisit={lastVisit} />}
          {figures.length ? <Figures items={figures} /> : !chart && <p className="dp-empty">No readings while it is asleep.</p>}
        </>
      )
  return (
    <Slice icon={<Gauge size={full ? 17 : 15} />} title="Metrics" meta={full ? undefined : meta} grow={featureHref(scope, 'metrics')}
      full={full} back={back} testId="slice-metrics">
      {body}
    </Slice>
  )
}

export function usageAmounts(usage: ScopeUsage['usage']) {
  if (!usage) return undefined
  const { totals } = usage
  const total = totals.estimate_micros !== null && totals.estimate_quality !== 'unavailable' ? usageDollars(totals.estimate_micros)
    : totals.sandbox_charge_micros !== null && totals.sandbox_quality !== 'unavailable' ? usageDollars(totals.sandbox_charge_micros) : undefined
  const parts = totals.metrics
    .filter((line) => line.estimate_micros !== null && line.quality !== 'unavailable' && line.metric !== 'compute.sandbox_charge')
    .sort((a, b) => (BigInt(b.estimate_micros!) > BigInt(a.estimate_micros!) ? 1 : -1))
    .slice(0, 3)
    .map((line) => ({ label: metricName[line.metric as keyof typeof metricName] ?? line.metric, amount: usageDollars(line.estimate_micros!) }))
  return { total, parts }
}

/** Usage: a total and up to three amounts, with no bar. */
export function UsageFeature({ scope, full = false, back }: { scope: Scope; full?: boolean; back?: { to: string; label: string } }) {
  const usage = useScopeUsage(scope)
  if (!usage.available) return null
  // The gateway says when it keeps no usage for this instance: hide, never draw empty.
  if (usage.data && !usage.data.available) return null
  const amounts = usageAmounts(usage.data?.usage)
  const month = usage.data?.usage?.month
  const monthName = month ? new Date(month + '-01T00:00:00Z').toLocaleDateString([], { month: 'long', timeZone: 'UTC' }) : 'This month'
  const body = usage.isPending ? <Waiting rows={2} />
    : usage.isError ? <Failed error={usage.error} what="usage" />
      : !amounts?.total ? <p className="dp-empty">Nothing billed here this month.</p>
        : (
          <div className="dp-usage">
            <div className="dp-usage-total"><b>{amounts.total}</b><span className="dp-meta">so far</span></div>
            {amounts.parts.map((part) => (
              <div key={part.label} className="dp-usage-row"><span className="flex-1 truncate">{part.label}</span><span className="dp-meta">{part.amount}</span></div>
            ))}
          </div>
        )
  return (
    <Slice icon={<ChartNoAxesCombined size={full ? 17 : 15} />} title="Usage" meta={full ? undefined : monthName} grow={featureHref(scope, 'usage')}
      full={full} back={back} testId="slice-usage">
      {body}
    </Slice>
  )
}
