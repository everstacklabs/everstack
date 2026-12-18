import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ArrowUpRight, Folder } from 'lucide-react'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { hostingTarget } from '@/components/layout/shell/hosting-targets'
import type { ProductAccess } from '@/server/hosting-policy'
import { listProjectServices, type Project, type Resource } from '@/server/hosting-projects'
import { Retry } from './detail-parts'
import { bucketTarget, nativeSite, siteTarget } from './hosting-search'
import { isDatabase, kinds } from './project-model'
import { archived } from './project-unplaced'
import { ResourceMark } from './resource-cards'
import { StartChoice } from './start-choice'
import { useProjects, useUnplaced } from './use-projects'

const limit = 20

// This component mounts only after the user asks to search the instance.
// Typing never issues a request or fetches every project's full overview.
export function DirectoryChoices({ term, close, access }: { term: string; close: () => void; access: ProductAccess }) {
  const key = useHostingKey()
  const navigate = useNavigate()
  const projects = useProjects()
  const unplaced = useUnplaced(true, undefined, access)
  const { mode } = access
  const directory = useQuery({
    queryKey: ['hosting-directory', ...key, ...(mode ? [mode] : [])], retry: false, gcTime: 0,
    queryFn: ({ signal }) => listProjectServices(signal, access),
  })
  const failed = [projects, directory, unplaced].filter((query) => query.isError)
  if (failed.length) return (
    <Retry onRetry={() => failed.forEach((query) => void query.refetch())}>Couldn’t search Hosting.</Retry>
  )
  if (!projects.data || !directory.data || !unplaced.data) {
    return <p className="start-note" role="status">Looking up projects and services…</p>
  }

  const words = term.split(/\s+/)
  const matches = (...fields: string[]) => {
    const text = fields.join(' ').toLowerCase()
    return words.every((word) => text.includes(word))
  }
  const byId = new Map(projects.data.map((project) => [project.id, project]))
  const rows = []
  const hint = <ArrowUpRight size={16} aria-hidden />
  for (const project of projects.data) {
    if (rows.length > limit) break
    if (!matches(project.name, project.slug, 'Project')) continue
    rows.push(<StartChoice key={'project/' + project.id} icon={<Folder size={17} />} hint={hint}
      title={project.name} detail={project.name.toLowerCase() === project.slug ? 'Project' : 'Project · ' + project.slug} select={() => {
        close()
        void navigate({ to: '/hosting/$project/production', params: { project: project.slug } })
      }} />)
  }

  const service = (item: Pick<Resource, 'kind' | 'id' | 'name'>, project?: Project, slug = '') => {
    const { id, kind, name } = item
    const group = project?.name ?? 'Not in a project'
    if (!matches(name, id, kind, kinds[kind], group, project?.slug ?? '', slug)) return
    const origin = project && { id: project.id, slug: project.slug, scope: JSON.stringify(key) }
    const type = isDatabase(item) ? 'stores' : kind === 'sandbox' ? 'machines' : 'app'
    rows.push(<StartChoice key={kind + '/' + id} title={name} hint={hint}
      icon={<ResourceMark kind={kind} className="size-5" />}
      detail={group + ' · ' + kinds[kind] + (name.toLowerCase() === slug ? '' : ' · ' + (slug || id))}
      select={() => {
        close()
        void navigate({
          ...hostingTarget(type, item, origin),
          ...(origin && type !== 'machines' && { state: { hostingProject: origin } }),
        })
      }} />)
  }
  const placed = new Set<string>()
  for (const row of directory.data) {
    if (rows.length > limit) break
    const project = byId.get(row.project_id)
    // Separate page reads may straddle a move, deletion or slug reuse.
    if (!project || project.slug !== row.project_slug) continue
    const target = row.kind + '/' + row.target_id
    if (placed.has(target)) continue
    placed.add(target)
    if (row.kind === 'bucket' || row.kind === 'site') {
      if (matches(row.name, row.slug, row.kind, kinds[row.kind], project.name, project.slug)) {
        const destination = row.kind === 'bucket' ? bucketTarget : siteTarget
        rows.push(<StartChoice key={target} title={row.name} hint={hint}
          icon={<ResourceMark kind={row.kind} className="size-5" />} detail={project.name + ' · ' + kinds[row.kind] + ' · ' + row.slug}
          select={() => { close(); void navigate(destination(project.slug, row.component_id)) }} />)
      }
      continue
    }
    service({ id: row.target_id, kind: row.kind, name: row.name }, project, row.slug)
  }
  for (const row of unplaced.data.resources) {
    if (rows.length > limit) break
    if (!archived(row) && !placed.has(row.kind + '/' + row.id)) service(row)
  }
  for (const row of unplaced.data.sites ?? []) {
    if (rows.length > limit) break
    if (!placed.has('site/' + row.id) && matches(row.name, 'Website', 'Not in a project')) {
      rows.push(<StartChoice key={'site/' + row.id} title={row.name} hint={hint}
        icon={<ResourceMark kind="site" className="size-5" />} detail="Not in a project · Website"
        select={() => { close(); void navigate(nativeSite(row.product.slug)) }} />)
    }
  }
  return <>
    <p className="start-note" role="status">{!rows.length ? 'No matching projects or services.' :
      rows.length > limit ? 'Showing the first 20 matches. Type more to narrow the results.' : 'Projects and services'}</p>
    {rows.slice(0, limit)}
  </>
}
