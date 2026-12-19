import { useCallback, useState, type ReactNode } from 'react'
import { ArrowUpRight, Globe } from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { ThingMark } from '@/components/deployments-live/deployments-live'
import type { Place } from '@/components/deployments-live/places'
import { ThingStar } from '@/components/deployments-live/star'
import { links as cardLinks, liveRelease, number, sentence, when } from '@/components/deployments-live/copy'
import { useDeployments } from '@/components/deployments/sandbox/deployments/use-deployments'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useSession } from '@/hooks/auth/use-auth'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { deploymentsOverview, type DeploymentCard } from '@/server/hosting-deployments'
import { ActivityFeature, LogsFeature, MetricsFeature, UsageFeature, type TrailNames } from './slices'
import { IncidentBanner, SetupPanel, SetupSheet } from './parts'
import { kindPage, kindWord, type SliceKey } from './kinds'
import { useThingSize } from './thing-size'
import { featureHref, type Feature, type Scope, type ThingKind } from './scope'
import '@/components/hosting/hosting-page.css'
import './pages.css'

/** The entry's cards, read without recording a visit: the same rules and words. */
export function useOverviewCards() {
  const identity = useHostingIdentity()
  return useQuery({
    queryKey: ['deployments-overview', ...(identity ?? []), '24h'],
    queryFn: ({ signal }) => deploymentsOverview(signal),
    enabled: !!identity?.[2],
    staleTime: 15_000,
    refetchInterval: 60_000,
    retry: 1,
  })
}

export function useInstanceLabel() {
  const { data } = useSession()
  const org = data?.user?.organizations?.[0]
  return org?.name || org?.slug || 'everything'
}

function hostOf(url?: string) {
  if (!url) return undefined
  try {
    return new URL(url).host
  } catch {
    return undefined
  }
}

/** Each thing's name by its id, for the "who" column of log lines. */
export function thingNames(cards: DeploymentCard[] | undefined) {
  return new Map((cards ?? []).filter((card) => !card.restricted).map((card) => [card.thing.id, card.thing.name]))
}

export type ThingIdentity = { kind: ThingKind; id: string; name: string }

/** "Live since 13:38, 2 copies" or "Release failed 13:45" for an app; the status word for anything else. */
function statusLine(card: DeploymentCard | undefined, kind: ThingKind, now: Date) {
  if (!card) return undefined
  const live = liveRelease(card)
  if (card.rule === 'release_failed') return card.release ? `Release failed ${when(card.release.at, now)}` : 'Release failed'
  if ((kind === 'app' || kind === 'worker') && live) {
    const copies = card.copies && card.copies > 1 ? `, ${card.copies} copies` : ''
    return `Live since ${when(live.at, now)}${copies}`
  }
  if (card.asleep) return 'Asleep'
  return card.status ? card.status.charAt(0).toUpperCase() + card.status.slice(1) : undefined
}

function Banner({ card, scope, now }: { card?: DeploymentCard; scope: Scope; now: Date }) {
  if (!card || card.group === 'quiet') return null
  const say = sentence(card, now)
  if (card.group === 'needs_you') {
    // The card's own words: its first sentence leads, the rest follows.
    const cut = say.search(/\.\s/)
    const lead = cut > 0 ? say.slice(0, cut + 1) : say || number(card, now)
    const rest = cut > 0 ? say.slice(cut + 2) : undefined
    const release = cardLinks(card).find((link) => link.label !== 'Logs')
    const links = [{ label: 'Logs', to: featureHref(scope, 'logs') }, ...(release ? [release] : [])]
    return <IncidentBanner lead={lead} rest={rest} links={links} />
  }
  return say ? <IncidentBanner quiet lead={say} /> : null
}

export function ThingHeader({ thing, card, slim, actions, address }: {
  thing: ThingIdentity
  card?: DeploymentCard
  slim?: boolean
  actions?: ReactNode
  address?: string
}) {
  const now = new Date()
  const status = statusLine(card, thing.kind, now)
  // The dot goes with the words beside it; what else is wrong is the banner's job.
  const tone = card?.rule === 'release_failed' ? 'bad' : card?.asleep || card?.status === 'stopped' ? 'idle' : 'ok'
  const mark = card ? <ThingMark card={card} size={slim ? 22 : 34} /> : <span className="dp-mark-blank" style={{ width: slim ? 22 : 34, height: slim ? 22 : 34 }} />
  const meta = (
    <>
      {status && <span className="dp-hst"><span className={cn('dp-dot', `dp-dot-${tone}`)} aria-hidden />{status}</span>}
      {!status && <span className="dp-hst">{kindWord[thing.kind]}</span>}
      {address && <span className="dp-hst dp-hide-s" {...replayMask}><Globe aria-hidden size={13} />{address}</span>}
    </>
  )
  if (slim) {
    return (
      <div className="dp-head dp-head-slim">
        {mark}
        <span className="dp-head-name" {...replayMask}>{thing.name}</span>
        {meta}
      </div>
    )
  }
  return (
    <div className="dp-head">
      {mark}
      <div className="dp-head-col">
        <h1 {...replayMask}>{thing.name}</h1>
        <div className="dp-head-line">{meta}</div>
      </div>
      <span className="flex-1" />
      {actions && <span className="dp-head-actions">{actions}</span>}
    </div>
  )
}

