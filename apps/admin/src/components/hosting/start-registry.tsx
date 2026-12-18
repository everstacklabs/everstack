import { SiDocker } from '@everstack/ui/icons'
import { createElement, type ComponentType, type ReactNode } from 'react'
import { Bot, Braces, FolderOpen, Globe, Inbox, LayoutTemplate, ServerCog, SquareDashed } from 'lucide-react'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import type { ProjectCapabilities } from '@/lib/hosting-capabilities'
import type { DatabaseKind } from '@/server/app-services'
import { bucketAccess, productAccess, type ProjectCapabilities as ProjectSnapshot } from '@/server/hosting-policy'
import type { UnplacedSite } from '@/server/hosting-products'
import type { Environment, Resource } from '@/server/hosting-projects'
import { BrandMark } from './brand-mark'
import { kinds } from './project-model'
import { StartBucket } from './start-bucket'
import { StartSite } from './start-site'

export type Repository = { fullName: string; installationId?: number; branch?: string; private?: boolean; language?: string }

// Feature modules can augment this interface and supply their own view below.
export interface StartPages {
  root: { query?: string }
  directory: object
  github: { database?: string }
  database: object
  bucket: object
  empty: object
  sandbox: object
  existing: { copies?: Resource[]; move?: boolean; sitesOnly?: boolean }
  site: { site: UnplacedSite; move?: boolean }
  configure: { repo: Repository; database?: string }
  provision: { engine: DatabaseKind }
  place: { resource: Resource; move?: boolean }
  group: { repository: string }
}

type Page<K extends keyof StartPages> = { kind: K } & StartPages[K]
export type StartPage = { [K in keyof StartPages]: Page<K> }[keyof StartPages]
export type Start = (page: StartPage) => void
export type StartContext = { inside: boolean; caps: ProjectCapabilities }
type Choice = { title: string; detail: string; icon: ReactNode; page?: StartPage }

export function startContext(inside: boolean, caps: ProjectSnapshot): StartContext {
  return { inside, caps: { ...caps, feature: caps.feature ?? (() => false) } }
}

export type StartEntry = {
  id: string
  owner: string
  order: number
  group: 'main' | 'more'
  title: (c: StartContext) => string
  detail: (c: StartContext) => string
  icon: ReactNode
  page?: (c: StartContext) => StartPage | undefined
  disabled?: (c: StartContext) => string | undefined
  search?: (term: string, c: StartContext) => (Choice & { page: StartPage })[]
  // A pasted identifier replaces the usual list, including for unavailable sources.
  paste?: (input: string, c: StartContext) => { title?: string; detail?: string; page?: StartPage } | undefined
  pasteOnly?: boolean
}

type Panel = { environment?: Environment; onBusy: (value: boolean) => void; onClose: () => void }
export const startPageViews: {
  [K in keyof StartPages]?: {
    allowed: (c: StartContext, page: Page<K>) => boolean
    view: ComponentType<Panel & { page: Page<K>; next: Start; context: StartContext }>
  }
} = {
  bucket: { allowed: ({ caps }) => bucketAccess(caps).write, view: StartBucket },
  site: { allowed: ({ caps }) => productAccess(caps).canPlaceSites, view: StartSite },
}

// Check every render, including subpages and pages opened without the list.
export function startPageView<K extends keyof StartPages>(page: Page<K>, next: Start, context: StartContext, panel: Panel) {
  const entry = startPageViews[page.kind]
  if (!entry) return
  if (!entry.allowed(context, page)) return null
  return createElement(entry.view, { page, next, context, ...panel })
}

export function githubLink(input: string) {
  const match = /^(?:https:\/\/)?github\.com\/([a-z0-9][a-z0-9-]*\/[\w.-]+)\/?$/i.exec(input.trim())
  const repo = match?.[1].replace(/\.git$/i, '')
  if (!repo || repo.length > 512 || /\/(?:\.|\.\.)?$/.test(repo)) return
  return repo
}

export function DatabasePair() {
  return (
    <span className="relative block size-[22px] shrink-0">
      <DatabaseLogo kind="postgres" className="absolute top-0 left-0 size-[15px]" />
      <DatabaseLogo kind="redis" className="absolute right-0 bottom-0 size-[15px]" />
    </span>
  )
}

export const engines = ['postgres', 'redis'] as const

