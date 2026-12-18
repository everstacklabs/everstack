import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import type { DeploymentCard, DeploymentKind, DeploymentsOverview } from '@/server/hosting-deployments'
import { chip, target, type Tone } from './copy'

/*
 * Pinned and Recent for the sidebar (plan 9.1). In Phase 3a both live in
 * this browser's local storage, per gateway, organization and person; 3b
 * moves them to the server. A place keeps the name it had when it was
 * opened, so the sidebar draws it at once, with no read of its own.
 */

export type PlaceKind = DeploymentKind | 'project'

/** The page inside a thing a recent was opened at: fixed product words only. */
export type PlaceSuffix = 'Logs' | 'Activity' | 'Releases' | 'Metrics' | 'Settings' | 'Files' | 'Terminal' | 'Usage'

export type PlaceMarkRef = { kind: DeploymentKind; image?: string; framework?: string }

export type Place = {
  kind: PlaceKind
  id: string
  name: string
  to: string
  suffix?: PlaceSuffix
  /** The logo to draw; a project borrows its first app's. */
  mark?: PlaceMarkRef
}

export const PINS_MAX = 12
export const RECENTS_MAX = 8

const SUFFIX: Record<string, PlaceSuffix> = {
  logs: 'Logs', activity: 'Activity', releases: 'Releases', metrics: 'Metrics', settings: 'Settings',
  files: 'Files', terminal: 'Terminal', usage: 'Usage',
}

type Stored = { recents: Place[]; pins: Place[] }

function storageKey(identity: readonly unknown[]) {
  return 'deployments-places:' + JSON.stringify(identity)
}

/** The project star's list, kept by the project page as ids. */
function favouritesKey(identity: readonly unknown[]) {
  return 'hosting-favourites:' + JSON.stringify(identity)
}

const listeners = new Set<() => void>()
const cache = new Map<string, { raw: string | null; value: Stored }>()

function isPlace(value: unknown): value is Place {
  const p = value as Place
  return !!p && typeof p === 'object' && typeof p.kind === 'string' && typeof p.id === 'string' &&
    typeof p.name === 'string' && typeof p.to === 'string' && p.to.startsWith('/') && !p.to.startsWith('//')
}

function read(key: string): Stored {
  let raw: string | null = null
  try { raw = localStorage.getItem(key) } catch { /* Browsers can disable site storage. */ }
  const hit = cache.get(key)
  if (hit && hit.raw === raw) return hit.value
  let value: Stored = { recents: [], pins: [] }
  try {
    const parsed = JSON.parse(raw || '{}') as Partial<Stored>
    value = {
      recents: Array.isArray(parsed.recents) ? parsed.recents.filter(isPlace).slice(0, RECENTS_MAX) : [],
      pins: Array.isArray(parsed.pins) ? parsed.pins.filter(isPlace).slice(0, PINS_MAX) : [],
    }
  } catch { /* A damaged entry starts over. */ }
  cache.set(key, { raw, value })
  return value
}

function write(key: string, value: Stored) {
  try { localStorage.setItem(key, JSON.stringify(value)) } catch { /* Keep what the sidebar shows. */ }
  cache.delete(key)
  listeners.forEach((l) => l())
}

function readFavourites(identity: readonly unknown[]): string[] {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(favouritesKey(identity)) || '[]')
    return Array.isArray(ids) ? ids.filter((id): id is string => typeof id === 'string') : []
  } catch {
    return []
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  const storage = (e: StorageEvent) => { if (e.key?.startsWith('deployments-places:') || e.key?.startsWith('hosting-favourites:')) listener() }
  window.addEventListener('storage', storage)
  return () => {
    listeners.delete(listener)
    window.removeEventListener('storage', storage)
  }
}

const same = (a: Pick<Place, 'kind' | 'id'>, b: Pick<Place, 'kind' | 'id'>) => a.kind === b.kind && a.id === b.id

