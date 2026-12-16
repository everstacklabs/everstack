import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useRouterState } from '@tanstack/react-router'
import { Check, ChevronsUpDown, Folder, Plus } from 'lucide-react'
import { ui } from '@everstack/ui'
import { useHostingKey, usePublishHosting, type HostingInfo } from '@/components/layout/shell/hosting-scope'
import { replayMask } from '@/lib/replay-privacy'
import type { ProjectCapabilities } from '@/server/hosting-policy'
import type { Component, Environment, Project } from '@/server/hosting-projects'
import { releaseNumber } from './app-detail'
import { AppMark } from './app-card'
import type { AppNode } from './map-model'
import { StartPalette } from './start-palette'
import { componentResource, isDatabase, projectMap, type ProjectMap } from './project-model'
import { productionQuery, useProjectCapabilities, useProjects } from './use-projects'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } = ui

function ProjectSwitcher({ project, caps, app }: { project: Project; caps: ProjectCapabilities; app?: AppNode }) {
  const [open, setOpen] = useState(false)
  const [creating, setCreating] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const list = useProjects(open)
  return (
    <>
      <DropdownMenu modal={false} open={open} onOpenChange={setOpen}>
        <DropdownMenuTrigger asChild>
          <button ref={trigger} type="button" className="hosting-project-switch" {...replayMask}>
            <span className="sr-only">Switch project, </span>
            <span aria-hidden className="grid shrink-0">{app ? <AppMark app={app} className="size-4" /> : <Folder size={15} />}</span>
            <span className="truncate">{project.name}</span><ChevronsUpDown size={14} aria-hidden />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent className="project-menu" align="start" sideOffset={6} collisionPadding={8} {...replayMask}
          onCloseAutoFocus={(event) => { if (creating) event.preventDefault() }}>
          {list.isPending && <p role="status" className="p-2">Loading projects…</p>}
          {list.isError && <DropdownMenuItem onSelect={(event) => {
            event.preventDefault()
            void list.refetch()
          }}>Couldn’t load projects. Try again</DropdownMenuItem>}
          {list.data?.map((item) => (
            <DropdownMenuItem key={item.id} asChild textValue={item.name}>
              <Link to="/hosting/$project/production" params={{ project: item.slug }}
                aria-current={item.id === project.id ? 'page' : undefined}>
                <Folder aria-hidden className="size-[15px]" />
                <span className="min-w-0 flex-1 truncate">{item.name}</span>
                {item.id === project.id && <Check aria-hidden size={15} />}
              </Link>
            </DropdownMenuItem>
          ))}
          {caps.write && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => setCreating(true)}><Plus aria-hidden size={15} />New project</DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {creating && caps.write && <StartPalette caps={caps} onClose={() => {
        setCreating(false)
        trigger.current?.focus()
      }} />}
    </>
  )
}

