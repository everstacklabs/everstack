import { useEffect, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import {
  ChartNoAxesCombined, CircleX, Gauge, History, KeyRound, Link2, Minus, Play, Plus, Rocket, ScrollText, Search, Unlink, type LucideIcon,
} from 'lucide-react'
import { SkelLine } from '@everstack/ui/rows'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { when } from '@/components/deployments-live/copy'
import { metricName, money } from '@/components/hosting/usage-format'
import { NewerGatewayError, ScopeReadError, type ScopeMetrics, type ScopeUsage } from '@/server/hosting-scopes'
import { useLogTrail, useScopeActivity, useScopeLogs, useScopeMetrics, useScopeUsage, type ActivityRow, type LogRow, type TrailStep } from './adapters'
import { CountTrail, Figures, MetricsChart, Pick, Slice, bucketMs, type TrailLabel } from './parts'
import type { Cut } from './lines'
import type { LiveProblem } from './live'
import { refused } from './reads'
import { LOG_RANGES, featureHref, logRange, type LogRange, type Scope } from './scope'

const numbers = new Intl.NumberFormat('en-US')
const clock = (ts: string) => new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })

/** "Last read 14:05": these figures are from then, not now. */
export const lastRead = (at: number) => `Last read ${when(new Date(at).toISOString(), new Date())}`

/** Time, the copy or source a line came from, and the line. A cut says where lines are missing. */
function Lines({ rows, wide = false, cut }: { rows: LogRow[]; wide?: boolean; cut?: Cut }) {
  const line = (row: LogRow) => (
    <div key={row.id} className={cn('dp-line', row.level === 'error' && 'dp-line-bad', row.level === 'warn' && 'dp-line-warn')}>
      <span className="dp-line-at">{clock(row.ts)}</span>
      <span className="dp-line-who">{row.who}</span>
      <span className="dp-line-text">{row.line}</span>
    </div>
  )
  return (
    <div className={cn('dp-lines', wide && 'dp-lines-wide')} {...replayMask}>
      {rows.slice(0, cut?.at).map(line)}
      {cut && <p className="dp-cut">{cut.sure ? 'Lines left out' : 'Lines may be missing here'}</p>}
      {cut && rows.slice(cut.at).map(line)}
    </div>
  )
}

function Waiting({ rows = 3 }: { rows?: number }) {
  return <div className="dp-wait" aria-busy="true">{Array.from({ length: rows }, (_, i) => <SkelLine key={i} />)}</div>
}

function Failed({ error, what, feature = what }: { error: Error | null; what: string; feature?: string }) {
  if (refused(error)) return <p className="dp-empty">You can’t read {feature} here.</p>
  if (error instanceof NewerGatewayError) return <p className="dp-empty">This page needs a newer gateway.</p>
  return <p className="dp-empty">Couldn’t load {what}.</p>
}

export type TrailNames = { instance: string; environment?: { label: string; to: string; mark?: ReactNode }; resource?: { label: string; mark?: ReactNode } }

function trailLabels(names: TrailNames, scope: Scope, range: LogRange): TrailLabel[] {
  const out: TrailLabel[] = [{ level: 'instance', label: names.instance, to: featureHref({ level: 'instance' }, 'logs') }]
  // Widening inside Deployments keeps the range, so the step's count is what its page shows.
  if (names.environment) out.push({ level: 'environment', label: names.environment.label, mark: names.environment.mark, to: names.environment.to, search: rangeSearch(range) })
  if (names.resource && scope.level === 'narrow' && scope.resolved.resource) out.push({ level: 'resource', label: names.resource.label, mark: names.resource.mark })
  return out
}

/** "3,906 of 20,004 lines in acme, last hour": this scope's share of the instance. */
function logsMeta(steps: TrailStep[] | undefined, instance: string, old?: number) {
  const all = steps?.find((s) => s.level === 'instance')
  const here = steps?.[steps.length - 1]
  if (!here || here.count === null) return old ? lastRead(old) : 'Last hour'
  const span = old ? lastRead(old).toLowerCase() : 'last hour'
  return all?.count ? `${lineCount(here)} of ${lineCount(all)} lines in ${instance}, ${span}` : `${lineCount(here)} lines, ${span}`
}

