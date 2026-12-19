import { useEffect, useRef, useState } from 'react'
import { Link, useRouterState } from '@tanstack/react-router'
import { useQueries, useQueryClient } from '@tanstack/react-query'
import { Check, ChevronDown, Folder, LayoutGrid, List, Plus, Search, Star } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { phaseIsRunning } from '@/components/deployments/sandbox/lifecycle'
import { useHostingKey, usePublishHosting } from '@/components/layout/shell/hosting-scope'
import { useDeploymentsPages } from '@/lib/hosting-redesign'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { productAccess, type ProjectCapabilities } from '@/server/hosting-policy'
import type { Environment, Project } from '@/server/hosting-projects'
import type { UsageHome } from '@/server/hosting-usage'
import { AppMark } from './app-card'
import { Retry } from './detail-parts'
import { InventoryPages } from './hosting-header'
import { AppSkeleton } from './hosting-skeleton'
import { projectMap, siteStatus, type ProjectMap } from './project-model'
import { siteTarget } from './hosting-search'
import { emptyHosting } from './project-navigation'
import { Unplaced } from './project-unplaced'
import { excerpt, releaseAge } from './release-summary'
import { ResourceMark } from './resource-cards'
import { MiniStacks } from './project-stacks'
import { githubLink, starts, TemplateMark, type Start } from './start-options'
import { useStartPalette } from './start-palette'
import { HomeUsageLink, HomeUsageNote, UsageAllowances } from './usage-summary'
import { useHomeUsage } from './use-usage'
import { productionQuery, useMachineMarks, useProjectRelease, useProjects } from './use-projects'
import './project-home.css'
import { notifyPlaces, PINS_MAX, setProjectPin, setServerProjectPin, useProjectStars } from '@/components/deployments-live/places'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'

const { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } = ui
const pageSize = 9

function FirstProject({ start, caps }: { start: Start; caps: ProjectCapabilities }) {
  const { write, place } = caps
  const [link, setLink] = useState('')
  const [problem, setProblem] = useState(false)
  const options = starts(false, caps)
  return (
    <section className="project-first">
      <div>
        <h2 className="text-base font-medium text-brand-main-50">Put your first app online</h2>
        <p className="mt-0.5 text-brand-main-200">{write
          ? 'Start with a GitHub repository or a database. You can add more services to the project later.'
          : 'Ask an owner or admin to create your first project.'}</p>
      </div>
      <form className="flex max-w-[640px] gap-2 max-[860px]:flex-col" onSubmit={(event) => {
        event.preventDefault()
        const repo = githubLink(link)
        if (repo && place) start({ kind: 'configure', repo: { fullName: repo } })
        else setProblem(true)
      }}>
        <input className="project-field" aria-label="GitHub repository link" value={link} autoComplete="off"
          placeholder="Paste a GitHub repo link, like github.com/acme/help-center" disabled={!place}
          onChange={(event) => { setLink(event.target.value); setProblem(false) }} />
        <button className="hosting-control" disabled={!place}>Continue</button>
      </form>
      {problem && <p role="alert" className="text-danger">Enter a GitHub repository URL without a branch or credentials.</p>}
      <div className="grid grid-cols-3 gap-2.5 max-[860px]:grid-cols-1">
        {[...options.slice(0, 5), options[options.length - 1]].map(({ title, detail, icon, page, disabled }) => (
          <button type="button" className="first-choice" key={title} disabled={!page || !!disabled}
            onClick={() => { if (page && write) start(page) }}>
            <span aria-hidden>{title === 'Template' ? <TemplateMark /> : title === 'Database' ? <>
              <DatabaseLogo kind="postgres" className="size-[18px]" />
              <DatabaseLogo kind="redis" className="size-[18px]" />
            </> : icon}</span>
            <span className="truncate text-sm font-medium text-brand-main-50">{title.replace(' import', '')}</span>
            <span className="start-meta truncate">{!page ? 'Coming soon' : disabled && page.kind !== 'empty' ? disabled : detail}</span>
          </button>
        ))}
      </div>
      <div className="flex flex-wrap gap-x-5 gap-y-1.5">
        {['Every project starts with Production', 'You can move existing resources into a project'].map((text) => (
          <span key={text} className="start-meta inline-flex items-center gap-1.5">
            <Check aria-hidden size={14} className="text-[var(--hosting-live)]" />{text}
          </span>
        ))}
      </div>
    </section>
  )
}