function EnvironmentSwitcher({ slug }: { slug: string }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className="hosting-project-switch" aria-label="Switch environment, Production">
          Production <ChevronsUpDown size={14} aria-hidden />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="project-menu" align="start" sideOffset={6}>
        <DropdownMenuItem asChild>
          <Link to="/hosting/$project/production" params={{ project: slug }} aria-current="page">
            <span className="flex-1">Production</span><Check aria-hidden size={15} />
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem disabled>Preview <span className="ml-auto text-xs">Coming soon</span></DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function projectInfo(environment: Environment, { map, sandboxes }: ProjectMap, caps: ProjectCapabilities, scope: string): HostingInfo {
  const { project } = environment
  const apps = map.apps.map(({ id, name }) => ({ id, name }))
  const machines = sandboxes.map(({ id, name }) => ({ id, name }))
  return {
    name: project.name,
    project: { slug: project.slug, id: project.id, scope },
    switcher: <ProjectSwitcher key={project.id} project={project} caps={caps} app={map.apps[0]} />,
    environmentSwitcher: <EnvironmentSwitcher slug={project.slug} />,
    issues: environment.issues?.open_count ? String(environment.issues.open_count) : undefined,
    databases: !!map.databases.length,
    stores: map.databases.map(({ id, name }) => ({ id, name })),
    machines,
    deployments: apps,
    releases: map.apps.flatMap(({ id, name, releaseId }) => releaseId
      ? [{ id, name: name + ' release ' + releaseNumber(releaseId), releaseId }] : []),
    jobs: caps.production ? [...apps, ...machines] : [],
    domains: map.apps.filter((app) => !app.worker && (app.host || app.domain))
      .map(({ id, name, domain, host }) => ({ id, name, domain: domain || host })),
    variables: caps.production ? apps : [],
    sites: false,
  }
}

export const emptyHosting: HostingInfo = {
  name: '', deployments: [], variables: [], stores: [], sites: false, jobs: [], databases: false, domains: [],
}

export type ProjectService = {
  environment: Environment
  caps: ProjectCapabilities
  item: Component
  model: ProjectMap
  scope: string
  column?: string
}

type DetailProject = { info: HostingInfo; service?: ProjectService }

export function serviceProject(environment: Environment, item: Component, caps: ProjectCapabilities, scope: string, column?: string) {
  const model = projectMap(environment)
  return {
    info: projectInfo(environment, model, caps, scope),
    service: { environment, item, model, caps, scope, column },
  }
}

export function mapTarget({ environment, item, scope, column }: ProjectService) {
  const { project } = environment
  const kind = isDatabase(item) ? 'database' : item.kind === 'sandbox' ? 'sandbox' : 'app'
  const resource = kind + '/' + componentResource(item)
  return {
    to: '/hosting/$project/production', params: { project: project.slug },
    state: { hostingReturn: { project: project.id, scope, resource, column } },
  } as const
}

// A resource URL has no project slug. Verify the navigation hint against
// one environment, including after refresh or a move in another tab.
export function useDetailProject(kind: 'app' | 'database', id: string): DetailProject | undefined {
  // The URL changes before a lazy outlet unmounts. Keep that outlet on
  // its own project so leaving a database cannot start instance probes.
  const state = useRouterState({
    select: ({ isLoading, location, resolvedLocation }) =>
      (isLoading ? resolvedLocation ?? location : location).state,
  })
  const hint = state?.hostingProject
  const key = useHostingKey()
  const scope = JSON.stringify(key)
  const slug = hint && hint.scope === scope ? hint.slug : ''
  const caps = useProjectCapabilities(!!slug)
  const available = caps.isSuccess && caps.data.redesign && caps.data.enabled
  const production = useQuery({ ...productionQuery(key, available ? slug : ''), refetchInterval: 30_000 })
  const environment = production.isSuccess ? production.data : undefined
  if (slug && (caps.isPending || (available && production.isPending))) return { info: emptyHosting }
  if (environment && available && environment.project.id === hint?.id) {
    const item = environment.components.find((component) => component.kind !== 'sandbox' &&
      (kind === 'database') === isDatabase(component) && componentResource(component) === id)
    if (item) return serviceProject(environment, item, caps.data, scope, state.hostingColumn)
  }
}

export function usePublishDetail(info: HostingInfo, detail: DetailProject | undefined, appId?: string) {
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  const project = detail?.info
  const service = detail?.service
  const history = info.releases?.filter((item) => item.id === appId)
  usePublishHosting(project?.project && service ? {
    ...project, active: 'overview', crumb: info.parent ? info.crumb : service.item.name,
    crumbMark: info.crumbMark, parent: info.parent, sites: info.sites,
    start: () => setOpen((value) => !value),
    settings: service.caps.write || service.caps.remove ? () => void navigate({
      to: '/hosting/$project/production', params: { project: service.environment.project.slug },
      state: { hostingSettings: project.project },
    }) : undefined,
    environmentSwitcher: <Link {...mapTarget(service)} className="hosting-project-switch">Production</Link>,
    releases: history?.length ? [...history, ...(project.releases ?? []).filter((item) => item.id !== appId)]
      : project.releases,
  } : project ?? info)
  return open && service && <StartPalette caps={service.caps} environment={service.environment} onClose={() => setOpen(false)} />
}