/** "3,906", or "about 3,906" where the gateway did not count them all. */
export function lineCount(step: TrailStep) {
  return `${step.about ? 'about ' : ''}${numbers.format(step.count ?? 0)}`
}

/** The last hour is the default and stays out of the address. */
const rangeSearch = (range: LogRange) => ({ range: range === '1h' ? undefined : range })

const rangeDays = (range: LogRange) => (range === '7d' ? 7 : 1)

/** "in the last 6 hours", or the days the gateway keeps where that is less. */
function rangeWords(range: LogRange, retention?: number) {
  if (retention && retention < rangeDays(range)) return retention === 1 ? 'in the last 24 hours' : `in the last ${retention} days`
  return `in the ${LOG_RANGES.find((r) => r.value === range)!.label.toLowerCase()}`
}

/** The range lives in the address: a reload, a shared link and Back all keep it. */
function useLogRange(full: boolean) {
  const location = useLocation()
  const navigate = useNavigate()
  const range = full ? logRange(location.search) : '1h'
  const pick = (next: LogRange) => void navigate({ to: location.pathname as never, search: { ...location.search, ...rangeSearch(next) } as never, replace: true })
  return [range, pick] as const
}

/** What is typed, once typing pauses: each new search is a new read and a new stream. */
function useSettled(value: string) {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), 300)
    return () => clearTimeout(timer)
  }, [value])
  return settled
}

/** What the gateway takes as a search, in bytes. */
const SEARCH_BYTES = 256

/** As much of `text` as the gateway searches for, never half a character. */
export function searchable(text: string) {
  let bytes = 0
  let out = ''
  for (const char of text) {
    bytes += new TextEncoder().encode(char).length
    if (bytes > SEARCH_BYTES) break
    out += char
  }
  return out
}

/** Why no new lines arrive, and what would help. */
function problemWords(problem: LiveProblem, search: string) {
  switch (problem) {
    case 'reconnecting': return 'Reconnecting'
    case 'busy': return 'Too many live logs are open. Close one and try again.'
    case 'large': return 'There is too much here to follow live.'
    case 'rejected': if (search) return 'This search can’t be followed live. Try another one.'
  }
  return 'New lines can’t be followed here.'
}

const LEVELS = [{ value: 'any', label: 'Any level' }, { value: 'errors', label: 'Errors only' }] as const