function CoverMark({ model, size }: { model?: ProjectMap; size: string }) {
  if (!model) return <Folder className={size} aria-hidden />
  const { primary, map, sandboxes } = model
  const app = primary ?? map.apps[0]
  if (app) return <AppMark app={app} className={size} />
  if (model.sites.length) return <ResourceMark kind="site" className={size} />
  if (map.databases.length) return <ResourceMark kind={map.databases[0].kind} className={size} />
  if (model.buckets.length) return <ResourceMark kind="bucket" className={size} />
  if (sandboxes.length) return <ResourceMark kind="sandbox" mark={sandboxes[0].mark} className={size} />
  return <Folder className={size} aria-hidden />
}

function Status({ model, environment }: { model?: ProjectMap; environment?: Environment }) {
  if (!model || !environment) return <span className="start-meta">Unavailable</span>
  const { map, missing, sandboxes, buckets, sites } = model
  const total = environment.components.length
  const published = sites.filter((item) => siteStatus(item.product) === 'Published').length
  const running = map.apps.filter((app) => app.status === 'Live').length +
    published +
    buckets.filter((bucket) => bucket.state === 'ready').length +
    map.databases.filter((db) => db.status === 'ready').length +
    sandboxes.filter(({ mark }) => mark?.phase && phaseIsRunning(mark.phase)).length
  const sleeping = sandboxes.filter(({ mark }) => mark?.phase === 'sleeping').length
  const incomplete = sandboxes.some(({ mark }) => !mark?.phase) || environment.truncated
  const alert = missing.length || sites.some((item) => item.placement === 'missing') || map.apps.some((app) => app.attention) ||
    map.databases.some(({ status }) => ['error', 'storage_error'].includes(status))
  const words = !total ? 'No services' : alert ? 'Needs attention' : incomplete ? total + (total === 1 ? ' service' : ' services')
    : buckets.length === total && !running ? 'File storage closing'
    : sites.length === total ? total === 1 ? siteStatus(sites[0].product) : published + ' of ' + total + ' published'
    : running + ' of ' + total + (buckets.length || sites.length ? ' ready' : ' running') + (sleeping ? ', ' + sleeping + ' sleeping' : '')
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-[12px] leading-[17px] text-brand-main-200">
      <i className="project-dot" data-tone={!total ? 'empty' : alert ? 'error' : incomplete || running < total ? 'waiting' : 'live'} />
      <span className="truncate">{total ? 'Production · ' : ''}{words}</span>
    </span>
  )
}

type Entry = { project: Project; model?: ProjectMap; environment?: Environment; pending: boolean }
const verbs = new Map([
  ['resource_added', 'added'], ['resource_removed', 'removed'], ['release_served', 'shipped'],
  ['database_linked', 'linked a database to'], ['database_unlinked', 'unlinked a database from'],
  ['variable_changed', 'changed a variable on'],
])

function LastChange({ entry }: { entry: Entry }) {
  const activity = entry.environment?.activity?.[0]
  const release = useProjectRelease(activity ? undefined : entry.model?.primary ?? entry.model?.map.apps[0])
  const when = activity?.occurred_at ?? release?.when
  const title = activity ? [excerpt(activity.actor_name), verbs.get(activity.action) ?? 'updated',
    excerpt(activity.component_name)].filter(Boolean).join(' ') : release?.title
  return <><span className="min-w-0 flex-1 truncate">{title || 'No recent activity'}</span>
    {when && <span className="shrink-0">{releaseAge(when)}</span>}</>
}

