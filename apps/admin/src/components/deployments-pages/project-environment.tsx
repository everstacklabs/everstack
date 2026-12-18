import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { QuietCard } from '@/components/deployments-live/deployments-live'
import { liveRelease, when } from '@/components/deployments-live/copy'
import { StartPalette } from '@/components/hosting/start-palette'
import { productionQuery, useProjectCapabilities } from '@/components/hosting/use-projects'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { productAccess, type ProjectCapabilities } from '@/server/hosting-policy'
import type { DeploymentCard, DeploymentsRange } from '@/server/hosting-deployments'
import type { Environment } from '@/server/hosting-projects'
import type { ResolvedScope } from '@/server/hosting-scopes'
import { useThingSize } from './thing-size'

/**
 * The project's Production as the add flow needs it, which also names each
 * app's address. Only Production can be read or added to today; anywhere
 * else, or when the read fails, Add and Domains are left out.
 */
export function useProjectEnvironment(r: ResolvedScope): { environment?: Environment; caps?: ProjectCapabilities } {
  const key = useHostingKey()
  const caps = useProjectCapabilities().data
  const on = !!caps?.redesign && caps.enabled && r.environment?.kind === 'production'
  const read = useQuery({ ...productionQuery(key, on ? r.project.slug : '', productAccess(caps)), refetchInterval: 60_000 })
  const found = on ? read.data : undefined
  // A slug can be reused: only the project this page resolved counts.
  return { environment: found && found.project.id === r.project.id && found.id === r.environment?.id ? found : undefined, caps }
}

function hostOf(url?: string) {
  if (!url) return undefined
  try {
    return new URL(url).host
  } catch {
    return undefined
  }
}

/** Each app's address by its machine id, for the apps this caller's cards show. */
export function addressesOf(environment: Environment | undefined, cards: DeploymentCard[]): Map<string, string> {
  const shown = new Set(cards.filter((card) => !card.restricted && card.thing.kind === 'app').map((card) => card.thing.id))
  const out = new Map<string, string>()
  for (const item of environment?.components ?? []) {
    if (item.kind !== 'app' || !item.sandbox_id || !shown.has(item.sandbox_id)) continue
    const address = item.app?.verified_domain || hostOf(item.app?.url)
    if (address) out.set(item.sandbox_id, address)
  }
  return out
}

/** Opens the existing add flow for this project; drawn only for people who may place things in it. */
export function AddButton({ r, environment, caps }: { r: ResolvedScope; environment?: Environment; caps?: ProjectCapabilities }) {
  const [open, setOpen] = useState(false)
  const client = useQueryClient()
  const identity = useHostingIdentity()
  if (!environment || !caps?.place || !r.can.write || !r.can.production) return null
  const close = () => {
    setOpen(false)
    // Something may have been added: the cards and the sidebar counts say so.
    for (const key of ['deployments-overview', 'deployments-nav']) void client.invalidateQueries({ queryKey: [key, ...(identity ?? [])] })
  }
  return (
    <>
      <button type="button" className="hosting-control" onClick={() => setOpen(true)}><Plus aria-hidden size={14} />Add</button>
      {open && <StartPalette caps={caps} environment={environment} onClose={close} />}
    </>
  )
}

/** The project's only quiet app, with its address, how long it has been live, and its size. */
export function LoneApp({ card, now, range, environment, address }: {
  card: DeploymentCard; now: Date; range: DeploymentsRange; environment?: Environment; address?: string
}) {
  const size = useThingSize(card.thing.id)
  const copies = card.copies && card.copies > 1 ? `, ${card.copies} copies` : ''
  const live = liveRelease(card)
  return (
    <QuietCard card={card} now={now} range={range} known={[
      ...(card.thing.kind === 'app' && environment ? [{ label: 'Address', value: address ?? 'None yet' }] : []),
      ...(live ? [{ label: 'Live since', value: when(live.at, now) }] : []),
      ...(size.words ? [{ label: 'Size', value: size.words + copies }] : []),
    ]} />
  )
}