/** Logs: one component. A slice and its full page are this with a different size. */
export function LogsFeature({ scope, full = false, names, back, machineNames }: {
  scope: Scope
  full?: boolean
  names: TrailNames
  back?: { to: string; label: string }
  machineNames?: Map<string, string>
}) {
  const [typed, setTyped] = useState('')
  const search = useSettled(typed.trim())
  const [errorsOnly, setErrorsOnly] = useState(false)
  // Counts up on every start, so Live can be tried again after it was refused.
  const [live, setLive] = useState(1)
  const [range, pickRange] = useLogRange(full)
  // Only a narrow scope has a stream; a thing in no project reads its history.
  const follows = full && scope.level === 'narrow'
  const logs = useScopeLogs(scope, full ? { range, live: follows ? live : 0, search, errorsOnly, names: machineNames } : { limit: 6, names: machineNames })
  const following = live > 0 && (!logs.problem || logs.problem === 'reconnecting')
  const trail = useLogTrail(scope, range)
  if (!logs.available || (logs.refused && !full)) return null
  const words = rangeWords(range, logs.retention)
  const filtered = full && (!!search || errorsOnly)
  const ranges = LOG_RANGES.filter((r) => r.value === range || !logs.retention || rangeDays(r.value) <= logs.retention)
  // The next range worth trying: a day, then all seven.
  const wider = ranges.find((r) => (range === '24h' ? r.value === '7d' : range !== '7d' && r.value === '24h'))
  const tooLarge = logs.error instanceof ScopeReadError && logs.error.status === 422
  const body = logs.isPending ? <Waiting rows={full ? 8 : 4} />
    : logs.isError ? (tooLarge ? <p className="dp-empty">There are too many lines in this range. Pick a shorter one.</p> : <Failed error={logs.error} what="lines" feature="logs" />)
      : !logs.data?.length && !logs.cut ? (
        <p className="dp-empty">
          {logs.lastRead ? `${filtered ? 'No lines match' : 'No lines'}. ${lastRead(logs.lastRead)}.` : filtered ? `No lines match ${words}.` : `No lines ${words}.`}
          {wider && (full
            ? <button type="button" className="dp-more" onClick={() => pickRange(wider.value)}>Show the {wider.label.toLowerCase()}</button>
            : <Link to={featureHref(scope, 'logs') as never} search={rangeSearch(wider.value) as never} className="dp-more">Show the {wider.label.toLowerCase()}</Link>)}
        </p>
      )
        : (
          <div className={cn('contents', logs.holding && 'dp-holding')} aria-busy={logs.holding || undefined}>
            <Lines rows={logs.data ?? []} cut={logs.cut} wide={!(scope.level === 'narrow' && scope.resolved.resource) && scope.level !== 'thing'} />
            {full && logs.older && (
              <button type="button" className="dp-quiet dp-older" disabled={logs.older.loading} onClick={logs.older.load}>
                {logs.older.loading ? 'Loading older lines' : logs.older.failed ? 'Couldn’t load older lines. Try again' : 'Show older lines'}
              </button>
            )}
          </div>
        )
  const actions = full ? (
    <>
      <Pick label="Time range" value={range} options={ranges} onPick={pickRange} />
      {follows && !logs.refused && (
        <button type="button" className={cn('dp-select', following && 'dp-pressed')} aria-pressed={following}
          onClick={() => setLive(following ? 0 : live + 1)}>
          <Play aria-hidden size={12} />Live
        </button>
      )}
    </>
  ) : undefined
  const filters = full ? (
    <>
      {/* Fixed words: replay records a placeholder as it is. */}
      <label className="dp-search" {...replayBlock}>
        <Search aria-hidden size={14} />
        <input type="search" value={typed} onChange={(event) => setTyped(searchable(event.target.value))} placeholder="Search lines" />
      </label>
      <Pick label="Level" value={errorsOnly ? 'errors' : 'any'} options={LEVELS} onPick={(level) => setErrorsOnly(level === 'errors')} />
      {logs.problem && <span className="dp-meta" role="status">{problemWords(logs.problem, search)}</span>}
    </>
  ) : undefined
  return (
    <Slice
      icon={<ScrollText size={full ? 17 : 15} />}
      title="Logs"
      meta={full ? logs.lastRead && lastRead(logs.lastRead) : logsMeta(trail.data, names.instance, trail.lastRead ?? logs.lastRead)}
      grow={featureHref(scope, 'logs')}
      full={full}
      back={back}
      trail={full && trail.data ? <CountTrail steps={trail.data} labels={trailLabels(names, scope, range)} unit={trail.lastRead ? `lines, ${lastRead(trail.lastRead).toLowerCase()}` : `lines ${words}`} /> : undefined}
      filters={filters}
      actions={actions}
      testId="slice-logs"
    >
      {body}
    </Slice>
  )
}

/** What happened, at a glance. An action this build does not know, and a machine's own events, stay neutral. */
const ACTION_ICONS: Record<string, LucideIcon> = {
  release_served: Rocket, release_failed: CircleX, variable_changed: KeyRound, resource_added: Plus, resource_removed: Minus,
  database_linked: Link2, database_unlinked: Unlink,
}

