import { useEffect, useRef, useState } from 'react'
import { ChevronDown, ChevronUp } from 'lucide-react'
import { phaseLabel } from '@/components/deployments/sandbox/sandbox-model'
import type { Resource } from '@/server/hosting-projects'
import type { ProductAccess } from '@/server/hosting-policy'
import { UnplacedSites } from './site-choices'
import { Retry } from './detail-parts'
import { isDatabase, kinds, type MachineMarks } from './project-model'
import { ResourceLink } from './resource-link'
import { ResourceMark } from './resource-cards'
import { resourceGroups, type Start } from './start-options'
import { useUnplaced } from './use-projects'

export function archived(resource: Resource) {
  return resource.status === 'archived'
}

export function resourceDetail(resource: Resource, marks?: MachineMarks) {
  const mark = !isDatabase(resource) && marks?.get(resource.id)
  const status = mark && mark.phase ? phaseLabel(mark.phase) : resource.status.slice(0, 1).toUpperCase() + resource.status.slice(1)
  const since = mark && mark.since && ['Sleeping', 'Stopped', 'Archived'].includes(status) && Number.isFinite(Date.parse(mark.since))
    ? ' since ' + new Date(mark.since).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }) : ''
  return [kinds[resource.kind], status + since, mark && mark.spec].filter(Boolean).join(' · ')
}

function LooseRow({ copies, start, move, marks }: {
  copies: Resource[]; start?: Start; move: boolean; marks?: MachineMarks
}) {
  const [item] = copies
  const many = copies.length > 1
  const choose = (move: boolean) => start?.(many ? { kind: 'existing', copies, move } : { kind: 'place', resource: item, move })
  const kind = isDatabase(item) ? 'database' : item.kind === 'sandbox' ? 'sandbox' : 'app'
  return (
    <div className="loose-row">
      <ResourceMark kind={item.kind} mark={marks?.get(item.id)} className="size-[22px] shrink-0" />
      <div className="grid min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2 text-[13px] font-medium text-brand-main-50">
          {many ? <><span className="truncate">{item.name}</span><span className="loose-duplicate">{copies.length} with this name</span></>
            : <ResourceLink className="truncate hover:underline" resource={{ kind, id: item.id }}>{item.name}</ResourceLink>}
        </div>
        <span className="start-meta truncate">{many ? kinds[item.kind] + ' · Choose a copy by ID' : resourceDetail(item, marks)}</span>
      </div>
      <div className="loose-actions">
        {many && <button type="button" className="hosting-control" disabled>Keep one <span className="text-xs">Coming soon</span></button>}
        {archived(item)
          ? <ResourceLink className="hosting-control" resource={{ kind: 'sandbox', id: item.id }}>View sandbox</ResourceLink>
          : start && <>
            <button type="button" className="hosting-control" onClick={() => choose(false)}>Start a project</button>
            {move && <button type="button" className="start-quiet" onClick={() => choose(true)}>Move to project</button>}
          </>}
      </div>
    </div>
  )
}

export function Unplaced({ start, move, marks, scrollTo, products }: {
  start?: Start; move: boolean; marks?: MachineMarks; scrollTo: boolean; products: ProductAccess
}) {
  const query = useUnplaced(true, undefined, products)
  const [show, setShow] = useState(false)
  const section = useRef<HTMLElement>(null)
  useEffect(() => {
    if (scrollTo && query.isSuccess) section.current?.scrollIntoView?.({ block: 'start' })
  }, [scrollTo, query.isSuccess])
  if (query.isError) return <Retry onRetry={query.refetch}>Couldn’t load resources outside projects.</Retry>
  const resources = query.data?.resources ?? []
  const active = resources.filter((item) => !archived(item))
  const hidden = resources.filter(archived)
  const groups = resourceGroups(active)
  const duplicates = active.length - groups.length
  const sites = query.data?.sites ?? []
  const total = active.length + sites.length
  const group = (title: string, rows: Resource[][]) => rows.length > 0 && (
    <div className="mt-3.5">
      <h3 className="start-meta mb-1">{title}, {rows.length}</h3>
      {rows.map((copies) => <LooseRow key={copies[0].kind + '/' + copies[0].id} copies={copies}
        move={move} marks={marks} start={start} />)}
    </div>
  )
  const Icon = show ? ChevronUp : ChevronDown
  return (
    <section id="unplaced" ref={section} className="mt-[34px]" aria-label="Not in a project">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
        <h2 className="text-sm font-medium text-brand-main-50">Not in a project</h2>
        <span className="start-meta">{query.isPending ? 'Loading resources…' :
          total + (total === 1 ? ' resource' : ' resources') +
          (duplicates ? ', ' + duplicates + (duplicates === 1 ? ' duplicate' : ' duplicates') : '')}</span>
      </div>
      {group('Apps', groups.filter(([item]) => item.kind === 'app'))}
      {group('Workers', groups.filter(([item]) => item.kind === 'worker'))}
      <UnplacedSites sites={sites} move={move} start={products.canPlaceSites ? start : undefined} />
      {group('Databases', groups.filter(([item]) => isDatabase(item)))}
      {group('Sandboxes', groups.filter(([item]) => item.kind === 'sandbox'))}
      {show && group('Archived', hidden.map((item) => [item]))}
      {!!hidden.length && <button type="button" className="start-quiet mt-2.5" aria-expanded={show} onClick={() => setShow(!show)}>
        <Icon size={14} aria-hidden />{show ? 'Hide archived' : 'Show ' + hidden.length + ' archived'}
      </button>}
    </section>
  )
}
