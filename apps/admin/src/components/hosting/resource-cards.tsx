import { Box, Cog, FolderOpen, Globe, TriangleAlert } from 'lucide-react'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { DatabaseLogo, databaseStatusText } from '@/components/deployments/sandbox/deployments/database-controls'
import {
  imageWords, phaseLabel, sandboxPhase, sandboxSpec, sandboxTitle, specWords,
} from '@/components/deployments/sandbox/sandbox-model'
import type { AppDatabase } from '@/server/app-services'
import type { Resource } from '@/server/hosting-projects'
import type { Site } from '@/server/sites'
import { cn } from '@/lib/utils'
import { publicAddress } from '@/lib/hosting-address'
import { frameworkFor, FrameworkLogo } from './framework-logo'
import { AppSkeleton } from './hosting-skeleton'
import type { BucketNode } from './inventory'
import type { AppNode, AppRead } from './map-model'
import { ResourceLink } from './resource-link'

const node = 'hosting-card hosting-data'
const icon = 'size-[26px] shrink-0 text-brand-main-200'

export function ResourceMark({ kind, mark, className }: {
  kind: Resource['kind'] | 'bucket' | 'site'; mark?: { ubuntu: boolean; framework?: string }; className: string
}) {
  if (kind === 'bucket') return <FolderOpen aria-hidden className={className} />
  if (kind === 'site') return <Globe aria-hidden className={className} />
  if (kind === 'postgres' || kind === 'redis') return <DatabaseLogo kind={kind} className={className} />
  if (kind === 'sandbox') return mark?.ubuntu
    ? <img alt="" src={ubuntu} className={className} /> : <Box aria-hidden className={className} />
  const framework = frameworkFor(mark?.framework)
  if (framework) return <FrameworkLogo framework={framework} className={className} />
  const Icon = kind === 'worker' ? Cog : Globe
  return <Icon aria-hidden className={className} />
}

function Caption({ name, detail, warn }: { name: string; detail: string; warn?: boolean }) {
  return (
    <span className="grid min-w-0 flex-1">
      <span className="truncate text-sm leading-[19px] font-medium text-brand-main-50">{name}</span>
      <span className={cn('truncate text-xs leading-[17px] text-brand-main-400', warn && 'text-danger')}>{detail}</span>
    </span>
  )
}

export type ConnectDatabase = 'database' | ((id: string, trigger: HTMLButtonElement) => void)

export function DatabaseCard({ database, apps, connect, truncated }: {
  database: AppDatabase
  apps: AppNode[]
  connect?: ConnectDatabase
  truncated?: boolean
}) {
  const { id, name, kind, status, linked_apps } = database
  const count = new Set(linked_apps).size
  const user = count === 1 && apps.find((app) => app.id === linked_apps[0])
  const usage = !count ? 'unused' : `used by ${user ? user.name : count === 1 ? '1 app' : count + ' apps'}`
  const engine = kind === 'postgres' ? 'Postgres' : 'Redis'
  const detail = truncated && status === 'ready' && !count ? 'Links not loaded'
    : `${engine}, ${status === 'ready' ? usage : databaseStatusText[status]}`
  const action = <>Connect<span className="sr-only"> {name}</span></>
  return (
    <article className={node}>
      <ResourceLink resource={{ kind: 'database', id }}
        className="flex min-w-0 flex-1 items-center gap-3 outline-none after:absolute after:inset-0">
        <DatabaseLogo kind={kind} className={icon} />
        <Caption name={name} detail={detail} warn={status === 'error' || status === 'storage_error'} />
      </ResourceLink>
      {connect && !truncated && !count && status === 'ready' && !database.purge_after && (
        connect === 'database'
          ? <ResourceLink className="hosting-control relative" resource={{ kind: 'database', id, hash: 'connect' }}>{action}</ResourceLink>
          : <button type="button" className="hosting-control relative" onClick={(event) => connect(id, event.currentTarget)}>{action}</button>
      )}
    </article>
  )
}

export function SandboxCard({ read }: { read: AppRead }) {
  const { sandbox, failed } = read
  const name = sandboxTitle(sandbox)
  if (read.pending) return <AppSkeleton name={name} />
  const phase = sandboxPhase(sandbox)
  const resource = { kind: 'sandbox' as const, id: sandbox.id }
  if (failed) {
    return (
      <ResourceLink resource={resource} className="hosting-card">
        <div className="hosting-cover flex aspect-[1.7] flex-col items-center justify-center gap-2">
          <TriangleAlert aria-hidden className="size-6" strokeWidth={1.5} />App status unavailable
        </div>
        <div className="px-3.5 py-3"><Caption name={name} detail={`Sandbox, ${phaseLabel(phase)}`} /></div>
      </ResourceLink>
    )
  }
  const spec = specWords(sandboxSpec(sandbox))
  const detail = ['Sandbox', phase === 'started' ? '' : phaseLabel(phase), spec].filter(Boolean).join(', ')
  return <SandboxTile id={sandbox.id} name={name} detail={detail} warn={phase === 'error'}
    isUbuntu={/^ubuntu(?: |$)/i.test(imageWords(sandbox.image).name)} />
}

export function SandboxTile({ id, name, detail, warn, isUbuntu }: {
  id: string; name: string; detail: string; warn?: boolean; isUbuntu?: boolean
}) {
  return (
    <ResourceLink resource={{ id, kind: 'sandbox' }} className={node}>
      {isUbuntu ? <img alt="" src={ubuntu} className={icon} /> : <Box aria-hidden className={icon} />}
      <Caption name={name} detail={detail} warn={warn} />
    </ResourceLink>
  )
}

export function BucketCard({ bucket }: { bucket: BucketNode }) {
  return (
    <ResourceLink resource={{ kind: 'bucket', id: bucket.id }} className={node}>
      <span className="grid size-[26px] shrink-0 place-items-center text-brand-main-200">
        <FolderOpen size={21} aria-hidden />
      </span>
      <Caption name={bucket.name} detail={bucket.enabled ? 'Files' : 'Files, disabled'} />
    </ResourceLink>
  )
}

const states = { active: 'Active', expired: 'Expired', disabled: 'Disabled', unknown: 'Unknown' }

export function SiteCard({ site }: { site: Site }) {
  const host = site.status === 'active' && publicAddress(site.url)?.host
  return (
    <ResourceLink resource={{ kind: 'site', id: site.slug }} className={node}>
      <Globe aria-hidden className={icon} />
      <Caption name={site.slug} detail={`Site, ${host || states[site.status]}`} warn={site.status === 'expired'} />
    </ResourceLink>
  )
}
