import { useMemo, useRef, useState } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Ellipsis, FolderMinus, Pencil, Plus, Trash2, TriangleAlert } from 'lucide-react'
import { ui } from '@everstack/ui'
import { useHostingKey, usePublishHosting } from '@/components/layout/shell/hosting-scope'
import { replayMask } from '@/lib/replay-privacy'
import { productAccess, type ProjectCapabilities } from '@/server/hosting-policy'
import { ProjectError, type Environment } from '@/server/hosting-projects'
import { BrandMark } from './brand-mark'
import { DetailMessage } from './detail-parts'
import type { ProductionSearch } from './hosting-search'
import { HostingSkeleton } from './hosting-skeleton'
import { ProjectSummary } from './hosting-summary'
import { domainsFor } from './map-facts'
import { EditProject, type Edit } from './project-forms'
import { BuildBanner, BuildDock, useProjectBuild } from './project-build'
import { ProjectStacks } from './project-stacks'
import { ProductionActivity } from './push-activity'
import { useStartPalette } from './start-palette'
import { projectMap } from './project-model'
import { pendingProject, projectInfo, serviceProject, usePublishProject } from './project-navigation'
import { ProjectSandbox } from './project-sandbox'
import { ProjectBucket } from './project-bucket'
import { ProjectSite } from './project-site'
import { OverviewUsage } from './usage-summary'
import { productionQuery, useMachineMarks, useProjectCapabilities, useProjectRelease } from './use-projects'

import './hosting-page.css'

const { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger, DropdownMenuItem } = ui

