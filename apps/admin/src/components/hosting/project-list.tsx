import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useQueries, useQuery } from '@tanstack/react-query'
import { Box, ChevronRight, Cog, Folder, Globe, Plus } from 'lucide-react'
import { DatabaseLogo, databaseStatusText } from '@/components/deployments/sandbox/deployments/database-controls'
import { commitTitle } from '@/components/deployments/sandbox/deployments/release-model'
import { timeAgo } from '@/components/deployments/sandbox/sandbox-model'
import { useHostingKey, usePublishHosting } from '@/components/layout/shell/hosting-scope'
import { replayMask } from '@/lib/replay-privacy'
import type { ProjectCapabilities } from '@/server/hosting-policy'
import type { Environment, Project, Resource } from '@/server/hosting-projects'
import { sandboxRelease } from '@/server/sandbox-app'
import { AppCover, AppMark } from './app-card'
import { Retry, StateDot } from './detail-parts'
import { InventoryPages } from './hosting-header'
import { AppSkeleton } from './hosting-skeleton'
import { mainApp } from './map-facts'
import type { AppNode } from './map-model'
import { PlaceResources } from './place-resources'
import { isDatabase, kinds, projectMap, type MachineMarks } from './project-model'
import { emptyHosting } from './project-navigation'
import { excerpt } from './release-summary'
import { ResourceLink } from './resource-link'
import { productionQuery, useMachineMarks, useProjects, useUnplaced } from './use-projects'

export function ResourceMark({ kind, className }: { kind: Resource['kind']; className: string }) {
  if (kind === 'postgres' || kind === 'redis') return <DatabaseLogo kind={kind} className={className} />
  const Icon = kind === 'worker' ? Cog : kind === 'sandbox' ? Box : Globe
  return <Icon aria-hidden className={className} />
}

function projectCover(environment?: Environment, marks?: MachineMarks) {
  if (!environment) return {}
  const { map, missing, sandboxes, outside } = projectMap(environment, marks)
  const app = mainApp(map.apps) ?? map.apps.find((item) => item.status === 'Live') ?? map.apps.at(0)
  const database = map.databases.at(0)
  const status = missing.length || outside.length || map.apps.some((item) => item.attention) ||
    map.databases.some((db) => db.status === 'error' || db.status === 'storage_error') ? 'Needs attention'
      : environment.truncated ? 'Partial list' : app?.status ?? (database ? databaseStatusText[database.status]
        : sandboxes.length ? 'Placed' : 'Empty')
  return { map, app, database, status, sandboxes }
}

type Cover = ReturnType<typeof projectCover>

function CoverMark({ cover, className }: { cover: Cover; className: string }) {
  if (cover.app) return <AppMark app={cover.app} className={className} />
  if (cover.database) return <DatabaseLogo kind={cover.database.kind} className={className} />
  const Icon = cover.sandboxes?.length ? Box : Folder
  return <Icon className={className} aria-hidden />
}

function ReleaseCaption({ app }: { app: AppNode }) {
  const key = useHostingKey()
  const id = app.releaseId
  const caption = useQuery({
    queryKey: ['hosting-caption', ...key, app.id, id], enabled: !!id, gcTime: 0, retry: false,
    queryFn: async ({ signal }) => {
      const release = id && await sandboxRelease(app.id, id, signal)
      return release && release.id === id
        ? { title: excerpt(commitTitle(release)), when: release.created_at } : null
    },
  })
  return (
    <>
      <span className="min-w-0 flex-1 truncate">{caption.data?.title || app.name}</span>
      {caption.data?.when && <span className="shrink-0">{timeAgo(caption.data.when)}</span>}
    </>
  )
}

function ProjectCard({ project, cover, failed }: { project: Project; cover: Cover; failed: boolean }) {
  const { app, map, database, sandboxes } = cover
  const status = failed ? 'Unavailable' : cover.status
  const detail = app?.worker ? 'Runs in the background' : app?.host || app?.domain ||
    (database ? kinds[database.kind] : 'Production')
  const others = map?.apps.filter((item) => item !== app) ?? []
  const services = [...new Set(map?.databases.slice(app ? 0 : 1).map((item) => item.kind))]
  const logos = [
    ...others.map((item) => <AppMark key={'app/' + item.id} app={item} className="size-[17px]" />),
    ...services.map((kind) => <DatabaseLogo key={kind} kind={kind} className="size-[17px]" />),
  ]
  return (
    <Link className="hosting-card" to="/hosting/$project/production" params={{ project: project.slug }}>
      <div className="hosting-cover relative aspect-[1.7]">
        {app ? <AppCover app={app} /> : (
          <div className="grid h-full place-content-center justify-items-center gap-2 text-brand-main-300">
            <CoverMark cover={cover} className="size-8" />
            {failed ? 'Couldn’t load this project' : database?.name || sandboxes?.[0]?.name || 'No resources'}
          </div>
        )}
      </div>
      <div className="flex items-center gap-[11px] px-3.5 py-3">
        <CoverMark cover={cover} className="size-6 shrink-0" />
        <div className="grid min-w-0 flex-1">
          <span className="truncate text-sm leading-[19px] font-medium text-brand-main-50">{project.name}</span>
          <span className="truncate text-xs leading-[17px] text-[var(--hosting-meta)]">{detail}</span>
        </div>
        <span className="flex items-center gap-[7px]">
          {logos.slice(0, 4)}
          {logos.length > 4 && <span>+{logos.length - 4}</span>}
        </span>
      </div>
      <div className="flex items-center gap-3 border-t border-[var(--es-edge)] px-3.5 py-[9px] text-xs leading-[17px] text-[var(--hosting-meta)]">
        {app ? <ReleaseCaption app={app} /> : <span className="flex-1">Production</span>}
        {status && <StateDot label={status} positive={status === 'Live' || status === 'Ready'} negative={status === 'Needs attention'} />}
      </div>
    </Link>
  )
}

