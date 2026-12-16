import { useRef, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Ellipsis, FolderMinus, Pencil, Plus, Trash2, TriangleAlert } from 'lucide-react'
import { ui } from '@everstack/ui'
import { HostingPicker } from '@/components/layout/shell/hosting-picker'
import { useHostingKey, usePublishHosting } from '@/components/layout/shell/hosting-scope'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { useHostingCapabilities } from '@/hooks/sites/use-sites'
import { replayMask } from '@/lib/replay-privacy'
import type { ProjectCapabilities } from '@/server/hosting-policy'
import { ProjectError, type Environment, type Resource } from '@/server/hosting-projects'
import { BrandMark } from './brand-mark'
import { DetailMessage } from './detail-parts'
import { HostingMap } from './hosting-map'
import { HostingSkeleton } from './hosting-skeleton'
import { NeedsAttention, SummaryCells } from './hosting-summary'
import { domainsFor } from './map-facts'
import { PlaceResources } from './place-resources'
import { EditProject, type Edit } from './project-forms'
import { kinds, projectMap, type ProjectMap } from './project-model'
import { projectInfo } from './project-navigation'
import { ResourceMark } from './resource-cards'
import { ResourceLink } from './resource-link'
import { ProductionActivity } from './push-activity'
import { productionQuery, useMachineMarks, useProjectCapabilities, useProjectRelease, useUnplaced } from './use-projects'

const { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger, DropdownMenuItem, Popover, PopoverAnchor } = ui
type Addition = { kind: Resource['kind']; mark: ReactNode }

function AddOptions({ select }: { select: (item: Addition) => void }) {
  const inventory = useUnplaced()
  const marks = useMachineMarks(true)
  // The inventory only suggests apps with a GitHub source.
  const fromGitHub = new Set(inventory.data?.suggestions.flatMap((group) => group.sandbox_ids))
  return (Object.keys(kinds) as Resource['kind'][]).map((kind) => {
    const choices = inventory.data?.resources.filter((item) => item.kind === kind) ?? []
    const gitHub = kind === 'app' && choices.length > 0 && choices.every((item) => fromGitHub.has(item.id))
    const machines = choices.map((item) => marks?.get(item.id))
    const first = machines[0]
    const same = machines.every((item) => kind === 'sandbox' ? item?.ubuntu === first?.ubuntu : item?.framework === first?.framework)
    const mark = gitHub ? <BrandMark name="github" size={18} /> :
      <ResourceMark kind={kind} mark={same ? first : undefined} className="size-[18px]" />
    return (
      <DropdownMenuItem key={kind} onSelect={() => select({ kind, mark })}>
        {mark}{kinds[kind]}
      </DropdownMenuItem>
    )
  })
}