function Feed({ rows }: { rows: ActivityRow[] }) {
  return (
    <div className="dp-feed" {...replayMask}>
      {rows.map((row) => {
        const Icon = (row.action && ACTION_ICONS[row.action]) || History
        return (
          <div key={row.id} className="dp-feed-row">
            <span className={cn('dp-feed-icon', row.tone === 'bad' && 'dp-bad-tile')} aria-hidden><Icon size={13} /></span>
            <span className="dp-feed-text">{row.text}</span>
            <span className="dp-meta dp-feed-at">{ago(row.at)}</span>
          </div>
        )
      })}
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
  if (!activity.available || (activity.refused && !full)) return null
  const body = activity.isPending ? <Waiting />
    : activity.isError ? <Failed error={activity.error} what="activity" />
      : !activity.data?.length ? <p className="dp-empty">Nothing has happened here yet.</p>
        : <><Feed rows={activity.data} />{full && activity.more && <p className="dp-empty">Showing the latest {numbers.format(activity.data.length)}.</p>}</>
  return (
    <Slice icon={<History size={full ? 17 : 15} />} title="Activity" meta={full ? undefined : `${own} only`} grow={featureHref(scope, 'activity')}
      full={full} back={back} testId="slice-activity">
      {body}
    </Slice>
  )
}

const MINUTE = 60_000

/**
 * Requests a minute over the last hour of finished buckets. The bucket
 * still filling is left out: counted whole, it would read as a drop.
 */
function perMinute(metrics: ScopeMetrics) {
  const step = bucketMs(metrics)
  const to = Date.parse(metrics.to)
  const end = to - (to % step)
  const minutes = 60
  let sum = 0
  for (const s of metrics.series) {
    if (s.metric !== 'requests') continue
    for (const p of s.points) {
      const at = Date.parse(p.bucket)
      if (at >= end - minutes * MINUTE && at < end) sum += p.value
    }
  }
  const rate = sum / minutes
  return sum > 0 && rate < 1 ? 'under 1 a minute' : `${numbers.format(Math.round(rate))} a minute`
}

function failedTotal(metrics: ScopeMetrics) {
  let sum = 0
  for (const s of metrics.series) if (s.metric === 'failed_requests') for (const p of s.points) sum += p.value
  return sum
}

const mb = (bytes: number) => `${Math.round(bytes / 1_048_576)} MB`

/** Readings come every 30 seconds; an older one is from before it slept or stopped. */
const FRESH = 3 * MINUTE

function machineFigures(metrics: ScopeMetrics) {
  const live = metrics.machines.filter((m) => Date.parse(metrics.to) - Date.parse(m.at) <= FRESH)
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
  if (!metrics.available || (metrics.refused && !full)) return null
  const data = metrics.data
  const who = copies && copies > 1 ? (copies === 2 ? 'both copies' : `all ${copies} copies`) : undefined
  const old = metrics.lastRead ? lastRead(metrics.lastRead) : undefined
  const meta = chart ? [old ? `Requests a minute, ${old.toLowerCase()}` : 'Requests a minute, last 24 hours', who].filter(Boolean).join(', ') : old ?? 'Now'
  const figures = data ? [
    ...(chart ? [
      { label: 'Requests', value: perMinute(data) },
      { label: old ? 'Failed, in 24 hours' : 'Failed, last 24 hours', value: numbers.format(failedTotal(data)), tone: failedTotal(data) > 0 ? 'bad' as const : undefined },
    ] : []),
    ...machineFigures(data),
  ] : []
  const body = metrics.isPending ? <Waiting />
    : metrics.isError ? <Failed error={metrics.error} what="metrics" />
      : (
        <>
          {chart && data && <MetricsChart metrics={data} lastVisit={lastVisit} end={old} />}
          {figures.length ? <Figures items={figures} /> : !chart && <p className="dp-empty">No readings while it is asleep.</p>}
          {chart && data?.truncated && <p className="dp-empty dp-short">{data.scope.level === 'resource' ? 'Some readings are' : 'Some apps are'} left out, so these totals are low.</p>}
        </>
      )
  return (
    <Slice icon={<Gauge size={full ? 17 : 15} />} title="Metrics" meta={full ? old : meta} grow={featureHref(scope, 'metrics')}
      full={full} back={back} testId="slice-metrics">
      {body}
    </Slice>
  )
}

type Usage = ScopeUsage['usage']

/**
 * What the ledger says of this month. The sandbox charge is what is
 * charged; the other price is a tentative estimate and is never shown as
 * one. Nothing is called unbilled unless that is known: an unread or
 * hidden price is "no price yet".
 */
export function usageAmounts(usage: Usage) {
  // The gateway answers with no usage when the ledger holds nothing here.
  if (!usage) return { state: 'nothing' as const, parts: [] }
  const { totals, gaps } = usage
  const charge = money(totals.sandbox_charge_micros, totals.sandbox_quality)
  const zero = totals.sandbox_charge_micros === '0' && totals.sandbox_quality !== 'partial'
  const nonzero = totals.estimate_micros !== null && totals.estimate_micros !== '0'
  const estimate = nonzero ? money(totals.estimate_micros, totals.estimate_quality) : undefined
  const unused = !totals.metrics.length && !gaps.length && !estimate
  return {
    state: charge && !zero ? 'charged' as const : charge || unused ? 'nothing' as const : 'unpriced' as const,
    charge: zero ? undefined : charge,
    partial: totals.sandbox_quality === 'partial',
    estimate,
    partialEstimate: totals.estimate_quality === 'partial',
    parts: estimate ? totals.metrics
      .filter((line) => line.estimate_micros !== null && line.estimate_micros !== '0' && line.quality !== 'unavailable' && line.metric !== 'compute.sandbox_charge')
      .sort((a, b) => (BigInt(b.estimate_micros!) > BigInt(a.estimate_micros!) ? 1 : -1))
      .slice(0, 3)
      .map((line) => ({ label: metricName[line.metric as keyof typeof metricName] ?? line.metric, amount: money(line.estimate_micros, line.quality)! })) : [],
  }
}

/**
 * What nothing to show means. Only a caller who may see every machine can
 * be told that nothing was billed; for anyone else the words hold whether
 * or not there is more, and do not hint that there is.
 */
const nothingWords = (all: boolean) => (all ? 'Nothing billed' : 'No charges to show')

/** The month in a few words: "$3.00 so far", "About $7.60, an estimate", "No price yet". */
export function usageWords({ usage, full_view }: Pick<ScopeUsage, 'usage' | 'full_view'>) {
  const { state, charge, estimate } = usageAmounts(usage)
  if (charge) return `${charge} so far`
  if (estimate) return `About ${estimate}, an estimate`
  return state === 'nothing' ? nothingWords(full_view) : 'No price yet'
}

/** Usage: what is charged, then what is only an estimate, with no bar. */
export function UsageFeature({ scope, full = false, back }: { scope: Scope; full?: boolean; back?: { to: string; label: string } }) {
  const usage = useScopeUsage(scope)
  if (!usage.available || (usage.refused && !full)) return null
  // The gateway says when it keeps no usage for this instance: hide, never draw empty.
  if (usage.data && !usage.data.available) return null
  const month = usage.data?.usage?.month
  const monthName = month ? new Date(month + '-01T00:00:00Z').toLocaleDateString([], { month: 'long', timeZone: 'UTC' }) : 'This month'
  const body = usage.isPending ? <Waiting rows={2} />
    : usage.isError || !usage.data ? <Failed error={usage.error} what="usage" />
      : <UsageBody usage={usage.data.usage} all={usage.data.full_view} />
  return (
    <Slice icon={<ChartNoAxesCombined size={full ? 17 : 15} />} title="Usage" meta={full ? undefined : monthName} grow={featureHref(scope, 'usage')}
      full={full} back={back} testId="slice-usage">
      {body}
    </Slice>
  )
}

function UsageBody({ usage, all }: { usage: Usage; all: boolean }) {
  const { state, charge, partial, estimate, partialEstimate, parts } = usageAmounts(usage)
  return (
    <div className="dp-usage">
      {charge ? <div className="dp-usage-total"><b>{charge}</b><span className="dp-meta">{partial ? 'charged so far, with some still to come' : 'charged so far'}</span></div>
        : <p className="dp-empty">{state === 'nothing' ? `${nothingWords(all)}${all ? ' here' : ''} this month.` : 'No price yet.'}</p>}
      {estimate && (
        <div className="dp-usage-row"><span className="flex-1 truncate">{partialEstimate ? 'Partial estimate, not charged' : 'Estimate, not charged'}</span><span>{estimate}</span></div>
      )}
      {parts.map((part, i) => (
        <div key={i} className="dp-usage-row dp-usage-part"><span className="flex-1 truncate">{part.label}</span><span>{part.amount}</span></div>
      ))}
    </div>
  )
}