/** Puts a place first in Recent, once. */
export function recordRecent(identity: readonly unknown[], place: Place) {
  const key = storageKey(identity)
  const now = read(key)
  const first = now.recents[0]
  if (first && same(first, place) && first.suffix === place.suffix && first.name === place.name) return
  write(key, { ...now, recents: [place, ...now.recents.filter((p) => !same(p, place))].slice(0, RECENTS_MAX) })
}

/** Stores the names and marks the overview gave starred projects. */
function learnPins(key: string, places: Place[]) {
  const now = read(key)
  const pins = now.pins.map((p) => places.find((q) => same(p, q)) ?? p)
  for (const place of places) if (!pins.some((p) => same(p, place))) pins.push(place)
  write(key, { ...now, pins: pins.slice(0, PINS_MAX) })
}

/** Pins or unpins a project from its star; the star's own id list is kept as it is. */
export function setProjectPin(identity: readonly unknown[], project: { id: string; slug: string; name: string }, pinned: boolean) {
  const key = storageKey(identity)
  const now = read(key)
  const place: Place = { kind: 'project', id: project.id, name: project.name, to: `/hosting/${encodeURIComponent(project.slug)}/production` }
  const rest = now.pins.filter((p) => !same(p, place))
  write(key, { ...now, pins: pinned ? [...rest, place].slice(0, PINS_MAX) : rest })
}

/**
 * The newest entry overview this console has read for the identity, from
 * the query cache only: the sidebar never asks for it.
 */
export function useCachedOverview(): DeploymentsOverview | undefined {
  const client = useQueryClient()
  const identity = useHostingIdentity()
  const find = useCallback(() => {
    if (!identity) return undefined
    let best: DeploymentsOverview | undefined
    for (const [, data] of client.getQueriesData<DeploymentsOverview>({ queryKey: ['deployments-overview', ...identity] })) {
      if (data && (!best || data.now > best.now)) best = data
    }
    return best
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, identity?.[0], identity?.[1], identity?.[2]])
  return useSyncExternalStore(useCallback((l) => client.getQueryCache().subscribe(l), [client]), find, find)
}

function markOf(card: DeploymentCard): PlaceMarkRef {
  return { kind: card.thing.kind, image: card.thing.image, framework: card.thing.framework }
}

/**
 * A project borrows one app's logo. The overview orders cards by what
 * needs attention, so pick by id: the logo stays put as days change.
 */
function projectMark(cards: DeploymentCard[]): PlaceMarkRef {
  const byId = [...cards].sort((x, y) => (x.thing.id < y.thing.id ? -1 : x.thing.id > y.thing.id ? 1 : 0))
  return markOf(byId.find((card) => card.thing.kind === 'app' || card.thing.kind === 'worker') ?? byId[0])
}

/** The pages that belong to one thing, so opening them counts as opening it. */
function homes(card: DeploymentCard): string[] {
  const { kind, id } = card.thing
  // A private machine and list-page kinds have no page of their own.
  if (card.restricted || !['app', 'worker', 'sandbox', 'postgres', 'redis'].includes(kind)) return []
  const own = target(card)
  return kind === 'app' || kind === 'worker' ? [own, `/deployments/sandboxes/${encodeURIComponent(id)}`] : [own]
}

/** The place a pathname opens, if it is one of the cards' things or projects. */
export function placeFor(pathname: string, cards: DeploymentCard[]): Place | undefined {
  for (const card of cards) {
    for (const home of homes(card)) {
      if (pathname !== home && !pathname.startsWith(home + '/')) continue
      const rest = pathname.slice(home.length + 1).split('/')[0]
      return { kind: card.thing.kind, id: card.thing.id, name: card.thing.name, to: target(card), suffix: SUFFIX[rest], mark: markOf(card) }
    }
  }
  const slug = pathname.match(/^\/hosting\/([^/]+)(?:\/|$)/)?.[1]
  if (!slug || slug === 'apps' || slug === 'databases') return undefined
  const inProject = cards.filter((card) => card.thing.project && encodeURIComponent(card.thing.project.slug) === slug)
  const project = inProject[0]?.thing.project
  if (!project) return undefined
  return { kind: 'project', id: project.id, name: project.name, to: `/hosting/${slug}/production`, mark: projectMark(inProject) }
}