export const startEntries: StartEntry[] = [
  {
    id: 'github', owner: 'build-settings', order: 10, group: 'main',
    title: () => 'GitHub repository', detail: () => 'Deploy from a branch, tag or commit',
    icon: <BrandMark name="github" size={19} />, page: () => ({ kind: 'github' }),
  },
  {
    id: 'paste-link', owner: 'build-settings', order: 15, group: 'main',
    title: () => 'From the link', detail: () => 'Choose a branch and review your settings',
    icon: <BrandMark name="github" size={18} />, pasteOnly: true,
    paste(input) {
      const fullName = githubLink(input)
      if (fullName) return { title: 'Deploy ' + fullName, page: { kind: 'configure', repo: { fullName } } }
    },
  },
  {
    id: 'docker-image', owner: 'docker-images', order: 20, group: 'main',
    title: () => 'Docker image', detail: () => 'Run an image from any registry', icon: <SiDocker size={20} color="default" />,
    paste(input) {
      if (/^(?:(?:ghcr\.io|docker\.io|quay\.io)\/|[\w-]+(?:\/[\w.-]+)?:[\w.-]+$)/i.test(input.trim())) {
        return { detail: 'Run an image from a registry' }
      }
    },
  },
  {
    id: 'compose-import', owner: 'plans', order: 30, group: 'main',
    title: () => 'Docker Compose import', detail: () => 'Import services from a Compose file', icon: <SiDocker size={20} color="default" />,
  },
  {
    id: 'database', owner: 'databases', order: 40, group: 'main',
    title: () => 'Database', detail: () => 'Postgres or Redis', icon: <DatabasePair />, page: () => ({ kind: 'database' }),
    search: (term) => engines.filter((engine) => (kinds[engine] + ' Database').toLowerCase().includes(term)).map((engine) => ({
      title: kinds[engine], detail: 'Database', icon: <DatabaseLogo kind={engine} className="size-5" />,
      page: { kind: 'provision', engine },
    })),
  },
  {
    id: 'template', owner: 'plans', order: 50, group: 'main',
    title: () => 'Template', detail: () => 'An app and its database', icon: <LayoutTemplate size={18} />,
  },
  {
    id: 'worker', owner: 'build-settings', order: 60, group: 'main',
    title: () => 'Worker', detail: () => 'Run in the background without an address', icon: <ServerCog size={18} />,
  },
  {
    id: 'website', owner: 'placement', order: 70, group: 'main',
    title: () => 'Website', icon: <Globe size={18} />,
    detail: ({ caps }) => productAccess(caps).sites ? 'Choose an existing website' : 'A static site from a repository',
    page: ({ caps }) => productAccess(caps).sites ? { kind: 'existing', sitesOnly: true } : undefined,
    disabled: ({ caps }) => {
      const access = productAccess(caps)
      return access.sites && !access.canPlaceSites ? 'Sites write access required' : undefined
    },
  },
  {
    id: 'function', owner: 'placement', order: 80, group: 'more',
    title: () => 'Function', detail: () => 'An endpoint that runs on request', icon: <Braces size={18} />,
  },
  {
    id: 'file-storage', owner: 'placement', order: 90, group: 'more',
    title: () => 'File storage', detail: () => 'A bucket for uploads and files', icon: <FolderOpen size={18} />,
    page: ({ caps }) => bucketAccess(caps).read ? { kind: 'bucket' } : undefined,
    disabled: ({ caps }) => {
      const access = bucketAccess(caps)
      return access.read && !access.write ? 'Storage write access required' : undefined
    },
  },
  {
    id: 'sandbox', owner: 'sandbox', order: 100, group: 'more',
    title: () => 'Sandbox', detail: () => 'A machine with a shell',
    icon: <img src={ubuntu} alt="" width={18} height={18} />, page: () => ({ kind: 'sandbox' }),
  },
  {
    id: 'agent', owner: 'placement', order: 110, group: 'more',
    title: () => 'Agent', detail: () => 'An AI agent with its own address', icon: <Bot size={18} />,
  },
  {
    id: 'existing', owner: 'placement', order: 120, group: 'more',
    title: ({ inside }) => inside ? 'Add an existing one' : 'Start from something that exists',
    detail: () => 'Choose a resource outside projects', icon: <Inbox size={18} />, page: () => ({ kind: 'existing' }),
  },
  {
    id: 'empty-service', owner: 'plans', order: 130, group: 'more',
    title: ({ inside }) => inside ? 'Empty service' : 'Empty project',
    detail: ({ inside }) => inside ? 'Choose the source later' : 'Name it now, add things later',
    icon: <SquareDashed size={18} />, page: ({ inside }) => inside ? undefined : { kind: 'empty' },
  },
]

type Row = Choice & { id: string; group: StartEntry['group']; disabled?: string }

function row(entry: StartEntry, choice: Choice, c: StartContext): Row {
  const { page } = choice
  const restricted = page?.kind === 'empty' ? !c.caps.write && 'Read only' : !c.caps.place && 'Owner or admin required'
  const disabled = (page && restricted) || entry.disabled?.(c)
  return { ...choice, id: entry.id, group: entry.group, disabled }
}

export function pastedStart(input: string, c: StartContext) {
  if (!input) return
  for (const entry of startEntries) {
    const match = entry.paste?.(input, c)
    if (!match) continue
    const choice = { title: entry.title(c), detail: entry.detail(c), icon: entry.icon, ...match }
    return { ...row(entry, choice, c), heading: entry.pasteOnly ? entry.title(c) : undefined }
  }
}

export function startChoices(c: StartContext, term = '') {
  const rows: Row[] = []
  const hits: Row[] = []
  for (const entry of [...startEntries].sort((a, b) => a.order - b.order)) {
    if (entry.pasteOnly) continue
    const title = entry.title(c)
    const detail = entry.detail(c)
    if (!term || (title + ' ' + detail).toLowerCase().includes(term)) {
      rows.push(row(entry, { title, detail, icon: entry.icon, page: entry.page?.(c) }, c))
    }
    if (term && entry.search) hits.push(...entry.search(term, c).map((hit) => row(entry, hit, c)))
  }
  return rows.concat(hits)
}

// Keep the original positional list for callers without a capability decision.
const noCapabilities: ProjectCapabilities = {
  enabled: false, redesign: false, write: false, production: false, place: false, remove: false, feature: () => false,
}

export function starts(inside: boolean, caps?: ProjectSnapshot): (Choice & { disabled?: string })[] {
  return startChoices(startContext(inside, caps ?? noCapabilities)).map(({ title, detail, icon, page, disabled }) =>
    caps && disabled ? { title, detail, icon, page, disabled } : { title, detail, icon, page })
}
