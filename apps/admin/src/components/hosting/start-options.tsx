import { SiDocker, SiKubernetes, SiNextdotjs } from '@everstack/ui/icons'
import type { ReactNode } from 'react'
import { Bot, Braces, FolderOpen, Globe, Inbox, LayoutTemplate, ServerCog, SquareDashed } from 'lucide-react'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import type { DatabaseKind } from '@/server/app-services'
import type { Resource } from '@/server/hosting-projects'
import { BrandMark } from './brand-mark'

export const SHOW_PRICES = false

export function PriceSlot({ label }: { label: string }) {
  return SHOW_PRICES ? <span className="start-meta">{label}</span> : null
}

export type Repository = { fullName: string; installationId?: number; branch?: string; private?: boolean; language?: string }
export type StartPage =
  | { kind: 'root'; query?: string }
  | { kind: 'directory' }
  | { kind: 'github'; database?: string }
  | { kind: 'database' | 'empty' }
  | { kind: 'sandbox' }
  | { kind: 'existing'; copies?: Resource[]; move?: boolean }
  | { kind: 'configure'; repo: Repository; database?: string }
  | { kind: 'provision'; engine: DatabaseKind }
  | { kind: 'place'; resource: Resource; move?: boolean }
  | { kind: 'group'; repository: string }

export type Start = (page: StartPage) => void

export function githubLink(input: string) {
  const match = /^(?:https:\/\/)?github\.com\/([a-z0-9][a-z0-9-]*\/[\w.-]+)\/?$/i.exec(input.trim())
  const repo = match?.[1].replace(/\.git$/i, '')
  if (!repo || repo.length > 512 || /\/(?:\.|\.\.)?$/.test(repo)) return
  return repo
}

export function resourceGroups(resources: Resource[]) {
  const groups = new Map<string, Resource[]>()
  for (const item of resources) {
    const key = item.kind + '/' + item.name
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(item)
  }
  return [...groups.values()]
}

export function DatabasePair() {
  return (
    <span className="relative block size-[22px] shrink-0">
      <DatabaseLogo kind="postgres" className="absolute top-0 left-0 size-[15px]" />
      <DatabaseLogo kind="redis" className="absolute right-0 bottom-0 size-[15px]" />
    </span>
  )
}

export function starts(inside: boolean): { title: string; detail: string; icon: ReactNode; page?: StartPage }[] {
  return [
    { title: 'GitHub repository', detail: 'Deploy from a branch, tag or commit', icon: <BrandMark name="github" size={19} />, page: { kind: 'github' } },
    { title: 'Docker image', detail: 'Run an image from any registry', icon: <SiDocker size={20} color="default" /> },
    { title: 'Kubernetes or compose import', detail: 'Manifests, Helm charts or compose files', icon: <SiKubernetes size={20} color="default" /> },
    { title: 'Database', detail: 'Postgres or Redis', icon: <DatabasePair />, page: { kind: 'database' } },
    { title: 'Template', detail: 'An app and its database', icon: <LayoutTemplate size={18} /> },
    { title: 'Worker', detail: 'Run in the background without an address', icon: <ServerCog size={18} /> },
    { title: 'Website', detail: 'A static site from a repository', icon: <Globe size={18} /> },
    { title: 'Function', detail: 'An endpoint that runs on request', icon: <Braces size={18} /> },
    { title: 'File storage', detail: 'A bucket for uploads and files', icon: <FolderOpen size={18} /> },
    { title: 'Sandbox', detail: 'A machine with a shell', icon: <img src={ubuntu} alt="" width={18} height={18} />, page: { kind: 'sandbox' } },
    { title: 'Agent', detail: 'An AI agent with its own address', icon: <Bot size={18} /> },
    { title: inside ? 'Add an existing one' : 'Start from something that exists', detail: 'Choose a resource outside projects', icon: <Inbox size={18} />, page: { kind: 'existing' } },
    { title: inside ? 'Empty service' : 'Empty project', detail: inside ? 'Choose the source later' : 'Name it now, add things later', icon: <SquareDashed size={18} />, page: inside ? undefined : { kind: 'empty' } },
  ]
}

export function TemplateMark() {
  return <><SiNextdotjs size={18} /><DatabaseLogo kind="postgres" className="size-[18px]" /></>
}
