import { useContext, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useRouterState } from '@tanstack/react-router'
import { Check, Folder, Plus } from 'lucide-react'
import { ui } from '@everstack/ui'
import { BarSwitcher, MENU_ITEM, NavigationAction, NavigationOpener } from '@/components/layout/shell/bar-menu'
import { useHostingInfo, useHostingKey, usePublishHosting, type HostingInfo } from '@/components/layout/shell/hosting-scope'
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

function ProjectSwitcher({ project, app }: { project: Project; app?: AppNode }) {
  const [open, setOpen] = useState(false)
  const run = useContext(NavigationAction)
  const createProject = useHostingInfo()?.createProject
  const trigger = useRef<HTMLButtonElement>(null)
  const creating = useRef(false)
  const list = useProjects(open)
  return (
    <DropdownMenu modal={false} open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <BarSwitcher ref={trigger} aria-label={'Switch project, ' + project.name} {...replayMask}
          mark={app ? <AppMark app={app} className="size-4 shrink-0" /> : <Folder aria-hidden className="size-4 shrink-0" />}>
          {project.name}
        </BarSwitcher>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-64 p-1.5" align="start" sideOffset={6} collisionPadding={8} {...replayMask}
        onCloseAutoFocus={(event) => {
          if (!creating.current) return
          creating.current = false
          event.preventDefault()
          run(() => createProject?.(trigger.current))
        }}>
        {list.isPending && <p role="status" className="p-2">Loading projects…</p>}
        {list.isError && <DropdownMenuItem className={MENU_ITEM} onSelect={(event) => {
          event.preventDefault()
          void list.refetch()
        }}>Couldn’t load projects. Try again</DropdownMenuItem>}
        {list.data?.map((item) => (
          <DropdownMenuItem className={MENU_ITEM} key={item.id} asChild textValue={item.name}>
            <Link to="/hosting/$project/production" params={{ project: item.slug }} onClick={() => run()}
              aria-current={item.id === project.id ? 'page' : undefined}>
              <Folder aria-hidden className="size-4 text-brand-main-400" />
              <span className="min-w-0 flex-1 truncate">{item.name}</span>
              {item.id === project.id && <Check aria-hidden size={15} />}
            </Link>
          </DropdownMenuItem>
        ))}
        {createProject && (
          <>
            <DropdownMenuSeparator className="my-1 bg-[var(--es-edge)]" />
            <DropdownMenuItem className={MENU_ITEM} onSelect={() => { creating.current = true }}>
              <Plus aria-hidden size={15} />New project
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function EnvironmentSwitcher({ slug, service }: { slug: string; service?: ProjectService }) {
  const run = useContext(NavigationAction)
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <BarSwitcher aria-label="Switch environment, Production">Production</BarSwitcher>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-64 p-1.5" align="start" sideOffset={6}>
        <DropdownMenuItem className={MENU_ITEM} asChild>
          <Link to="/hosting/$project/production" params={{ project: slug }} onClick={() => run()}
            state={service && mapTarget(service).state} aria-current="page">
            <span className="flex-1">Production</span><Check aria-hidden size={15} />
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem className={MENU_ITEM} disabled>Preview <span className="ml-auto text-xs text-brand-main-400">Coming soon</span></DropdownMenuItem>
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
    switcher: <ProjectSwitcher key={project.id} project={project} app={map.apps[0]} />,
    environmentSwitcher: <EnvironmentSwitcher slug={project.slug} />,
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

// Keep navigation in place without granting a project identity or reusing
// resources from the previous environment while this slug is being verified.
export function pendingProject(slug: string): HostingInfo {
  return {
    ...emptyHosting, name: slug, pendingProject: true,
    switcher: <BarSwitcher disabled aria-label={'Switch project, ' + slug}
      mark={<Folder aria-hidden className="size-4 shrink-0" />}>{slug}</BarSwitcher>,
    environmentSwitcher: <BarSwitcher disabled aria-label="Switch environment, Production">Production</BarSwitcher>,
  }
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
  const { data: caps, isPending } = useProjectCapabilities(!!slug)
  const available = caps?.redesign && caps.enabled
  const production = useQuery({ ...productionQuery(key, available ? slug : ''), refetchInterval: 30_000 })
  const environment = production.isSuccess ? production.data : undefined
  if (slug && (isPending || (available && production.isPending))) return { info: pendingProject(slug) }
  if (environment && available && environment.project.id === hint?.id) {
    const item = environment.components.find((component) => component.kind !== 'sandbox' &&
      (kind === 'database') === isDatabase(component) && componentResource(component) === id)
    if (item) return serviceProject(environment, item, caps, scope, state.hostingColumn)
  }
}

// Keep the creation dialog on the page. A switcher in the phone drawer
// unmounts as soon as its menu item is selected, so focus then returns to
// the button that opens the drawer.
export function usePublishProject(info: HostingInfo, caps?: ProjectCapabilities) {
  const [creating, setCreating] = useState(false)
  const trigger = useRef<HTMLButtonElement | null>(null)
  const opener = useContext(NavigationOpener)
  usePublishHosting({
    ...info,
    createProject: caps?.write ? (button) => {
      trigger.current = button
      setCreating(true)
    } : undefined,
  })
  return creating && caps?.write && <StartPalette caps={caps} onClose={() => {
    setCreating(false)
    ;(trigger.current?.isConnected ? trigger.current : opener?.current)?.focus()
  }} />
}

export function usePublishDetail(info: HostingInfo, detail: DetailProject | undefined, appId?: string) {
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  const project = detail?.info
  const service = detail?.service
  const history = info.releases?.filter((item) => item.id === appId)
  const creation = usePublishProject(project?.project && service ? {
    ...project, active: 'overview', crumb: info.parent ? info.crumb : service.item.name,
    crumbMark: info.crumbMark, parent: info.parent, sites: info.sites,
    start: () => setOpen((value) => !value),
    settings: service.caps.write || service.caps.remove ? () => void navigate({
      to: '/hosting/$project/production', params: { project: service.environment.project.slug },
      state: { hostingSettings: project.project },
    }) : undefined,
    environmentSwitcher: <EnvironmentSwitcher slug={service.environment.project.slug} service={service} />,
    releases: history?.length ? [...history, ...(project.releases ?? []).filter((item) => item.id !== appId)]
      : project.releases,
  } : project ?? info, service?.caps)
  return creation || (open && service && <StartPalette caps={service.caps} environment={service.environment} onClose={() => setOpen(false)} />)
}
