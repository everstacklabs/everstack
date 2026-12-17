import { useId, useLayoutEffect, useRef, useState } from 'react'
import { ChevronRight, CircleHelp } from 'lucide-react'
import type { ProjectUsage, UsageLine, UsageRow } from '@/server/hosting-usage'
import { kinds, serviceNames } from './project-model'
import { ResourceMark } from './resource-cards'
import { cutoff, metricName, money, monthName, pairCharges, qualityText, reading, shape, usageDollars } from './usage-format'

const gaps = new Map([
  ['collection_interrupted', 'Collection was interrupted.'],
  ['catching_up', 'Some readings are still arriving.'],
  ['allocation_proof_lost', 'Some machine time couldn’t be verified.'],
  ['membership_gap', 'Some time couldn’t be matched to a service.'],
  ['copies_stale', 'Current copy counts may be incomplete.'],
  ['build_incomplete', 'Some builds have no recorded finish time.'],
  ['reading_unavailable', 'Some readings are missing.'],
  ['shape_unavailable', 'Some machine sizes couldn’t be verified.'],
])
const priceGaps = new Map([
  ['prices_unavailable', 'Prices are unavailable for this month.'],
  ['correction_prices_unavailable', 'Some corrections have no original price.'],
  ['sandbox_terms_unavailable', 'Sandbox rate unavailable for some runs.'],
])
const untracked = new Map([
  ['database_unavailable', 'databases'], ['storage_unavailable', 'storage'], ['domain_unavailable', 'domains'],
  ['public_http_unavailable', 'public traffic'], ['preview_unavailable', 'previews'], ['network_unavailable', 'machine network traffic'],
])

export function UsageCoverage({ report, showPrices }: { report: ProjectUsage; showPrices: boolean }) {
  const messages = report.gaps.flatMap((gap) => gaps.get(gap) ?? (showPrices ? priceGaps.get(gap) : undefined) ?? [])
  const unsupported = report.gaps.flatMap((gap) => untracked.get(gap) ?? [])
  const late = !!report.started_at && Date.parse(report.started_at) > Date.parse(report.month + '-01T00:00:00Z')
  const partial = late || report.gaps.some((gap) => gaps.has(gap) || gap === 'network_partial')
    || report.totals.metrics.some((item) => item.quality === 'partial')
  return (
    <div className="usage-coverage">
      {partial && <b>Partial data</b>}
      {report.started_at && <span>Collection started <time dateTime={report.started_at}>{cutoff(report.started_at)}</time></span>}
      {messages.map((message) => <span key={message}>{message}</span>)}
      {!!unsupported.length && <details>
        <summary><CircleHelp size={13} aria-hidden />What’s excluded</summary>
        <p>This report doesn’t cover {serviceNames.format(unsupported)}.</p>
      </details>}
    </div>
  )
}

type Pair = ReturnType<typeof pairCharges>[number]

function LineAmounts({ pair: { line, charge }, prices, more }: { pair: Pair; prices: boolean; more?: boolean }) {
  if (!prices || (line.metric !== 'compute' && line.metric !== 'build')) return null
  const sandbox = charge && money(charge.quantity, charge.quality)
  return (
    <span className="usage-line-amounts">
      {line.metric === 'compute' && <span>Sandbox {sandbox ? <>
        <b>{sandbox}</b>{charge.quality !== 'measured' && ' · ' + qualityText[charge.quality]}
      </> : !charge && more ? 'charge pending' : 'unavailable'}</span>}
      <span>Tentative Hosting {line.estimate_micros === null || line.quality === 'unavailable' ? 'price pending'
        : line.metric === 'build' && line.estimate_micros === '0' ? <b>Included</b>
          : <b>{usageDollars(line.estimate_micros)}</b>}</span>
    </span>
  )
}

function Measurement({ pair, month, prices, more }: { pair: Pair; month: string; prices: boolean; more?: boolean }) {
  const { line } = pair
  const correction = line.usage_month !== month
  return (
    <div className="usage-measurement">
      <dt>
        <span>{metricName[line.metric]}{line.dimension && ' · ' + shape(line.dimension)}</span>
        {correction && <span className="usage-meta">Correction for {monthName(line.usage_month)}</span>}
      </dt>
      <dd>
        <b>{reading(line)}</b>
        {line.quality !== 'unavailable' && <span className="usage-meta">{qualityText[line.quality]}</span>}
      </dd>
      <dd><LineAmounts pair={pair} prices={prices} more={more} /></dd>
    </div>
  )
}

function Measurements({ lines, report, more }: { lines: UsageLine[]; report: ProjectUsage; more?: boolean }) {
  const pairs = pairCharges(lines)
  const current = pairs.filter(({ line }) => line.usage_month === report.month)
  const corrections = pairs.filter(({ line }) => line.usage_month !== report.month)
  return (
    <dl className="usage-measurements">
      {[...current, ...corrections].map((pair) =>
        <Measurement key={[pair.line.usage_month, pair.line.metric, pair.line.dimension].join('/')}
          pair={pair} month={report.month} prices={!!report.pricing} more={more} />)}
    </dl>
  )
}

