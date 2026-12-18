import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ChartNoAxesCombined, ChevronRight, X } from 'lucide-react'
import { ui } from '@everstack/ui'
import { replayMask } from '@/lib/replay-privacy'
import type { Project } from '@/server/hosting-projects'
import type { ProjectUsage, UsageHome, UsageSnapshot, UsageSummary } from '@/server/hosting-usage'
import { Retry } from './detail-parts'
import { allowanceText, amounts, cutoff, dateName, metricName, money, pairCharges, qualityText, reading, shape } from './usage-format'
import { useOverviewUsage, type useHomeUsage } from './use-usage'
import './usage-summary.css'

const { Popover, PopoverContent, PopoverTrigger } = ui

export function UsageCutoff({ data }: { data: UsageSnapshot }) {
  return data.as_of ? <span>Through <time dateTime={data.as_of}>{cutoff(data.as_of)}</time></span>
    : <span>Coverage unavailable</span>
}

export function UsageAllowances({ data, expanded }: { data?: UsageSnapshot; expanded?: boolean }) {
  if (!data?.allowances.length) return null
  return (
    <details className="usage-allowances" open={expanded}>
      <summary>Plan allowances</summary>
      <ul>
        {data.allowances.map((item) => (
          <li key={item.metric}>
            <b>{allowanceText(item)}</b>
            {item.scope === 'org' && <> shared across your organization
              {' · '}{dateName(item.period_start)} to {dateName(item.period_end)}
              {item.changed_during_period && ' · Plan changed during this period'}</>}
          </li>
        ))}
      </ul>
      <p>These are your full plan limits. Current usage hasn’t been deducted.</p>
    </details>
  )
}

function qualityNote(quality: UsageSummary['totals']['sandbox_quality']) {
  return quality === 'estimated' ? 'Est. ' : quality === 'partial' ? 'Partial ' : ''
}

function CompactUsage({ data, month }: { data: UsageSummary; month: string }) {
  const { sandbox, tentative } = amounts(data)
  if (!sandbox && !tentative) {
    const current = data.totals.metrics.filter((item) => item.usage_month === month)
    const compute = current.filter((item) => item.metric === 'compute')
    if (compute.length === 1) return <span>{qualityNote(compute[0].quality)}{reading(compute[0])}</span>
    const copies = current.find((item) => item.metric === 'copies.current' && item.quantity !== null && item.quality !== 'unavailable')
    if (copies) return <span>{qualityNote(copies.quality)}{reading(copies)} running {copies.quantity === '1' ? 'copy' : 'copies'}</span>
    if (compute.length) return <span>{compute.length} machine sizes</span>
    const sample = current.find((item) => item.metric !== 'compute.sandbox_charge')
    if (sample) return <span>{metricName[sample.metric]} · {qualityNote(sample.quality)}{reading(sample)}</span>
    return <span>{data.totals.metrics.some((item) => item.usage_month !== month) ? 'Corrections' : 'No usage recorded'}</span>
  }
  return <>
    <span>Sandbox <b>{sandbox ? qualityNote(data.totals.sandbox_quality) + sandbox : 'Unavailable'}</b></span>
    <span>Tentative <b>{data.totals.estimate_quality === 'partial' && 'Partial '}{tentative ?? 'Price pending'}</b></span>
  </>
}

function ComputeBySize({ data }: { data: ProjectUsage }) {
  const sizes = pairCharges(data.totals.metrics).filter(({ line }) =>
    line.metric === 'compute' && line.usage_month === data.month)
  if (!sizes.length) return null
  // Compare only the month's sandbox amounts. Corrections retain their
  // original month in the full report and are included in the server totals.
  const costs = sizes.map(({ charge }) => charge?.quantity && charge.quality !== 'unavailable' ? BigInt(charge.quantity) : null)
  const max = costs.reduce<bigint>((peak, value) => value !== null && value > peak ? value : peak, 0n)
  return (
    <section className="usage-sizes">
      <h3>{max ? 'Sandbox charges by size' : 'Compute by size'}</h3>
      <dl>{sizes.map(({ line, charge }, index) => {
        const cost = costs[index]
        const amount = charge && money(charge.quantity, charge.quality)
        return (
          <div key={line.dimension}>
            <dt>{shape(line.dimension) || 'Compute'}</dt>
            <dd>{qualityNote(line.quality)}{reading(line)}</dd>
            {!!max && <>
              <dd className="usage-bar" aria-hidden>{cost !== null && cost > 0n &&
                <i style={{ width: Number(cost * 10_000n / max) / 100 + '%' }} />}</dd>
              <dd>{charge && amount ? qualityNote(charge.quality) + amount : 'Unavailable'}</dd>
            </>}
          </div>
        )
      })}</dl>
      {data.totals.metrics.some((line) => line.usage_month !== data.month) && <p>Totals include corrections from earlier months.</p>}
    </section>
  )
}

