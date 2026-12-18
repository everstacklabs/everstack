import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import type { Environment, Project, Resource } from '@/server/hosting-projects'
import type { ProductAccess } from '@/server/hosting-policy'
import { BrandMark } from './brand-mark'
import { Retry } from './detail-parts'
import { PlaceResources } from './place-resources'
import { archived, resourceDetail } from './project-unplaced'
import { ResourceMark } from './resource-cards'
import { SiteChoices } from './site-choices'
import { StartChoice } from './start-choice'
import type { Start } from './start-options'
import { productionQuery, useMachineMarks, useProjects, useUnplaced } from './use-projects'

export function ExistingChoices({ term, copies, inside, move, next, products, sitesOnly }: {
  term: string; copies?: Resource[]; inside: boolean; move?: boolean; next: Start; products: ProductAccess; sitesOnly?: boolean
}) {
  const inventory = useUnplaced(!copies, undefined, products)
  const marks = useMachineMarks(!sitesOnly)
  if (!copies && inventory.isPending) return <p className="start-note" role="status">Looking for resources…</p>
  if (!copies && inventory.isError) return <Retry onRetry={inventory.refetch}>Couldn’t load resources.</Retry>
  const matches = (input: string) => input.toLowerCase().includes(term)
  const sites = !copies && products.canPlaceSites ? inventory.data?.sites?.filter((site) =>
    matches([site.name, site.id, 'Website'].join(' '))) ?? [] : []
  if (sitesOnly) return <SiteChoices sites={sites} next={next} filtered={!!term} />
  const rows = (copies ?? inventory.data?.resources ?? []).filter((item) =>
    !archived(item) && matches([item.name, item.id, item.kind].join(' ')))
  const groups = !inside && !copies ? inventory.data?.suggestions.filter((item) => matches(item.repository)) ?? [] : []
  return (
    <>
      <p className="start-note">{copies ? 'Choose the right copy by ID.' :
        'Things that are not in a project. Moving one keeps its data and address.'}</p>
      {rows.map((item) => (
        <StartChoice key={item.kind + '/' + item.id}
          icon={<ResourceMark kind={item.kind} className="size-5" mark={marks?.get(item.id)} />}
          title={item.name} detail={resourceDetail(item, marks) + ' · ' + item.id}
          select={() => next({ kind: 'place', resource: item, move })} />
      ))}
      {!!sites.length && <SiteChoices sites={sites} next={next} />}
      {!!groups.length && <p className="start-note">Start with a group of apps</p>}
      {groups.map(({ repository, sandbox_ids }) => (
        <StartChoice key={repository} title={repository} detail={sandbox_ids.length + ' from this repository'}
          icon={<BrandMark name="github" size={18} />} select={() => next({ kind: 'group', repository })} />
      ))}
      {!rows.length && !groups.length && !sites.length && <p className="start-note">No matching resources.</p>}
    </>
  )
}

type Embedded = { onClose: () => void; onBusy: (busy: boolean) => void }

function MoveToProject({ project, resource, onClose, onBusy }: Embedded & { project: Project; resource: Resource }) {
  const result = useQuery(productionQuery(useHostingKey(), project.slug))
  if (result.isPending) return <p className="start-note" role="status">Loading Production…</p>
  if (result.isError) return <Retry onRetry={result.refetch}>Couldn’t load Production.</Retry>
  if (result.data.project.id !== project.id || result.data.truncated) {
    return <p className="start-note" role="alert">Couldn’t verify this project. Choose another project.</p>
  }
  return <PlaceResources kind={resource.kind} environment={result.data}
    embedded={{ resource, move: true, onBusy }} onClose={onClose} />
}

export function PlaceChoice({ resource, environment, move, onClose, onBusy, busy }: Embedded & {
  resource: Resource; environment?: Environment; move?: boolean; busy: boolean
}) {
  const projects = useProjects(!!move)
  const [project, setProject] = useState<Project>()
  const embedded = { resource, onBusy }
  if (environment) return <PlaceResources environment={environment} kind={resource.kind} embedded={embedded} onClose={onClose} />
  if (!move) return <PlaceResources canPlace embedded={embedded} onClose={onClose} />
  if (projects.isError) return <Retry onRetry={projects.refetch}>Couldn’t load projects.</Retry>
  return (
    <>
      <label className="grid gap-1.5 px-5 pt-4">
        Destination project
        <select className="project-field" aria-label="Destination project" value={project?.id ?? ''} disabled={busy || projects.isPending}
          onChange={(event) => setProject(projects.data?.find((item) => item.id === event.target.value))}>
          <option value="">Choose a project</option>
          {projects.data?.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
      </label>
      {project && <MoveToProject key={project.id} project={project} resource={resource} onClose={onClose} onBusy={onBusy} />}
    </>
  )
}