function ProjectRows({ entries, favourite, toggle, grid, usage }: {
  entries: Entry[]; favourite: Set<string>; toggle: (project: Entry['project']) => void; grid: boolean
  usage?: UsageHome
}) {
  const pages = useDeploymentsPages()
  const rows = entries.map((entry) => {
    const { project, model, environment, pending } = entry
    const { id, slug, name } = project
    const status = <Status environment={environment} model={model} />
    const month = usage && environment && <HomeUsageLink data={usage} project={project} />
    const app = model?.primary ?? model?.map.apps[0]
    const star = <button type="button" {...replayBlock} aria-label={'Favourite ' + name} className="project-star" aria-pressed={favourite.has(id)}
      onClick={() => toggle(project)}><Star size={15} aria-hidden /></button>
    // The scoped project page where deployments_pages is on; master's page elsewhere.
    const link = pages
      ? <Link to="/deployments/projects/$project/$env" params={{ project: slug, env: 'production' }} className="project-title">{name}</Link>
      : <Link to="/hosting/$project/production" params={{ project: slug }} className="project-title">{name}</Link>
    if (!grid) return (
      <tr key={id}>
        <td>{star}</td>
        <td><div className="flex items-center gap-2.5">
          <CoverMark model={model} size="size-[18px] shrink-0" />
          <div className="grid min-w-0">{link}
            <span className="start-meta truncate">{pending ? 'Loading…' : !model ? 'Unavailable' :
              app?.worker ? 'Runs in the background' : app?.domain || app?.host || model.sites[0]?.name || model.map.databases[0]?.name ||
                model.buckets[0]?.name || model.sandboxes[0]?.name || 'Empty'}</span>
          </div>
        </div></td>
        {usage && <td>{month}</td>}
        <td>{pending ? 'Loading…' : status}</td>
        <td><div className="flex items-center gap-1">
          {environment?.components.length ? environment.components.slice(0, 7).map((item) => {
            if (item.kind === 'site') return <Link {...siteTarget(slug, item.id)} key={item.id}
              className="relative z-[1] grid shrink-0" {...replayBlock} title={item.name} aria-label={'Open ' + item.name}>
              <ResourceMark kind="site" className="size-4" />
            </Link>
            const service = model?.map.apps.find((row) => row.id === item.sandbox_id)
            const mark = model?.sandboxes.find((row) => row.id === item.sandbox_id)?.mark
            return <span key={item.id} {...replayBlock} title={item.name} className="grid shrink-0">
              {service ? <AppMark app={service} className="size-4" /> : <ResourceMark kind={item.kind} className="size-4" mark={mark} />}
            </span>
          }) : 'None'}
          {environment && environment.components.length > 7 && '+' + (environment.components.length - 7)}
        </div></td>
        <td><div className="flex items-center gap-2"><LastChange entry={entry} /></div></td>
      </tr>
    )
    if (pending) return <AppSkeleton key={id} name={name} />
    return (
      <article className="hosting-card project-card" key={id}>
        <div className="hosting-cover relative aspect-[1.7]">
          {model ? <MiniStacks model={model} project={project} /> :
            <div className="grid h-full place-content-center">Couldn’t load this project</div>}
        </div>
        <div className="flex items-center gap-[11px] px-3.5 py-3">
          <CoverMark model={model} size="size-[22px] shrink-0" />
          <div className="grid min-w-0 flex-1 gap-0.5">{link}{status}</div>
          {month}
          {star}
        </div>
        <div className="start-meta flex gap-3 border-t border-[var(--es-edge)] px-3.5 py-[9px]"><LastChange entry={entry} /></div>
      </article>
    )
  })
  return grid ? <div className="project-grid">{rows}</div> : (
    <table className="project-table" data-usage={usage ? '' : undefined}>
      <thead><tr><th aria-label="Favourite" /><th>Name</th>{usage && <th>This month</th>}<th>Status</th><th>Services</th>
        <th>Last change</th></tr></thead>
      <tbody>{rows}</tbody>
    </table>
  )
}

function readStars(storage: string) {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(storage) || '[]')
    if (Array.isArray(ids)) return new Set<string>(ids.filter((id) => typeof id === 'string'))
  } catch { /* Browsers can disable site storage. */ }
  return new Set<string>()
}

function useFavourites() {
  const key = useHostingKey()
  const storage = 'hosting-favourites:' + JSON.stringify(key)
  // HostingScope remounts its children on gateway, organization or user change.
  const [favourite, set] = useState(() => readStars(storage))
  // With server Pinned, a star is a server pin of the project.
  const identity = useHostingIdentity()
  const client = useQueryClient()
  const stars = useProjectStars()
  // Switched off while this page is open: stars changed meanwhile are in
  // this browser's copy, not in the state from when the page opened.
  const onServer = !!stars
  const was = useRef(onServer)
  useEffect(() => {
    if (was.current && !onServer) set(readStars(storage))
    was.current = onServer
  }, [onServer, storage])
  if (stars && identity?.[2]) {
    return {
      favourite: stars,
      toggle(project: { id: string; slug: string; name: string }) {
        setServerProjectPin(client, identity, project, !stars.has(project.id)).then(
          (answer) => {
            if (answer === 'full') toast.error(`Pinned is full (${PINS_MAX})`)
            else if (answer !== 'ok') toast.error('Couldn’t save the star. Try again.')
          },
          () => toast.error('Couldn’t save the star. Try again.'),
        )
      },
    }
  }
  function toggle(project: { id: string; slug: string; name: string }) {
    const next = new Set(favourite)
    const pinned = !next.delete(project.id)
    if (pinned) next.add(project.id)
    set(next)
    try { localStorage.setItem(storage, JSON.stringify([...next])) } catch { /* Keep the session selection. */ }
    // A starred project is Pinned in the sidebar, under its name.
    if (key[2]) setProjectPin(key, project, pinned)
    notifyPlaces()
  }
  return { favourite, toggle }
}