/** Records a recent whenever the console opens a page that belongs to a thing on the entry. */
export function RecentRecorder({ pathname }: { pathname: string }) {
  const identity = useHostingIdentity()
  const overview = useCachedOverview()
  useEffect(() => {
    if (!identity?.[2] || !overview) return
    const place = placeFor(pathname, overview.cards)
    if (place) recordRecent(identity, place)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname, overview, identity?.[0], identity?.[1], identity?.[2]])
  return null
}

export type ShownPlace = Place & { tone?: Tone }

/** A place's attention dot: the worst chip tone among its cards. */
function toneOf(place: Place, cards: DeploymentCard[]): Tone {
  const mine = place.kind === 'project'
    ? cards.filter((card) => card.thing.project?.id === place.id)
    : cards.filter((card) => card.thing.kind === place.kind && card.thing.id === place.id)
  const tones = mine.map((card) => (card.group === 'needs_you' ? 'bad' : chip(card)?.tone))
  return tones.includes('bad') ? 'bad' : tones.includes('warn') ? 'warn' : undefined
}

/**
 * Pinned and Recent as the sidebar draws them. A starred project the
 * store has no name for yet takes it from the entry's cards; one with no
 * name anywhere is left out rather than shown as an id.
 */
export function usePlaces(): { ready: boolean; pins: ShownPlace[]; recents: ShownPlace[] } {
  const identity = useHostingIdentity()
  const key = identity?.[2] ? storageKey(identity) : ''
  const stored = useSyncExternalStore(subscribe, () => (key ? read(key) : EMPTY), () => EMPTY)
  const favourites = useSyncExternalStore(subscribe, () => (key && identity ? favouritesSnapshot(identity) : NONE), () => NONE)
  const overview = useCachedOverview()
  const cards = overview?.cards ?? []
  const pins: Place[] = []
  const learned: Place[] = []
  for (const id of favourites) {
    const kept = stored.pins.find((p) => p.kind === 'project' && p.id === id)
    const card = cards.find((c) => c.thing.project?.id === id)
    if (card?.thing.project) {
      // The overview names the project; keep that so every page can draw it.
      const place: Place = { kind: 'project', id, name: card.thing.project.name, to: `/hosting/${encodeURIComponent(card.thing.project.slug)}/production`, mark: projectMark(cards.filter((c) => c.thing.project?.id === id)) }
      pins.push(place)
      if (!kept || JSON.stringify(kept) !== JSON.stringify(place)) learned.push(place)
    } else if (kept) {
      pins.push(kept)
    }
  }
  const learnedKey = learned.length ? JSON.stringify(learned) : ''
  useEffect(() => {
    if (key && learnedKey) learnPins(key, JSON.parse(learnedKey) as Place[])
  }, [key, learnedKey])
  // Things pinned in a later phase come after the starred projects.
  for (const p of stored.pins) if (p.kind !== 'project') pins.push(p)
  const shown = (p: Place): ShownPlace => ({ ...p, tone: toneOf(p, cards) })
  return { ready: !!key, pins: pins.slice(0, PINS_MAX).map(shown), recents: stored.recents.map(shown) }
}

const EMPTY: Stored = { recents: [], pins: [] }
const NONE: string[] = []
const favouriteCache = new Map<string, { raw: string; ids: string[] }>()

function favouritesSnapshot(identity: readonly unknown[]): string[] {
  const key = favouritesKey(identity)
  const ids = readFavourites(identity)
  const raw = JSON.stringify(ids)
  const hit = favouriteCache.get(key)
  if (hit && hit.raw === raw) return hit.ids
  favouriteCache.set(key, { raw, ids })
  return ids
}

/** Tells the sidebar the project star changed in this tab. */
export function notifyPlaces() {
  listeners.forEach((l) => l())
}
