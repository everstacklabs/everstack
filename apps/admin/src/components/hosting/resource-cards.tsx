import { SiPostgresql, SiRedis } from '@everstack/ui/icons'
import { Box, Globe } from 'lucide-react'
import { databaseStatusText } from '@/components/deployments/sandbox/deployments/database-controls'
import { phaseLabel, sandboxPhase, sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import type { AppDatabase } from '@/server/app-services'
import type { Site } from '@/server/sites'
import { cn } from '@/lib/utils'
import { publicAddress } from '@/lib/hosting-address'
import type { AppRead } from './map-model'
import { ResourceLink } from './resource-link'

const node = 'hosting-card flex min-h-16 min-w-0 items-center gap-3 px-3.5 py-2.5'
const icon = 'size-6 shrink-0 text-brand-main-300'

function Caption({ name, detail, warn }: { name: string; detail: string; warn?: boolean }) {
}

export function DatabaseCard({ database }: { database: AppDatabase }) {
  const { id, name, kind, status, linked_apps } = database
  const count = new Set(linked_apps).size
  const links = count ? `${count} ${count === 1 ? 'app' : 'apps'} linked` : 'No links'
  const engine = kind === 'postgres' ? 'Postgres' : 'Redis'
  const detail = `${engine} · ${status === 'ready' ? links : databaseStatusText[status]}`
  return (
    <ResourceLink resource={{ kind: 'database', id }} className={node}>
      {kind === 'postgres'
        ? <SiPostgresql aria-hidden className="size-6 shrink-0 text-info" />
        : <SiRedis aria-hidden className="size-6 shrink-0 text-danger" />}
      <Caption name={name} detail={detail} warn={status === 'error' || status === 'storage_error'} />
    </ResourceLink>
  )
}

export function SandboxCard({ read }: { read: AppRead }) {
  const { sandbox, failed } = read
  const phase = sandboxPhase(sandbox)
  return (
    <ResourceLink resource={{ kind: 'sandbox', id: sandbox.id }} className={node}>
      <Box aria-hidden className={icon} />
      <Caption
        name={sandboxTitle(sandbox)}
        detail={failed ? 'App status unavailable' : `Sandbox · ${phaseLabel(phase)}`}
        warn={failed || phase === 'error'}
      />
    </ResourceLink>
  )
}

const states = { active: 'Active', expired: 'Expired', disabled: 'Disabled', unknown: 'Unknown' }

export function SiteCard({ site }: { site: Site }) {
  const host = site.status === 'active' && publicAddress(site.url)?.host
  return (
    <ResourceLink resource={{ kind: 'site', id: site.slug }} className={node}>
      <Globe aria-hidden className={icon} />
      <Caption name={site.slug} detail={`Site · ${host || states[site.status]}`} warn={site.status === 'expired'} />
    </ResourceLink>
  )
}
