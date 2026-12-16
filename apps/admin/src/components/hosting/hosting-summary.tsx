import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { SkelBlock } from '@everstack/ui/rows'
import { ChevronRight, TriangleAlert } from 'lucide-react'
import { domainsFor, issueCount, partialApps } from './map-facts'
import { needsAttention, type HostingMap } from './map-model'
import { HostingPicker } from '@/components/layout/shell/hosting-picker'
import { ResourceLink } from './resource-link'
import { PAGE_SIZE, type useHostingMap } from './use-hosting-map'
import './hosting-summary.css'

type Overview = ReturnType<typeof useHostingMap>

type Props = {
  data: Pick<Overview, 'map' | 'appsEnabled' | 'appsPending' | 'catalog' | 'databasesPending' | 'sites' |
    'sitesPending' | 'total' | 'running' | 'issues' | 'issuesPending' | 'problems'> & { access: { deploy: boolean } }
  traffic?: { requestsPerMinute: number; history: number[]; failurePercent?: number }
  speedMs?: number
}

type Figure = {
  name: string
  label?: ReactNode
  value?: string | number
  detail?: string
  note?: string
  history?: number[]
}

export function TrafficChart({ history, max }: { history: number[]; max?: number }) {
  if (history.length < 2 || !history.every((v) => Number.isFinite(v) && v >= 0)) return null
  const ceiling = max ?? Math.max(1, ...history) * 1.12
  const points = history.map((v, i) => `${(100 * i / (history.length - 1)).toFixed(2)},${(100 - v / ceiling * 100).toFixed(2)}`).join(' ')
  return (
    <svg className="hosting-chart" aria-hidden viewBox="0 0 100 100" preserveAspectRatio="none">
      <polygon points={`0,100 ${points} 100,100`} fill="currentColor" opacity="0.1" />
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round"
        vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

function figures({ data, traffic, speedMs }: Props) {
  const { map, catalog, sites, total, running, appsEnabled, issues } = data
  const partial = partialApps(data)
  const result: Figure[] = []
  if (traffic && Number.isFinite(traffic.requestsPerMinute) && traffic.requestsPerMinute >= 0) {
    result.push({ name: 'Traffic', value: traffic.requestsPerMinute, detail: 'requests a minute', history: traffic.history })
  } else if (data.appsPending) {
    result.push({ name: 'Apps' })
  } else if (appsEnabled) {
    const live = map.apps.filter((app) => app.status === 'Live' || app.status === 'Running').length
    result.push({ name: partial ? 'Apps shown' : 'Apps', value: map.apps.length, detail: `${live} running` })
  }
  if (speedMs !== undefined && Number.isFinite(speedMs) && speedMs >= 0) {
    result.push({ name: 'Speed', value: speedMs + ' ms', detail: 'typical response' })
  } else if (data.databasesPending) {
    result.push({ name: 'Databases' })
  } else if (catalog) {
    const linked = map.databases.filter((db) => db.linked_apps.length).length
    result.push({ name: 'Databases', value: map.databases.length, detail: `${linked} linked`,
      label: map.databases.length
        ? <HostingPicker picker="stores" choices={map.databases} className="hover:underline">Databases</HostingPicker>
        : <Link to="/deployments/sandboxes" search={{ view: 'databases' }}>Databases</Link> })
  }
  if (data.issuesPending) result.push({ name: 'Issues' })
  else if (issues) {
    const rate = traffic?.failurePercent
    result.push({
      name: 'Issues', label: <Link to="/observability/issues" search={{ range: '24h', status: 'unresolved', sort: 'users' }}>Issues</Link>,
      value: issues.count || issues.truncated ? issueCount(issues) : 'None', detail: issues.count ? 'open' : undefined,
      note: rate !== undefined && rate >= 0 && rate <= 100 ? `${rate}% of requests fail` : undefined,
    })
  }
  if (data.appsPending) result.push({ name: 'Domains' })
  else if (appsEnabled && (!partial || map.apps.length)) {
    const { host, target, detail } = domainsFor(map.apps)
    const name = partial ? 'Domains shown' : 'Domains'
    const label = target
      ? <Link to="/hosting/apps/$sandboxId" params={{ sandboxId: target.id }} search={{ tab: 'domains' }}>{name}</Link>
      : undefined
    result.push({ name, label, value: host || 'None', note: detail })
  }

  if (result.length < 4 && total !== undefined) {
    result.push({ name: 'Sandboxes', value: total, detail: total > PAGE_SIZE ? 'in this instance' : `${running} running`,
      label: <Link to="/deployments/sandboxes">Sandboxes</Link> })
  }
  if (result.length < 4 && data.sitesPending) result.push({ name: 'Sites' })
  else if (result.length < 4 && sites && !data.problems.includes('sites')) {
    const active = map.sites.filter((site) => site.status === 'active').length
    result.push({ name: 'Sites', label: <Link to="/sites">Sites</Link>, value: map.sites.length, detail: `${active} active` })
  }
  if (result.length < 4 && map.agents.length) result.push({ name: 'Agents shown', value: map.agents.length })
  if (result.length < 4 && map.buckets.length) result.push({ name: 'Buckets shown', value: map.buckets.length })
  return result
}

export function SummaryStrip(props: Props) {
  return <SummaryCells cells={figures(props)} />
}

export function SummaryCells({ cells }: { cells: Figure[] }) {
  if (!cells.length) return null
  return (
    <dl aria-label="Hosting summary" className="hosting-summary">
      {cells.map(({ name, label, value, detail, note, history }) => (
        <div key={name} className="hosting-stat">
          <dt>{label ?? name}</dt>
          {value === undefined ? (
            <dd aria-busy="true" className="mt-1">
              <span className="sr-only">Loading</span><SkelBlock className="h-4 w-20" />
            </dd>
          ) : (
            <dd>
              <b>{value}</b>
              {detail && <span>{detail}</span>}
              {history && <TrafficChart history={history} />}
            </dd>
          )}
          {note && <dd>{note}</dd>}
        </div>
      ))}
    </dl>
  )
}

export function NeedsAttention({ map }: { map: HostingMap }) {
  const items = needsAttention(map)
  if (!items.length) return null
  return (
    <section aria-labelledby="hosting-attention" className="mt-8">
      <h2 id="hosting-attention" className="mb-2.5 text-sm font-medium text-brand-main-50">Needs attention</h2>
      <div className="grid divide-y divide-[var(--es-edge)] rounded-xl shadow-[0_0_0_1px_var(--es-edge)]">
        {items.map((item) => (
          <ResourceLink key={`${item.kind}:${item.id}`} resource={item}
            className="flex min-w-0 items-center gap-3 px-4 py-3 text-[13px] outline-none first:rounded-t-xl last:rounded-b-xl hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]">
            <TriangleAlert aria-hidden className="size-4 shrink-0 text-danger" />
            <span className="flex min-w-0 flex-1 flex-col gap-x-4 md:flex-row md:items-center">
              <span className="min-w-0 truncate font-medium text-brand-main-50 md:w-1/4">{item.name}</span>
              <span className="text-brand-main-300">{item.reason}</span>
            </span>
            <ChevronRight aria-hidden className="size-4 shrink-0 text-brand-main-400" />
          </ResourceLink>
        ))}
      </div>
    </section>
  )
}