function ProjectActions({ caps, environment, open, onOpenChange }: {
  caps: ProjectCapabilities; environment: Environment; open: boolean; onOpenChange: (open: boolean) => void
}) {
  const [edit, setEdit] = useState<Edit>()
  const settings = useRef<HTMLButtonElement>(null)
  // Buckets and websites have their own removal flows in their Settings.
  const canRemove = caps.place && environment.components.some((item) => item.kind !== 'bucket' && item.kind !== 'site')
  return (
    <>
      {(caps.write || caps.remove) && (
        <DropdownMenu modal={false} open={open} onOpenChange={onOpenChange}>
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
      {edit && (edit === 'Delete project' ? caps.remove : edit === 'Remove resource' ? canRemove : caps.write) &&
        <EditProject environment={environment} action={edit} trigger={settings} onClose={() => setEdit(undefined)} />}
    </>
  )
}

function ProjectOverview({ environment, caps }: { environment: Environment; caps: ProjectCapabilities }) {
  const key = useHostingKey()
  const marks = useMachineMarks(!environment.truncated && environment.components.some((item) =>
    item.placement === 'placed' && !!item.sandbox_id && (item.kind !== 'app' || !item.app?.serving_release)))
  const model = useMemo(() => projectMap(environment, marks), [environment, marks])
  const requested = useRouterState({ select: ({ location }) => location.state.hostingSettings })
  const [settings, setSettings] = useState(requested?.id === environment.project.id && requested.scope === JSON.stringify(key))
  const palette = useStartPalette(caps, environment)
  const build = useProjectBuild(environment)
  const { map, primary, missing, outside, sites } = model
  const lostSites = sites.filter((item) => item.placement === 'missing')
  const { project, truncated } = environment
  const hint = { id: project.id, slug: project.slug, scope: JSON.stringify(key) }
  const domains = domainsFor(map.apps)
  const source = useProjectRelease(primary)?.source ?? build?.source
  const github = source?.repo && source.ref ? source.repo + ', ' + source.ref : undefined
  const count = environment.components.length
  const services = count ? count + (count === 1 ? ' service' : ' services') : 'No services yet'
  const caption = github ?? domains.host ?? (!truncated && !missing.length ? services : undefined)
  const creation = usePublishProject({
    ...projectInfo(environment, model, caps, JSON.stringify(key)),
    start: palette.toggle,
    settings: caps.write || caps.remove ? () => setSettings(true) : undefined,
  }, caps)
  return (
    <div className="hosting-page project-overview" {...replayMask}>
      <header className="project-heading">
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-lg leading-6 font-semibold tracking-[-0.012em] text-brand-main-50">{project.name}</h1>
          {caption && (
            <div className="mt-px flex min-w-0 items-center gap-1.5 text-[12px] leading-[17px] text-[var(--hosting-meta)]">
              {github && <BrandMark name="github" size={13} />}
              <span className="truncate">{caption}</span>
            </div>
          )}
        </div>
        {caps.feature?.('usage') === true && <OverviewUsage project={project} />}
        <ProjectActions environment={environment} caps={caps} open={settings} onOpenChange={setSettings} />
        {caps.place && <button type="button" className="hosting-control" onClick={palette.toggle}>
          <Plus size={15} aria-hidden />Add<span className="hosting-keys" aria-hidden><kbd>⌘</kbd><kbd>K</kbd></span>
        </button>}
      </header>
      {build && <BuildBanner build={build} />}
      <div className="project-content">
        {(truncated || !!missing.length || !!outside.length || !!lostSites.length) && (
          <div role="alert" className="mb-5 flex items-start gap-3 rounded-lg border border-[var(--es-edge)] px-3.5 py-3">
            <TriangleAlert aria-hidden size={16} className="mt-0.5 shrink-0 text-warning" />
            <ul className="grid min-w-0 gap-1.5 break-words text-brand-main-200">
              {truncated && <li>Only part of Production is shown. Counts and connections may be incomplete.</li>}
              {missing.map((item) => (
                <li key={item.id}>{item.name} · {item.placement === 'machine_replaced' ? 'Machine replaced' :
                  item.kind === 'postgres' || item.kind === 'redis' ? 'Database missing' : 'Machine missing'}.
                  {caps.place && ' Remove the old entry in Project settings.'}</li>
              ))}
              {lostSites.map((item) => (
                <li key={item.id}>{item.name} · Website missing.{caps.place && ' Remove the old entry in its Settings.'}</li>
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
        <ProjectSummary environment={environment} domains={domains} project={hint} />
        <ProjectStacks model={model} project={project} truncated={truncated}
          start={caps.place ? palette.open : undefined} emptyOpen={!environment.components.length && !!palette.dialog} build={build} />
        {!caps.place && !environment.components.length && <p className="start-meta">An owner or admin can add the first resource.</p>}
        {environment.activity?.some((event) => event.action.startsWith('push_')) &&
          <ProductionActivity events={environment.activity} project={hint} components={environment.components} />}
      </div>
      {build && <BuildDock key={build.id} build={build} />}
      {creation || palette.dialog}
    </div>
  )
}

function ProjectLoading({ slug }: { slug: string }) {
  usePublishHosting(pendingProject(slug))
  return <div className="hosting-page"><HostingSkeleton /></div>
}

export function ProductionPage({ slug, search }: { slug: string; search?: ProductionSearch }) {
  const key = useHostingKey()
  const caps = useProjectCapabilities()
  const available = caps.data?.redesign && caps.data.enabled
  const access = productAccess(caps.data)
  const result = useQuery({
    ...productionQuery(key, available ? slug : '', access),
    refetchInterval: ({ state }) => state.data?.components.some(({ app, database_status }) =>
      app?.pending_release || (app?.serving_release && app.healthy === undefined) || database_status === 'provisioning')
      ? 2500 : 30_000,
  })
  if (caps.isLoadingError) return <DetailMessage title="Couldn’t check project access" retry={caps.refetch} />
  if (caps.data && !available) return <DetailMessage title="Projects are off for this instance" />
  if (result.isError) {
    const missing = result.error instanceof ProjectError && result.error.reason === 'missing'
    return <DetailMessage title={missing ? 'Project not found' : 'Couldn’t load Production'} retry={missing ? undefined : result.refetch} />
  }
  if (!caps.data || !result.isSuccess) return <ProjectLoading slug={slug} />
  if (search?.service && (access.buckets || access.sites)) {
    const item = result.data.components.find((component) => component.id === search.service)
    const scope = JSON.stringify(key)
    if (item?.kind === 'site' && access.sites) {
      return <ProjectSite key={[scope, result.data.project.id, result.data.id, item.id, item.placement_id, access.mode].join('/')}
        project={serviceProject(result.data, item, caps.data, scope)} item={item} settings={search.tab === 'settings'} />
    }
    // One title whatever the reader's grants, so it never hints at a kind.
    if (!access.buckets || item?.kind !== 'bucket' || item.placement !== 'placed') {
      return <DetailMessage title="Service not found in Production">
        <Link className="hd-link" to="/hosting/$project/production" params={{ project: slug }}>Back to project map</Link>
      </DetailMessage>
    }
    return <ProjectBucket key={[result.data.project.id, result.data.id, item.id, item.bucket_id, item.placement_id, access.mode].join('/')}
      project={serviceProject(result.data, item, caps.data, JSON.stringify(key))} item={item} settings={search.tab === 'settings'} />
  }
  if (search?.sandbox) {
    const box = result.data.components.find((item) =>
      item.kind === 'sandbox' && item.placement === 'placed' && item.sandbox_id === search.sandbox)
    if (!box) return <DetailMessage title="Sandbox not found in Production">
      <Link className="hd-link" to="/hosting/$project/production" params={{ project: slug }}>Back to Overview</Link>
    </DetailMessage>
    return <ProjectSandbox key={box.id} id={search.sandbox} tab={search.tab}
      project={serviceProject(result.data, box, caps.data, JSON.stringify(key))} />
  }
  return <ProjectOverview key={result.data.project.id} environment={result.data} caps={caps.data} />
}