function Unplaced({ empty, suggest }: { empty: boolean; suggest?: (trigger: HTMLButtonElement, repository: string) => void }) {
  const query = useUnplaced()
  if (query.isError) return <Retry onRetry={query.refetch}>Couldn’t load resources outside projects.</Retry>
  const data = query.data
  return (
    <details className="project-unplaced" open={empty || undefined}>
      <summary className="flex cursor-pointer items-center gap-2 py-2 text-sm font-medium text-brand-main-50">
        <ChevronRight aria-hidden size={15} />Not in a project
        <span className="text-xs font-normal text-brand-main-400">{data?.resources.length}</span>
      </summary>
      {data ? (
        <>
          {!data.resources.length && <p className="py-3 text-brand-main-300">No resources outside projects.</p>}
          {suggest && data.suggestions.map(({ repository, sandbox_ids }) => (
            <div key={repository} className="flex items-center gap-3 border-t border-[var(--es-edge)] px-3.5 py-2">
              <span className="min-w-0 flex-1 truncate">{repository} · {sandbox_ids.length} {sandbox_ids.length === 1 ? 'app' : 'apps'}</span>
              <button type="button" className="hosting-control" onClick={(event) => suggest(event.currentTarget, repository)}>New project</button>
            </div>
          ))}
          {data.resources.map((item) => (
            <ResourceLink key={item.kind + '/' + item.id}
              resource={{ id: item.id, kind: isDatabase(item) ? 'database' : item.kind === 'sandbox' ? 'sandbox' : 'app' }}
              className="flex items-center gap-3 border-t border-[var(--es-edge)] px-3.5 py-2.5 hover:bg-[var(--es-hover)]">
              <ResourceMark kind={item.kind} className="size-[18px]" />
              <span className="min-w-0 flex-1 truncate">{item.name}</span>
              <span className="text-xs text-brand-main-300">{kinds[item.kind]} · {item.status}</span>
              <ChevronRight size={14} aria-hidden />
            </ResourceLink>
          ))}
        </>
      ) : <p role="status">Loading resources…</p>}
    </details>
  )
}

const pageSize = 9

export function ProjectList({ caps, page, onPage }: {
  caps: ProjectCapabilities; page: number; onPage: (page: number) => void
}) {
  const [create, setCreate] = useState<{ repository?: string }>()
  const trigger = useRef<HTMLButtonElement>(null)
  const open = (button: HTMLButtonElement, repository?: string) => {
    trigger.current = button
    setCreate({ repository })
  }
  const list = useProjects()
  const key = useHostingKey()
  const projects = list.data ?? []
  const last = Math.max(0, Math.ceil(projects.length / pageSize) - 1)
  useEffect(() => { if (list.isSuccess && page > last) onPage(last) }, [list.isSuccess, last, page, onPage])
  // The project index returns names only. Limit environment and cover reads to one page.
  const visible = projects.slice(page * pageSize, (page + 1) * pageSize)
  const results = useQueries({ queries: visible.map((item) => productionQuery(key, item.slug)) })
  const marks = useMachineMarks(visible.length > 0)
  const covers = new Map(visible.map((item, i) => [item.id, projectCover(results[i].data, marks)]))
  usePublishHosting({
    ...emptyHosting,
    projects: projects.map(({ id, name, slug }) => ({
      id, name, slug, mark: <CoverMark cover={covers.get(id) ?? {}} className="size-5" />,
    })),
  })
  return (
    <div className="hosting-page" {...replayMask}>
      <header className="hosting-heading projects-heading min-h-[34px]">
        <h1 className="flex-1 text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">Projects</h1>
        {caps.write && <button type="button" className="hosting-control" onClick={(event) => open(event.currentTarget)}>
          <Plus aria-hidden size={15} />New project
        </button>}
      </header>
      <InventoryPages label="Projects" page={page} next={page < last} onPage={onPage} />
      {list.isError ? <Retry onRetry={list.refetch}>Couldn’t load projects.</Retry> : (
        <div className="project-grid">
          {list.isPending && [1, 2, 3].map((n) => <AppSkeleton key={n} />)}
          {visible.map((item, i) => results[i].isPending ? <AppSkeleton key={item.id} name={item.name} />
            : <ProjectCard key={item.id} project={item} cover={covers.get(item.id)!} failed={results[i].isError} />)}
        </div>
      )}
      {list.isSuccess && !projects.length && <p className="text-brand-main-300">No projects yet.</p>}
      <Unplaced empty={list.isSuccess && !projects.length} suggest={caps.place ? open : undefined} />
      {create && caps.write && <PlaceResources canPlace={caps.place} trigger={trigger} repository={create.repository}
        onClose={() => setCreate(undefined)} />}
    </div>
  )
}