export function ProjectList({ caps, page, onPage }: {
  caps: ProjectCapabilities; page: number; onPage: (page: number) => void
}) {
  const list = useProjects()
  const usage = useHomeUsage(list.isSuccess && caps.feature?.('usage') === true)
  const showUnplaced = useRouterState({ select: (state) => state.location.hash === 'unplaced' })
  const key = useHostingKey()
  const [grid, setGrid] = useState(true)
  const [term, setTerm] = useState('')
  const [sort, setSort] = useState('Recent activity')
  const { favourite, toggle } = useFavourites()
  const projects = list.isSuccess ? list.data : []
  const palette = useStartPalette(caps)
  const matching = projects.filter((item) => item.name.toLowerCase().includes(term.trim().toLowerCase()))
  // Activity is only returned with an environment. Keep reads bounded to one
  // page, and don't claim to sort a larger inventory by unavailable timestamps.
  const last = Math.max(0, Math.ceil(matching.length / pageSize) - 1)
  const sorts = [...(!last ? ['Recent activity'] : []), 'Name', 'Favourites first']
  const selected = sorts.includes(sort) ? sort : 'Favourites first'
  if (selected === 'Name') matching.sort((a, b) => a.name.localeCompare(b.name))
  if (selected === 'Favourites first') matching.sort((a, b) => Number(favourite.has(b.id)) - Number(favourite.has(a.id)))
  useEffect(() => { if (list.isSuccess && page > last) onPage(last) }, [list.isSuccess, last, page, onPage])
  const visible = matching.slice(page * pageSize, (page + 1) * pageSize)
  const access = productAccess(caps)
  const results = useQueries({ queries: visible.map((item) => productionQuery(key, item.slug, access)) })
  const marks = useMachineMarks(true)
  const entries = visible.map((project, i): Entry => {
    const result = results[i]
    const environment = result.isSuccess && result.data.project.id === project.id ? result.data : undefined
    return { project, environment, model: environment && projectMap(environment, marks), pending: result.isPending }
  })
  const time = (entry: Entry) => Date.parse(entry.environment?.activity?.[0]?.occurred_at ?? '') || 0
  if (selected === 'Recent activity') entries.sort((a, b) => time(b) - time(a))
  usePublishHosting({
    ...emptyHosting, start: palette.toggle,
    projects: projects.map(({ id, name, slug }) => ({ id, name, slug })),
  })
  return (
    <>
      <div className="hosting-page project-home" {...replayMask}>
        <header className="hosting-heading projects-heading min-h-[34px]">
          <h1 className="flex-1 text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">Projects</h1>
          {!!projects.length && <label className="project-search">
            <Search size={14} aria-hidden />
            <input className="project-field" aria-label="Search projects" placeholder="Search projects"
              value={term} onChange={(event) => { setTerm(event.target.value); if (page) onPage(0) }} />
          </label>}
          {caps.write && <button type="button" className="hosting-control" onClick={palette.toggle}>
            <Plus aria-hidden size={15} />New project
          </button>}
        </header>
        {list.isError ? <Retry onRetry={list.refetch}>Couldn’t load projects.</Retry>
          : list.isPending ? <div className="project-grid">{[1, 2, 3].map((n) => <AppSkeleton key={n} />)}</div>
          : !projects.length ? <><FirstProject start={palette.open} caps={caps} /><UsageAllowances data={usage?.data} expanded /></> : (
            <>
              <div className="project-toolbar">
                <span className="flex items-center gap-1"><LayoutGrid size={14} aria-hidden />{matching.length} {matching.length === 1 ? 'project' : 'projects'}</span>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <button type="button" className="start-quiet">Sort: {selected}<ChevronDown size={14} aria-hidden /></button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start" className="project-menu">{sorts.map((name) => (
                    <DropdownMenuItem key={name} onSelect={() => { setSort(name); if (page) onPage(0) }}>
                      <span className="flex-1">{name}</span>{name === selected && <Check size={14} aria-hidden />}
                    </DropdownMenuItem>
                  ))}</DropdownMenuContent>
                </DropdownMenu>
                <div className="project-view" role="group" aria-label="View">
                  <button type="button" aria-label="Grid" aria-pressed={grid} onClick={() => setGrid(true)}><LayoutGrid size={14} /></button>
                  <button type="button" aria-label="List" aria-pressed={!grid} onClick={() => setGrid(false)}><List size={14} /></button>
                </div>
              </div>
              <HomeUsageNote usage={usage} />
              <InventoryPages label="Projects" page={page} next={page < last} onPage={onPage} />
              {matching.length ? <ProjectRows entries={entries} grid={grid} favourite={favourite} toggle={toggle} usage={usage?.data} />
                : <p role="status" className="py-6 text-brand-main-300">No matching projects.</p>}
            </>
          )}
        <Unplaced start={caps.place ? palette.open : undefined} move={projects.length > 0} marks={marks} products={access}
          scrollTo={showUnplaced && !list.isPending} />
      </div>
      {palette.dialog}
    </>
  )
}