function Service({ report, lines, more }: { report: ProjectUsage; lines: UsageRow[]; more: boolean }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  const { environment_id, component_id, kind } = lines[0]
  const env = report.environments.find((item) => item.environment_id === environment_id)
  const service = report.components.find((item) => item.environment_id === environment_id && item.component_id === component_id)
  const pairs = pairCharges(lines)
  const compute = pairs.filter(({ line }) => line.metric === 'compute' && line.usage_month === report.month)
  const first = compute[0] ?? pairs.find(({ line }) => line.usage_month === report.month) ?? pairs[0]
  const corrected = pairs.some(({ line }) => line.usage_month !== report.month)
  return (
    <div className="usage-service">
      <button type="button" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
        <span className="usage-identity">
          <ChevronRight size={14} aria-hidden className="usage-chevron" />
          <ResourceMark kind={kind} className="size-[18px] shrink-0" />
          <span className="grid min-w-0">
            <b>{service?.name}</b>
            <span className="usage-meta">{env?.name} · {kinds[kind]}</span>
          </span>
        </span>
        {compute.length > 1 ? <span>{compute.length} machine sizes</span> : <>
          <span className="usage-reading">
            <b>{reading(first.line)}</b>
            <span className="usage-meta">
              {first.line.metric === 'compute' ? shape(first.line.dimension) : metricName[first.line.metric]}
              {['partial', 'estimated'].includes(first.line.quality) && ' · ' + qualityText[first.line.quality]}
            </span>
          </span>
          <LineAmounts pair={first} prices={!!report.pricing} more={more} />
        </>}
        {corrected && <span className="usage-correction">{first.line.usage_month === report.month
          ? 'Corrections in details' : 'Correction for ' + monthName(first.line.usage_month)}</span>}
      </button>
      <div hidden={!open} id={id}>
        {open && <Measurements report={report} lines={lines} more={more} />}
      </div>
    </div>
  )
}

export function UsageBreakdown({ report, rows, more, fetching }: {
  report: ProjectUsage; rows: UsageRow[]; more?: () => void; fetching: boolean
}) {
  const list = useRef<HTMLDivElement>(null)
  const loadButton = useRef<HTMLButtonElement>(null)
  const focusIndex = useRef<number | null>(null)
  useLayoutEffect(() => {
    if (fetching || focusIndex.current === null) return
    const buttons = list.current?.querySelectorAll<HTMLButtonElement>('.usage-service > button')
    if (buttons?.length && (document.activeElement === document.body || document.activeElement === loadButton.current)) {
      buttons[Math.min(focusIndex.current, buttons.length - 1)].focus()
    }
    focusIndex.current = null
  }, [fetching, rows.length])
  const services = new Map<string, UsageRow[]>()
  for (const row of rows) {
    const key = row.environment_id + '/' + row.component_id
    const group = services.get(key)
    if (group) group.push(row)
    else services.set(key, [row])
  }
  const metrics = report.totals.metrics
  if (!metrics.length && !rows.length && !more) return (
    <div className="usage-empty" role="status">
      <h2>{report.as_of ? 'No usage recorded' : 'No readings for this month'}</h2>
      <p>{report.as_of ? 'No recorded activity matches this selection.' : 'Usage will appear once readings are available.'}</p>
    </div>
  )
  return (
    <>
      <section aria-label="By service">
        <h2>By service</h2>
        <div className="usage-panel" ref={list}>
          {Array.from(services, ([key, lines]) => <Service key={key} report={report} lines={lines} more={!!more} />)}
        </div>
        {more && <div className="usage-more">
          <span>More readings are available. The totals include all pages.</span>
          <button className="hosting-control" type="button" ref={loadButton} disabled={fetching} onClick={(event) => {
            if (event.detail === 0) focusIndex.current = services.size
            more()
          }}>
            {fetching ? 'Loading…' : 'Load more readings'}
          </button>
        </div>}
      </section>
      {!!metrics.length && <section aria-label="By resource">
        <h2>By resource</h2>
        <div className="usage-panel"><Measurements report={report} lines={metrics} /></div>
      </section>}
      <div className="usage-notes">
        {metrics.some((line) => line.metric === 'build') &&
          <p>Build time includes failed builds and is already part of compute time.</p>}
        {metrics.some((line) => line.metric.startsWith('copies.')) &&
          <p>Running copies count allocated machines, including those still starting.</p>}
        {(report.gaps.includes('network_partial') || metrics.some((line) => line.metric.startsWith('network.'))) &&
          <p>Network readings cover sampled machine traffic only. They don’t measure public bandwidth or affect charges.</p>}
        {report.pricing && <p>Billing uses sandbox charges. Open runs are estimates. Tentative Hosting prices are prorated
          by the length of each month and don’t change your bill.</p>}
      </div>
    </>
  )
}
