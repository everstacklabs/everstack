import { Box, Globe, TriangleAlert } from 'lucide-react'
import { DatabaseLogo, databaseStatusText } from '@/components/deployments/sandbox/deployments/database-controls'
import { phaseLabel, sandboxPhase, sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import type { AppDatabase } from '@/server/app-services'
import type { Site } from '@/server/sites'
import { cn } from '@/lib/utils'
import { publicAddress } from '@/lib/hosting-address'
import { AppSkeleton } from './hosting-skeleton'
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
      <DatabaseLogo kind={kind} className="size-6 shrink-0" />
      <Caption name={name} detail={detail} warn={status === 'error' || status === 'storage_error'} />
    </ResourceLink>
  )
}

export function SandboxCard({ read }: { read: AppRead }) {
  const { sandbox, failed } = read
  const name = sandboxTitle(sandbox)
  if (read.pending) return <AppSkeleton name={name} />
  const phase = sandboxPhase(sandbox)
  return (
    <ResourceLink resource={{ kind: 'sandbox', id: sandbox.id }} className="hosting-card block min-w-0">
      <div className="flex aspect-[1.7] flex-col items-center justify-center gap-2 rounded-t-[inherit] bg-brand-main-950 text-xs text-brand-main-300 light:bg-brand-main-900">
        {failed
          ? <><TriangleAlert aria-hidden className="size-6" strokeWidth={1.5} />App status unavailable</>
          : <Box aria-hidden className="size-9" strokeWidth={1.5} />}
      </div>
      <div className="grid min-h-16 items-center px-3.5 py-3">
        <Caption name={name} detail={`Sandbox · ${phaseLabel(phase)}`} warn={phase === 'error'} />
      </div>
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