export function UsageAmounts({ data }: { data: UsageSummary }) {
  const { sandbox, tentative } = amounts(data)
  const { sandbox_quality, estimate_quality } = data.totals
  if (!sandbox && !tentative) return null
  return (
    <dl className="usage-amounts">
      <div>
        <dt>Sandbox charges</dt>
        <dd><b>{sandbox ?? 'Unavailable'}</b>{sandbox && <span>{qualityText[sandbox_quality]}</span>}</dd>
        <dd>{sandbox_quality === 'partial' && 'Known charges only. '}Before plan allowances and credits</dd>
      </div>
      <div>
        <dt>Tentative Hosting estimate</dt>
        <dd><b>{tentative ?? 'Price pending'}</b>{estimate_quality === 'partial' && <span>Partial</span>}</dd>
        <dd>{estimate_quality === 'partial' && 'Known estimates only. '}Proposed, not charged</dd>
      </div>
    </dl>
  )
}

export function HomeUsageNote({ usage }: { usage: ReturnType<typeof useHomeUsage> }) {
  if (usage?.error) return <Retry onRetry={() => void usage.retry?.()}>Couldn’t load this month’s usage.</Retry>
  const data = usage?.data
  if (!data) return null
  return (
    <div className="usage-home-note start-meta">
      <span>This month · <UsageCutoff data={data} /></span>
      {data.projects_truncated && <span>Usage here covers 100 projects. Open any other project to see its usage.</span>}
      {data.pricing && <span>Sandbox charges are before allowances and credits. Tentative Hosting estimates aren’t charged.</span>}
      <UsageAllowances data={data} />
    </div>
  )
}

export function HomeUsageLink({ data, project }: { data: UsageHome; project: Project }) {
  const item = data.projects.find((row) => row.project_id === project.id)
  // Past 100 projects Home leaves some out. Say so instead of a blank cell.
  if (!item && !data.projects_truncated) return null
  return (
    <Link to="/hosting/$project/usage" params={{ project: project.slug }} className="usage-home-link">
      <span className="sr-only">Usage for {project.name} this month.</span>
      {!item ? 'See usage' : data.as_of ? <CompactUsage data={item} month={data.month} /> : 'No readings yet'}
    </Link>
  )
}

export function OverviewUsage({ project }: { project: Project }) {
  const usage = useOverviewUsage(project.id)
  const [open, setOpen] = useState(false)
  if (!usage) return null
  const { data, error, retry } = usage
  const params = { project: project.slug }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button className="hosting-control usage-trigger" type="button">
          <ChartNoAxesCombined size={15} aria-hidden />
          This month
          {data?.as_of && <span className="usage-trigger-values"><CompactUsage data={data} month={data.month} /></span>}
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={6} collisionPadding={10} className="usage-popover"
        aria-label="This month" {...replayMask}>
        <div className="flex items-center gap-2">
          <h2 className="flex-1 text-sm font-medium text-brand-main-50">This month</h2>
          <button aria-label="Close" className="start-quiet" type="button" onClick={() => setOpen(false)}>
            <X size={15} aria-hidden />
          </button>
        </div>
        {error ? <Retry onRetry={() => void retry?.()}>Couldn’t load usage.</Retry>
          : !data ? <p role="status">Loading usage…</p> : <>
            <UsageCutoff data={data} />
            <UsageAmounts data={data} />
            <ComputeBySize data={data} />
            {!data.totals.metrics.length && <p>{data.as_of ? 'No usage recorded.' : 'No readings yet.'}</p>}
            <UsageAllowances data={data} />
          </>}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Link to="/hosting/$project/usage" params={params} className="hosting-control">
            View usage <ChevronRight aria-hidden size={14} />
          </Link>
          {data?.environments.some((item) => item.environment_id === project.production_id) &&
            <Link to="/hosting/$project/usage" params={params} search={{ environment_id: project.production_id }}
              className="hover:underline">Production only</Link>}
        </div>
      </PopoverContent>
    </Popover>
  )
}