function ProjectActions({ caps, environment }: { caps: ProjectCapabilities; environment: Environment }) {
  const [adding, setAdding] = useState<Addition>()
  const [edit, setEdit] = useState<Edit>()
  const settings = useRef<HTMLButtonElement>(null)
  const add = useRef<HTMLButtonElement>(null)
  const canRemove = caps.place && environment.components.length > 0
  return (
    <>
      {(caps.write || caps.remove) && (
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger asChild>
            <button ref={settings} className="hosting-control" type="button" aria-label="Project settings"><Ellipsis aria-hidden /></button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" sideOffset={6} className="project-menu"
            onCloseAutoFocus={(event) => { if (edit) event.preventDefault() }}>
            {caps.write && <DropdownMenuItem onSelect={() => setEdit('Rename project')}><Pencil aria-hidden />Rename project</DropdownMenuItem>}
            {canRemove && <DropdownMenuItem onSelect={() => setEdit('Remove resource')}><FolderMinus aria-hidden />Remove resource</DropdownMenuItem>}
            {caps.remove && <DropdownMenuItem variant="destructive" onSelect={() => setEdit('Delete project')}>
              <Trash2 aria-hidden />Delete project
            </DropdownMenuItem>}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      {caps.place && (
        <Popover modal open={!!adding}>
          <DropdownMenu modal={false}>
            <PopoverAnchor asChild>
              <DropdownMenuTrigger asChild>
                <button ref={add} className="hosting-control" type="button"><Plus aria-hidden size={15} />Add</button>
              </DropdownMenuTrigger>
            </PopoverAnchor>
            <DropdownMenuContent align="end" sideOffset={6} className="project-menu project-add-menu"
              onCloseAutoFocus={(event) => { if (adding) event.preventDefault() }}>
              <AddOptions select={setAdding} />
            </DropdownMenuContent>
          </DropdownMenu>
          {adding && <PlaceResources environment={environment} {...adding} trigger={add} onClose={() => setAdding(undefined)} />}
        </Popover>
      )}
      {edit && (edit === 'Delete project' ? caps.remove : edit === 'Remove resource' ? canRemove : caps.write) &&
        <EditProject environment={environment} action={edit} trigger={settings} onClose={() => setEdit(undefined)} />}
    </>
  )
}

function ProjectSummary({ map, sandboxes, domains }: ProjectMap & { domains: ReturnType<typeof domainsFor> }) {
  const live = map.apps.filter((app) => app.status === 'Live').length
  const linked = map.databases.filter((item) => item.linked_apps.length).length
  return (
    <SummaryCells cells={[
      { name: 'Apps', value: map.apps.length, detail: live + ' live' },
      { name: 'Databases', value: map.databases.length, detail: linked + ' linked',
        label: map.databases.length ? <HostingPicker picker="stores" choices={map.databases}
          className="hover:underline">Databases</HostingPicker> : undefined },
      { name: 'Sandboxes', value: sandboxes.length },
      { name: 'Domains', value: domains.host ?? 'None', note: domains.detail },
    ]} />
  )
}

function ProjectOverview({ environment, caps }: { environment: Environment; caps: ProjectCapabilities }) {
  const key = useHostingKey()
  const model = projectMap(environment, useMachineMarks())
  const { map, main, primary, sandboxes, missing, outside } = model
  const { project, truncated } = environment
  const domains = domainsFor(map.apps)
  const source = useProjectRelease(primary)?.source
  const github = source?.repo && source.ref ? source.repo + ', ' + source.ref : undefined
  const access = useMyAccess()
  const canReadSites = access.isSuccess && !access.data.unavailable &&
    (!access.data.enforced || ['sites.view', 'sites.read'].every((permission) => access.data.permissions.includes(permission)))
  const sites = useHostingCapabilities(canReadSites)
  usePublishHosting({
    ...projectInfo(environment, model, caps, JSON.stringify(key)),
    sites: canReadSites && sites.isSuccess && sites.data.hostingEnabled,
  })
  return (
    <div className="hosting-page project-overview" {...replayMask}>
      <header className="hosting-heading">
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">{project.name}</h1>
          {(github || domains.host) && (
            <div className="mt-px flex min-w-0 items-center gap-1.5 text-xs leading-[17px] text-[var(--hosting-meta)]">
              {github && <BrandMark name="github" size={13} />}
              <span className="truncate">{github ?? domains.host}</span>
            </div>
          )}
        </div>
        <ProjectActions environment={environment} caps={caps} />
        {main && <ResourceLink className="hosting-control" resource={{ kind: 'app', id: main.id }}>
          <span className="truncate">Open {main.name}</span>
        </ResourceLink>}
      </header>
      {(truncated || !!missing.length || !!outside.length) && (
        <div role="alert" className="mb-5 flex items-start gap-3 rounded-lg border border-[var(--es-edge)] px-3.5 py-3">
          <TriangleAlert aria-hidden size={16} className="mt-0.5 shrink-0 text-warning" />
          <ul className="grid min-w-0 gap-1.5 break-words text-brand-main-200">
            {truncated && <li>Only part of Production is shown. Counts and connections may be incomplete.</li>}
            {missing.map((item) => (
              <li key={item.id}>{item.name} · {item.placement === 'machine_replaced' ? 'Machine replaced' :
                item.kind === 'postgres' || item.kind === 'redis' ? 'Database missing' : 'Machine missing'}.
                {caps.place && ' Remove the old entry in Project settings.'}</li>
            ))}
            {outside.map((link) => (
              <li key={link.component_id + '/' + link.service_id}>{link.name} has a {link.state === 'both' ? 'saved and live'
                : link.state === 'serving' ? 'live' : 'saved'} link to a database outside Production.{' '}
                <Link className="underline" to="/hosting/databases/$databaseId" params={{ databaseId: link.service_id }}>
                  {link.service_id}
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
      {environment.components.length ? (
        <>
          <ProjectSummary {...model} domains={domains} />
          <div className="mt-[22px]">
            <HostingMap data={{ map }} sandboxes={sandboxes} truncated={truncated} connect={caps.production ? 'database' : undefined} />
          </div>
          <NeedsAttention map={map} />
          {environment.activity?.some((event) => event.action.startsWith('push_')) &&
            <ProductionActivity events={environment.activity} />}
        </>
      ) : (
        <div className="hd-empty hd-box min-h-60">
          <h2 className="text-sm font-medium text-brand-main-50">No resources in Production</h2>
          <p>{caps.place ? 'Use Add to bring in an existing app, worker, database or sandbox.'
            : 'An owner or admin can add the first resource.'}</p>
        </div>
      )}
    </div>
  )
}

export function ProductionPage({ slug }: { slug: string }) {
  const key = useHostingKey()
  const caps = useProjectCapabilities()
  const result = useQuery(productionQuery(key, caps.isSuccess && caps.data.enabled ? slug : ''))
  if (caps.isError) return <DetailMessage title="Couldn’t check project access" retry={caps.refetch} />
  if (caps.isSuccess && !caps.data.enabled) return <DetailMessage title="Projects are off for this instance" />
  if (result.isError) {
    const missing = result.error instanceof ProjectError && result.error.reason === 'missing'
    return <DetailMessage title={missing ? 'Project not found' : 'Couldn’t load Production'} retry={missing ? undefined : result.refetch} />
  }
  if (!caps.isSuccess || !result.isSuccess) return <div className="hosting-page"><HostingSkeleton /></div>
  return <ProjectOverview key={result.data.project.id} environment={result.data} caps={caps.data} />
}