function SizeSheet({ name, scopeLabel, size, locked, sandboxId, onClose, sizes, current }: {
  name: string
  scopeLabel: string
  size?: string
  locked?: string
  sandboxId: string
  onClose: () => void
  sizes: { id: string }[]
  current?: string
}) {
  return (
    <SetupSheet title="Settings" scopeLabel={`${name}, ${scopeLabel}`} locked={locked} onClose={onClose}
      settings={{ to: `/deployments/sandboxes/${encodeURIComponent(sandboxId)}/settings`, label: 'Change size' }}>
      <h3 className="dp-sheet-h">Size</h3>
      {sizes.length ? (
        <span className="dp-seg dp-seg-off" role="group" aria-label="Size">
          {sizes.map((s) => (
            <button key={s.id} type="button" disabled aria-pressed={s.id === current} className={cn(s.id === current && 'dp-on')}>
              {s.id.charAt(0).toUpperCase() + s.id.slice(1)}
            </button>
          ))}
        </span>
      ) : null}
      <p className="dp-meta" {...replayMask}>{size ?? 'Checking the size'}</p>
    </SetupSheet>
  )
}

/**
 * One thing's page: its header, what changed or broke, then live slices of
 * the shared features at its own scope, and Setup. With `feature`, that
 * slice is grown to full size under the same crumbs.
 */
export function ThingPage({ scope, thing, feature, canChange, envLabel, production, names, place }: {
  scope: Scope
  thing: ThingIdentity
  feature?: Feature
  /** May this caller change this thing here (Production rights for Production). */
  canChange: boolean
  /** "Production", or "Not in a project". */
  envLabel: string
  production: boolean
  names: TrailNames
  /** The thing as its star keeps it in Pinned. */
  place: Place
}) {
  const page = kindPage(thing.kind)
  const cards = useOverviewCards()
  const card = cards.data?.cards.find((c) => c.thing.kind === thing.kind && c.thing.id === thing.id)
  const lastVisit = cards.data?.last_visit
  const app = thing.kind === 'app' || thing.kind === 'worker'
  const deployments = useDeployments(app ? thing.id : '')
  const address = app ? (deployments.app?.domain || hostOf(deployments.app?.url)) : undefined
  // After a failed release the card names that one. What still serves is
  // shown only if the app's own history says which, and since when.
  const failed = card?.rule === 'release_failed' ? card.release : undefined
  const active = failed && deployments.app?.history?.find((release) => release.id === deployments.app?.active_release)
  const serving = active?.live_at ? { id: active.id, at: active.live_at } : card && liveRelease(card)
  const size = useThingSize(thing.id)
  const [sheet, setSheet] = useState(false)
  const openSize = useCallback(() => setSheet(true), [])
  const closeSize = useCallback(() => setSheet(false), [])
  if (!page) return null
  const now = cards.data ? new Date(cards.data.now) : new Date()
  const back = { to: scope.level === 'instance' ? '/deployments' : scope.base, label: thing.name }
  const slice = (key: SliceKey, full = false) => {
    switch (key) {
      case 'metrics': return <MetricsFeature key={key} scope={scope} chart={page.chart} full={full} back={back} lastVisit={lastVisit} copies={card?.copies} />
      case 'logs': return <LogsFeature key={key} scope={scope} full={full} back={back} names={names} machineNames={thingNames(cards.data?.cards)} />
      case 'activity': return <ActivityFeature key={key} scope={scope} full={full} back={back} own={thing.name} />
      case 'usage': return <UsageFeature key={key} scope={scope} full={full} back={back} />
    }
  }
  // A button, not a link: the app's address stays out of recorded attributes.
  const url = app ? deployments.app?.url : undefined
  const open = url
    ? <button type="button" className="hosting-control" onClick={() => window.open(url, '_blank', 'noopener,noreferrer')}><ArrowUpRight aria-hidden size={14} /><span className="dp-hide-s">Open</span></button>
    : undefined
  const locked = canChange ? undefined : production ? 'Only owners and admins can change Production' : 'Your role can’t change this'
  const sheetView = sheet && (
    <SizeSheet name={thing.name} scopeLabel={envLabel} size={size.words} locked={locked} sandboxId={thing.id} onClose={closeSize}
      sizes={size.sizes} current={size.id} />
  )
  if (feature) {
    return (
      <div className="hosting-page dp-page" data-testid="thing-page" data-feature={feature}>
        <ThingHeader thing={thing} card={card} slim address={address} />
        {slice(feature as SliceKey, true)}
      </div>
    )
  }
  return (
    <div className="hosting-page dp-page" data-testid="thing-page">
      <ThingHeader thing={thing} card={card} address={address} actions={<><ThingStar place={place} />{open}</>} />
      <Banner card={card} scope={scope} now={now} />
      <div className="dp-hub">
        <div className="dp-hub-main">{page.main.map((key) => slice(key))}</div>
        <div className="dp-hub-side">
          <SetupPanel rows={page.setup({ sandboxId: thing.id, size: size.words, release: serving, failed, address, openSize })} />
          {page.side.map((key) => slice(key))}
        </div>
      </div>
      {sheetView}
    </div>
  )
}
