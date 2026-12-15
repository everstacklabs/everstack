import { SkelBlock } from '@everstack/ui/rows'
import { ChevronRight, TriangleAlert } from 'lucide-react'
import { needsAttention, type HostingMap } from './map-model'
import { ResourceLink } from './resource-link'
import { PAGE_SIZE, type useHostingMap } from './use-hosting-map'

type Overview = ReturnType<typeof useHostingMap>

export function SummaryStrip({ data }: { data: Overview }) {
  const { map, catalog, sites, total, running, appsEnabled } = data
  const paged = total !== undefined && total > PAGE_SIZE
  const failed = map.sandboxes.some((read) => read.failed)
  const figures: { label: string; value?: number; detail?: string }[] = []
  if (data.appsPending) {
    figures.push({ label: paged ? 'Apps shown' : 'Apps' })
  } else if (appsEnabled) {
    const live = map.apps.filter((app) => app.status === 'Live' || app.status === 'Running').length
    figures.push({ label: paged || failed ? 'Apps shown' : 'Apps', value: map.apps.length, detail: `${live} running` })
  }
  if (total !== undefined) {
    figures.push({ label: 'Sandboxes', value: total, detail: paged ? 'in this instance' : `${running} running` })
  }
  if (data.databasesPending) {
    figures.push({ label: 'Databases' })
  } else if (catalog) {
    const linked = map.databases.filter((db) => db.linked_apps.length).length
    figures.push({ label: 'Databases', value: map.databases.length, detail: `${linked} linked` })
  }
  if (data.sitesPending) {
    figures.push({ label: 'Sites' })
  } else if (sites && !data.problems.includes('sites')) {
    const active = map.sites.filter((site) => site.status === 'active').length
    figures.push({ label: 'Sites', value: map.sites.length, detail: `${active} active` })
  }
  if (!figures.length) return null
  return (
    <dl aria-label="Hosting summary" className="grid grid-cols-2 gap-px overflow-hidden rounded-xl bg-[var(--es-edge)] shadow-[0_0_0_1px_var(--es-edge)] md:grid-flow-col md:auto-cols-fr md:grid-cols-none">
      {figures.map(({ label, value, detail }) => (
        <div key={label} className="bg-[var(--es-raised-bg)] px-4 py-3 last:odd:max-md:col-span-2">
          <dt className="text-xs text-brand-main-400">{label}</dt>
          {value === undefined ? (
            <dd aria-busy="true" className="mt-1 flex h-7 items-center">
              <span className="sr-only">Loading</span><SkelBlock className="h-4 w-20" />
            </dd>
          ) : (
            <dd className="mt-1 flex flex-wrap items-baseline gap-x-2 text-xs text-brand-main-400">
              <span className="text-lg font-medium tracking-tight text-brand-main-50 tabular-nums">{value}</span>
              {detail}
            </dd>
          )}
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
