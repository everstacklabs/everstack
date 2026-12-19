import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { hostingCapabilitiesQuery, rereadSession, useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useDeploymentsAnswered, useDeploymentsPages, useDeploymentsPersonal, useDeploymentsSettled } from '@/lib/hosting-redesign'
import {
  deploymentsPlaces, OtherPersonError, writePlace, type PlaceWrite,
  type DeploymentCard, type DeploymentKind, type DeploymentsOverview, type ServerPlace, type ServerPlaces,
} from '@/server/hosting-deployments'
import { chip, target, thingPage, type Tone } from './copy'
import { projectBase } from '@/components/deployments-pages/scope'
import { projectFace } from './project-face'

/*
 * Pinned and Recent for the sidebar (plan 9.1). Without the
 * deployments_personal capability both live in this browser's local
 * storage, per gateway, organization and person, and a place keeps the
 * name it had when it was opened. With it they live on the server, which
 * names each one with the reader's access every time.
 *
 * The browser's lists are handed to the server once and never deleted: they
 * are what the sidebar shows if the feature is switched off. Until the
 * server confirms an entry it is pending, and drawn after the server's own.
 * A star removed while the feature is off returns when it is turned on
 * again: only this browser's copy was changed, and the server kept its pin.
 *
 * The lists belong to the person the page was drawn for, but a request goes
 * out as whoever the browser is signed in as, and another tab can change
 * that. So the gateway says whose lists it answers, an answer for anyone
 * else is dropped, and each write says who it is for and is refused, with
 * nothing written, for anyone else.
 *
 * A place keeps the address every gateway has. Its new page is drawn over
 * that only while deployments_pages is on, so what was stored before either
 * switch moved still opens after it.
 */

export type PlaceKind = DeploymentKind | 'project'

/** The page inside a thing a recent was opened at: fixed product words only. */
export type PlaceSuffix = 'Logs' | 'Activity' | 'Releases' | 'Metrics' | 'Settings' | 'Files' | 'Terminal' | 'Usage'

export type PlaceMarkRef = { kind: DeploymentKind; image?: string; framework?: string }

export type Place = {
  kind: PlaceKind
  id: string
  name: string
  /** The address every gateway has. */
  to: string
  /** The new page's address, kept where deployments_pages was on. */
  page?: string
  suffix?: PlaceSuffix
  /** The logo to draw; a project borrows one of its apps' (projectFace). */
  mark?: PlaceMarkRef
}

export const PINS_MAX = 12
export const RECENTS_MAX = 8

export const SUFFIX: Record<string, PlaceSuffix> = {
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
    typeof p.name === 'string' && isPath(p.to) && (p.page === undefined || isPath(p.page))
}

/** A path inside the console, never another site. */
function isPath(to: unknown) {
  return typeof to === 'string' && to.startsWith('/') && !to.startsWith('//')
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
  const storage = (e: StorageEvent) => { if (['deployments-places:', 'deployments-places-synced:', 'hosting-favourites:'].some((k) => e.key?.startsWith(k))) listener() }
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
  if (first && same(first, place) && first.suffix === place.suffix && first.name === place.name && first.page === place.page) return
  write(key, { ...now, recents: [place, ...now.recents.filter((p) => !same(p, place))].slice(0, RECENTS_MAX) })
}

/** Stores the names and marks the overview gave starred projects. */
function learnPins(key: string, places: Place[]) {
  const now = read(key)
  const pins = now.pins.map((p) => places.find((q) => same(p, q)) ?? p)
  for (const place of places) if (!pins.some((p) => same(p, place))) pins.push(place)
  write(key, { ...now, pins: pins.slice(0, PINS_MAX) })
}

export type StarredProject = { id: string; slug: string; name: string }

/** A project as a place, opened at the page word given. */
export function projectPlace(project: StarredProject, cards: DeploymentCard[] = [], suffix?: PlaceSuffix): Place {
  return {
    kind: 'project', id: project.id, name: project.name, to: `/hosting/${encodeURIComponent(project.slug)}/production`,
    suffix, mark: projectMark(cards.filter((card) => card.thing.project?.id === project.id)),
  }
}

/** Pins or unpins a project from its star; the star's own id list is kept as it is. */
export function setProjectPin(identity: readonly unknown[], project: StarredProject, pinned: boolean) {
  setPin(identity, projectPlace(project), pinned)
}

/** Pins or unpins a place in this browser. */
function setPin(identity: readonly unknown[], place: Place, pinned: boolean) {
  // Chosen again here: whatever the server was told before is out of date.
  unsettle(identity, refOf('pin', place))
  const key = storageKey(identity)
  const now = read(key)
  const rest = now.pins.filter((p) => !same(p, place))
  write(key, { ...now, pins: pinned ? [...rest, { ...place, suffix: undefined }].slice(0, PINS_MAX) : rest })
}

/** Pins or unpins a thing in this browser; one past the cap is refused, as on the server. */
export function setThingPin(identity: readonly unknown[], place: Place, pinned: boolean): 'ok' | 'full' {
  if (pinned && localPins(identity).filter((p) => !same(p, place)).length >= PINS_MAX) return 'full'
  setPin(identity, place, pinned)
  return 'ok'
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

/** The same logo the project's own page draws, without its picture. */
function projectMark(cards: DeploymentCard[]): PlaceMarkRef | undefined {
  const face = projectFace(cards)
  return face && markOf(face)
}

/** The pages that belong to one thing, so opening them counts as opening it. */
function homes(card: DeploymentCard): string[] {
  const { kind, id } = card.thing
  // A private machine and list-page kinds have no page of their own.
  if (card.restricted || !['app', 'worker', 'sandbox', 'postgres', 'redis'].includes(kind)) return []
  const own = target(card)
  return kind === 'app' || kind === 'worker' ? [own, `/deployments/sandboxes/${encodeURIComponent(id)}`] : [own]
}

/** A thing as a place, with its new page's address where those pages are on. */
export function thingPlace(card: DeploymentCard, pages: boolean, suffix?: PlaceSuffix): Place {
  return {
    kind: card.thing.kind, id: card.thing.id, name: card.thing.name, to: target(card),
    page: pages ? thingPage(card) : undefined, suffix, mark: markOf(card),
  }
}

/**
 * Where a place goes: its new page while those are on, else the address
 * every gateway has. A project's follows from its slug; a thing's needs its
 * project and environment, so the entry's card says it where one is read.
 */
function linkOf(place: Place, pages: boolean, cards: DeploymentCard[] = []): string {
  if (!pages) return place.to
  if (place.kind === 'project') {
    const slug = place.to.match(/^\/hosting\/([^/]+)\//)?.[1]
    return slug ? projectBase(decodeURIComponent(slug), 'production') : place.to
  }
  const card = cards.find((c) => c.thing.kind === place.kind && c.thing.id === place.id)
  return card ? target(card, true) : place.page ?? place.to
}

/** The place one of the addresses every gateway has opens, if it is one of the cards' things or projects. */
export function placeFor(pathname: string, cards: DeploymentCard[], pages = false): Place | undefined {
  for (const card of cards) {
    for (const home of homes(card)) {
      if (pathname !== home && !pathname.startsWith(home + '/')) continue
      const rest = pathname.slice(home.length + 1).split('/')[0]
      return thingPlace(card, pages, SUFFIX[rest])
    }
  }
  const slug = pathname.match(/^\/hosting\/([^/]+)(?:\/|$)/)?.[1]
  if (!slug || slug === 'apps' || slug === 'databases') return undefined
  const inProject = cards.filter((card) => card.thing.project && encodeURIComponent(card.thing.project.slug) === slug)
  const project = inProject[0]?.thing.project
  if (!project) return undefined
  return projectPlace(project, inProject)
}

/** Puts a place first in Recent, wherever this person's lists live. again asks once more. */
function useRecord(place: Place | undefined, again?: unknown) {
  const identity = useHostingIdentity()
  const personal = useDeploymentsPersonal()
  const client = useQueryClient()
  const loaded = useServerPlaces().isSuccess
  // The text stands for the place: a new object for the same one is no opening.
  const opened = place && JSON.stringify(place)
  useEffect(() => {
    if (!identity?.[2] || !opened) return
    const now = JSON.parse(opened) as Place
    if (!personal) recordRecent(identity, now)
    else if (loaded) recordServerRecent(client, identity, now)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [opened, again, personal, loaded, client, identity?.[0], identity?.[1], identity?.[2]])
}

/**
 * Counts a new project or thing page as opening it. Its address names slugs
 * the entry's cards do not carry, so the page itself says what it shows.
 */
export function useOpened(place: Place | undefined) {
  useRecord(place)
}

/**
 * Records a recent whenever the console opens a page that belongs to a
 * thing on the entry. With server lists it also hands this browser's
 * lists to the server, once, before the page being opened.
 */
export function RecentRecorder({ pathname }: { pathname: string }) {
  const identity = useHostingIdentity()
  const overview = useCachedOverview()
  const personal = useDeploymentsPersonal()
  const pages = useDeploymentsPages()
  const client = useQueryClient()
  const server = useServerPlaces()
  const loaded = server.isSuccess
  // Each successful read is a chance to hand over what is still pending.
  useEffect(() => {
    if (personal && loaded && identity?.[2]) void importLocalPlaces(client, identity)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [personal, loaded, server.dataUpdatedAt, client, identity?.[0], identity?.[1], identity?.[2]])
  useRecord(overview && placeFor(pathname, overview.cards, pages), overview)
  return null
}

/* ── Server Pinned and Recent ──────────────────────────────────────────── */

export function placesKey(identity: readonly unknown[] | null | undefined) {
  return ['deployments-places', ...(identity ?? [])] as const
}

const isUnchecked = (lists: ServerPlaces | undefined, p: { kind: string }) =>
  !!lists?.unchecked?.some((kind) => kind === p.kind)

/**
 * A kind the server could not check is missing from its answer, not from the
 * lists: its rows stay as they were last read until an answer that did
 * check it.
 */
function keepUnchecked(now: ServerPlaces, before: ServerPlaces | undefined): ServerPlaces {
  if (!now.unchecked?.length || !before) return now
  const merge = (rows: ServerPlace[], last: ServerPlace[]) => {
    const out = [...rows]
    // Each goes back under the row it was under, if that one is still there.
    let at = 0
    for (const p of last) {
      const i = out.findIndex((q) => placeRef(q) === placeRef(p))
      if (i >= 0) at = i + 1
      else if (isUnchecked(now, p)) out.splice(at++, 0, p)
    }
    return out
  }
  return { ...now, pins: merge(now.pins, before.pins), recents: merge(now.recents, before.recents) }
}

/** The request carries this page's gateway and organization: the identity's own, or it is not sent. */
function sendable(identity: readonly unknown[]): identity is readonly [string, string | null, string] {
  return !!identity[2] && getActiveOrgId() === identity[1] && getApiBaseUrl() === identity[0]
}

/** One write for the person the page was drawn for, or an OtherPersonError and nothing written. */
async function writeFor(client: QueryClient, identity: readonly unknown[], signal: AbortSignal, write: PlaceWrite, p: { kind: PlaceKind; id: string }) {
  if (!sendable(identity)) throw new OtherPersonError()
  try {
    return await writePlace(signal, write, p.kind, p.id, identity[2])
  } catch (error) {
    if (error instanceof OtherPersonError) {
      // What was shown ahead of the answer goes with it: only a read that
      // is this person's fills the lists again.
      rereadSession(client)
      void client.resetQueries({ queryKey: placesKey(identity) })
    }
    throw error
  }
}

/** The person's server lists. Only read with deployments_personal. */
export function useServerPlaces() {
  const personal = useDeploymentsPersonal()
  const identity = useHostingIdentity()
  return useQuery({
    queryKey: placesKey(identity),
    queryFn: async ({ signal, client, queryKey }) => {
      if (!identity || !sendable(identity)) throw new OtherPersonError()
      try {
        const now = await deploymentsPlaces(signal, identity[2])
        return keepUnchecked(now, client.getQueryData<ServerPlaces>(queryKey))
      } catch (error) {
        if (error instanceof OtherPersonError) rereadSession(client)
        throw error
      }
    },
    enabled: personal && !!identity?.[2],
    staleTime: 30_000,
    refetchInterval: 60_000,
    retry: false,
  })
}

/** Page words of recents, by kind and id: fixed product words, never names. */
function pagesKey(identity: readonly unknown[]) {
  return 'deployments-place-pages:' + JSON.stringify(identity)
}

const WORDS = new Set<string>(Object.values(SUFFIX))

function readPages(identity: readonly unknown[]): Record<string, PlaceSuffix> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(pagesKey(identity)) || '{}')
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
    return Object.fromEntries(Object.entries(raw).filter((e): e is [string, PlaceSuffix] => typeof e[1] === 'string' && WORDS.has(e[1])))
  } catch {
    return {}
  }
}

function writePages(identity: readonly unknown[], pages: Record<string, PlaceSuffix>) {
  try { localStorage.setItem(pagesKey(identity), JSON.stringify(pages)) } catch { /* Only the page word is lost. */ }
}

function notePage(identity: readonly unknown[], kind: string, id: string, suffix: PlaceSuffix | undefined) {
  const pages = readPages(identity)
  const ref = kind + '/' + id
  if (pages[ref] === suffix) return
  delete pages[ref]
  // Newest last, so the oldest go first past the bound.
  const kept = Object.entries(pages).slice(-(RECENTS_MAX * 2 - 1))
  writePages(identity, Object.fromEntries(suffix ? [...kept, [ref, suffix]] : kept))
}

/** How many rows each list drew last, to hold their height while loading. */
function shapeKey(identity: readonly unknown[]) {
  return 'deployments-places-shape:' + JSON.stringify(identity)
}

function hasShape(store: string): boolean {
  try {
    return !!store && localStorage.getItem(store) !== null
  } catch {
    return false
  }
}

/** rail is the collapsed rail's count: a recent that is also pinned is one. */
type Hold = { pins: number; recents: number; rail: number }

const NO_HOLD: Hold = { pins: 0, recents: 0, rail: 0 }

function readShape(identity: readonly unknown[]): Hold {
  try {
    const raw = JSON.parse(localStorage.getItem(shapeKey(identity)) || '{}') as Partial<Record<keyof Hold, unknown>>
    const n = (v: unknown, max: number) => (typeof v === 'number' && Number.isInteger(v) ? Math.max(0, Math.min(v, max)) : 0)
    // Pins still pending are drawn past the server's twelve.
    const pins = n(raw.pins, PINS_MAX * 2)
    const recents = n(raw.recents, RECENTS_MAX)
    return { pins, recents, rail: n(raw.rail, pins + recents) }
  } catch {
    return NO_HOLD
  }
}

/** What the collapsed rail draws: each place once. */
export function railPlaces<T extends Pick<Place, 'kind' | 'id'>>(pins: T[], recents: T[]): T[] {
  return [...pins, ...recents.filter((r) => !pins.some((p) => placeRef(p) === placeRef(r)))]
}

function fromServer(p: ServerPlace, suffix?: PlaceSuffix): Place | undefined {
  const mark = p.mark && { kind: p.mark.kind, image: p.mark.image, framework: p.mark.framework }
  if (p.kind === 'project') {
    if (!p.project?.slug) return undefined
    return { ...projectPlace({ id: p.id, slug: p.project.slug, name: p.name }, [], suffix), mark }
  }
  const card: DeploymentCard = { group: 'quiet', thing: { kind: p.kind, id: p.id, name: p.name, project: p.project, environment_id: p.environment_id } }
  return { kind: p.kind, id: p.id, name: p.name, to: target(card), page: p.page ?? thingPage(card), suffix, mark }
}

function toServer(place: Place): ServerPlace {
  const slug = place.kind === 'project' ? place.to.match(/^\/hosting\/([^/]+)\//)?.[1] : undefined
  return {
    kind: place.kind, id: place.id, name: place.name, mark: place.mark,
    // Not known from here to be in no project: the old address still opens it.
    page: place.page ?? place.to,
    project: slug ? { id: place.id, slug: decodeURIComponent(slug), name: place.name } : undefined,
  }
}

/** Changes the cached lists without passing for a read of them. */
function patch(client: QueryClient, key: ReturnType<typeof placesKey>, change: (now: ServerPlaces) => ServerPlaces) {
  const state = client.getQueryState<ServerPlaces>(key)
  if (state?.data) client.setQueryData<ServerPlaces>(key, change(state.data), { updatedAt: state.dataUpdatedAt })
}

const lanes = new Map<string, Promise<unknown>>()

/** One identity's writes go one at a time, so a star and its undo, or an import, cannot cross. */
function inOrder<T>(identity: readonly unknown[], write: () => Promise<T>): Promise<T> {
  const key = storageKey(identity)
  const next = (lanes.get(key) ?? Promise.resolve()).then(write)
  lanes.set(key, next.catch(() => undefined))
  return next
}

/** Puts a place first in the server's Recent, at once on screen, then for real. */
function recordServerRecent(client: QueryClient, identity: readonly unknown[], place: Place) {
  const key = placesKey(identity)
  const first = client.getQueryData<ServerPlaces>(key)?.recents[0]
  if (first && first.kind === place.kind && first.id === place.id && readPages(identity)[place.kind + '/' + place.id] === place.suffix) return
  notePage(identity, place.kind, place.id, place.suffix)
  patch(client, key, (now) => ({ ...now, recents: [toServer(place), ...now.recents.filter((p) => placeRef(p) !== placeRef(place))].slice(0, RECENTS_MAX) }))
  // Kept recents go first, so this one ends on top. A failed write keeps the
  // optimistic row until the next read.
  void (importing.get(storageKey(identity)) ?? Promise.resolve())
    .then(() => inOrder(identity, () => writeFor(client, identity, AbortSignal.timeout(15_000), 'recent', place)))
    .then(() => client.invalidateQueries({ queryKey: key }))
    .catch(() => undefined)
}

export function setServerProjectPin(client: QueryClient, identity: readonly unknown[], project: StarredProject, pinned: boolean) {
  return setServerPin(client, identity, projectPlace(project), pinned)
}

/**
 * Pins or unpins a place on the server from its star. Once the server has
 * it, this browser's copy follows, so switching the feature off keeps it.
 */
export async function setServerPin(client: QueryClient, identity: readonly unknown[], place: Place, pinned: boolean) {
  const key = placesKey(identity)
  patch(client, key, (now) => {
    const rest = now.pins.filter((p) => placeRef(p) !== placeRef(place))
    // Past the cap there is nothing to show early: the server decides.
    if (pinned && rest.length >= PINS_MAX) return now
    return { ...now, pins: pinned ? [...rest, toServer(place)] : rest }
  })
  try {
    return await inOrder(identity, async () => {
      const answer = await writeFor(client, identity, AbortSignal.timeout(15_000), pinned ? 'pin' : 'unpin', place)
      if (answer === 'ok') {
        if (place.kind === 'project') {
          const stars = readFavourites(identity).filter((id) => id !== place.id)
          try {
            localStorage.setItem(favouritesKey(identity), JSON.stringify(pinned ? [...stars, place.id] : stars))
          } catch { /* Only the copy for a switch-off is missed. */ }
        }
        setPin(identity, place, pinned)
        settle(identity, [refOf('pin', place)])
      }
      return answer
    })
  } finally {
    await client.invalidateQueries({ queryKey: key })
  }
}

/* ── The one-time import ───────────────────────────────────────────────── */

/** A machine changes kind as it becomes an app; it stays the same place. */
function placeRef(p: { kind: string; id: string }) {
  const family = ['app', 'worker', 'sandbox'].includes(p.kind) ? 'machine' : ['postgres', 'redis'].includes(p.kind) ? 'service' : p.kind
  return family + '/' + p.id
}

const refOf = (list: 'pin' | 'recent', p: { kind: string; id: string }) => list + ':' + placeRef(p)

/**
 * The entries of this browser's lists the server has confirmed. One that is
 * here is never sent again, so a pin removed on the server stays removed.
 */
function syncedKey(identity: readonly unknown[]) {
  return 'deployments-places-synced:' + JSON.stringify(identity)
}

/**
 * The confirmed entries this browser refused to store (its storage is full
 * or off), by syncedKey. They count until the page is loaded again: without
 * them every read would send the same entries, and bring back an unpin.
 */
const unstored = new Map<string, Set<string>>()

function readSynced(identity: readonly unknown[]): Set<string> {
  const key = syncedKey(identity)
  const held = unstored.get(key) ?? []
  try {
    const refs: unknown = JSON.parse(localStorage.getItem(key) || '[]')
    return new Set([...(Array.isArray(refs) ? refs.filter((r): r is string => typeof r === 'string') : []), ...held])
  } catch {
    return new Set(held)
  }
}

/** Stores the whole set, or holds it for this page load when refused. */
function writeSynced(identity: readonly unknown[], refs: string[]) {
  const key = syncedKey(identity)
  try {
    localStorage.setItem(key, JSON.stringify(refs))
    unstored.delete(key)
  } catch {
    unstored.set(key, new Set(refs))
  }
}

/** This browser's pins as the sidebar lists them: stars, then other things. */
function localPins(identity: readonly unknown[]): { kind: PlaceKind; id: string }[] {
  return [
    ...readFavourites(identity).map((id) => ({ kind: 'project' as const, id })),
    ...read(storageKey(identity)).pins.filter((p) => p.kind !== 'project'),
  ]
}

function settle(identity: readonly unknown[], refs: string[]) {
  const synced = readSynced(identity)
  // Only what the browser still lists needs an entry, which bounds it.
  const listed = new Set([
    ...localPins(identity).map((p) => refOf('pin', p)),
    ...read(storageKey(identity)).recents.map((p) => refOf('recent', p)),
  ])
  const next = [...new Set([...synced, ...refs])].filter((r) => listed.has(r))
  if (next.length === synced.size && next.every((r) => synced.has(r))) return
  writeSynced(identity, next)
  listeners.forEach((l) => l())
}

function unsettle(identity: readonly unknown[], ref: string) {
  const synced = readSynced(identity)
  if (synced.delete(ref)) writeSynced(identity, [...synced])
}

/** Runs per page load that sent a write or failed; then the next load tries. */
const IMPORT_TRIES = 5
const importing = new Map<string, Promise<void>>()
const tries = new Map<string, number>()
/** Refused as gone on this load, with the feature confirmed on. */
const refused = new Map<string, Set<string>>()

/** Starts over, as a page load does. */
export function forgetImports() {
  importing.clear()
  tries.clear()
  refused.clear()
  lanes.clear()
  cache.clear()
  unstored.clear()
}

/**
 * Hands this browser's Pinned and Recent to the server, after a successful
 * read of its lists. Nothing here is deleted: an entry the server stored, or
 * already lists, is noted as confirmed, and everything else (gone, full, or
 * an error) stays pending, stays on screen and is offered again later.
 *
 * The read it starts from is this person's, as each of its writes is, or it
 * is refused and the run ends.
 */
export function importLocalPlaces(client: QueryClient, identity: readonly unknown[]): Promise<void> {
  const key = storageKey(identity)
  const running = importing.get(key)
  if (running) return running
  const lists = client.getQueryData<ServerPlaces>(placesKey(identity))
  // Drops the notes on entries this browser no longer lists.
  settle(identity, [])
  const gone = refused.get(key) ?? new Set<string>()
  refused.set(key, gone)
  const waiting = (list: 'pin' | 'recent', p: { kind: string; id: string }) => {
    const ref = refOf(list, p)
    return !gone.has(ref) && !readSynced(identity).has(ref)
  }
  // Nothing is decided about a kind the server could not check: not sent, not
  // confirmed, even by a row kept from an earlier answer.
  const listed = new Set([
    ...(lists?.pins ?? []).filter((p) => !isUnchecked(lists, p)).map((p) => refOf('pin', p)),
    ...(lists?.recents ?? []).filter((p) => !isUnchecked(lists, p)).map((p) => refOf('recent', p)),
  ])
  const open = (list: 'pin' | 'recent', rows: { kind: PlaceKind; id: string }[]) =>
    rows.filter((p) => waiting(list, p) && !isUnchecked(lists, p))
  const openPins = open('pin', localPins(identity))
  const openRecents = open('recent', read(key).recents)
  const found = [...openPins.map((p) => refOf('pin', p)), ...openRecents.map((p) => refOf('recent', p))].filter((r) => listed.has(r))
  // Out of tries, nothing more is sent. With no room on the server there is
  // no point in asking for a pin.
  const spent = (tries.get(key) ?? 0) >= IMPORT_TRIES
  const pins = spent || (lists?.pins.length ?? 0) >= PINS_MAX ? [] : openPins.filter((p) => !listed.has(refOf('pin', p)))
  const recents = spent ? [] : openRecents.filter((p) => !listed.has(refOf('recent', p)))
  if (!found.length && !pins.length && !recents.length) return Promise.resolve()

  const signal = AbortSignal.timeout(30_000)
  let confirmed = false
  // Every run that sends a write counts, whatever comes of it, so nothing
  // that goes wrong after the answer can make the import repeat for ever.
  let counted = false
  const count = () => {
    if (!counted) tries.set(key, (tries.get(key) ?? 0) + 1)
    counted = true
  }
  /** Sends one entry, unless it needs it no more. */
  const send = (list: 'pin' | 'recent', write: PlaceWrite, p: { kind: PlaceKind; id: string }) => inOrder(identity, async () => {
    const still = list === 'pin' ? localPins(identity) : read(key).recents
    // Unstarred, or confirmed by another tab, while this was waiting.
    if (!waiting(list, p) || !still.some((q) => placeRef(q) === placeRef(p))) return 'ok'
    count()
    const answer = await writeFor(client, identity, signal, write, p)
    if (answer === 'ok') {
      // On screen from the server's side before it stops being pending.
      const kept = read(key)[list === 'pin' ? 'pins' : 'recents'].find((q) => placeRef(q) === placeRef(p))
      const place = kept ? toServer(kept) : { kind: p.kind, id: p.id, name: '' }
      patch(client, placesKey(identity), (now) => {
        const rows = list === 'pin' ? now.pins : now.recents
        if (rows.some((q) => placeRef(q) === placeRef(p))) return now
        return list === 'pin' ? { ...now, pins: [...rows, place] } : { ...now, recents: [...rows, place].slice(0, RECENTS_MAX) }
      })
      if (kept && list === 'recent') notePage(identity, p.kind, p.id, kept.suffix)
      settle(identity, [refOf(list, p)])
    } else if (answer === 'gone') {
      // Only the feature itself may say so: switched off, every thing is a 404.
      if (!confirmed) {
        const caps = await client.fetchQuery({ ...hostingCapabilitiesQuery(identity as ReturnType<typeof useHostingIdentity>), staleTime: 0 })
        if (caps.feature?.('deployments_personal') !== true) throw new Error('Pinned and Recent are not on the server here.')
        confirmed = true
      }
      gone.add(refOf(list, p))
    }
    return answer
  })
  const run = (async () => {
    try {
      settle(identity, found)
      for (const p of pins) if ((await send('pin', 'pin', p)) === 'full') break
      // Newest first: each one goes under the last.
      for (const p of recents) await send('recent', 'older', p)
    } catch {
      count()
      return
    }
    if (counted) await client.invalidateQueries({ queryKey: placesKey(identity) })
  })().finally(() => importing.delete(key))
  importing.set(key, run)
  return run
}

const NO_REFS = '[]'

/** This browser's entries the server has not confirmed, as the server lists stand. */
function usePending() {
  const identity = useHostingIdentity()
  // The text is the snapshot: it changes exactly when the set does.
  useSyncExternalStore(subscribe, () => (identity?.[2] ? JSON.stringify([...readSynced(identity)]) : NO_REFS), () => NO_REFS)
  return (list: 'pin' | 'recent', lists: ServerPlaces) => {
    const synced = identity?.[2] ? readSynced(identity) : new Set<string>()
    const listed = new Set((list === 'pin' ? lists.pins : lists.recents).map((p) => refOf(list, p)))
    return (p: { kind: string; id: string }) => !synced.has(refOf(list, p)) && !listed.has(refOf(list, p))
  }
}

/**
 * The starred projects with server Pinned: the server's, and this browser's
 * until the server has them. Without the server's answer, the browser's.
 * undefined without the feature, where the star keeps its own list.
 */
export function useProjectStars(): Set<string> | undefined {
  const personal = useDeploymentsPersonal()
  const identity = useHostingIdentity()
  const server = useServerPlaces()
  const pending = usePending()
  const stars = useSyncExternalStore(subscribe, () => (identity?.[2] ? favouritesSnapshot(identity) : NONE), () => NONE)
  if (!personal || !identity?.[2]) return undefined
  if (!server.data) return new Set(stars)
  const waiting = pending('pin', server.data)
  return new Set([
    ...server.data.pins.filter((p) => p.kind === 'project').map((p) => p.id),
    ...stars.filter((id) => waiting({ kind: 'project', id })),
  ])
}

/** Whether a thing is pinned, wherever this person's lists live. */
export function useThingPinned(place: Pick<Place, 'kind' | 'id'>): boolean {
  const personal = useDeploymentsPersonal()
  const server = useServerPlaces()
  const pending = usePending()
  const identity = useHostingIdentity()
  const key = identity?.[2] ? storageKey(identity) : ''
  const here = useSyncExternalStore(subscribe, () => (key ? read(key) : EMPTY), () => EMPTY).pins.some((p) => placeRef(p) === placeRef(place))
  if (!personal || !server.data) return here
  return server.data.pins.some((p) => placeRef(p) === placeRef(place)) || (here && pending('pin', server.data)(place))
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
export function usePlaces(): { ready: boolean; hold?: Hold; pins: ShownPlace[]; recents: ShownPlace[] } {
  const personal = useDeploymentsPersonal()
  const settled = useDeploymentsSettled()
  const answered = useDeploymentsAnswered()
  const identity = useHostingIdentity()
  const local = useLocalPlaces()
  const server = useServerPlaces()
  const pending = usePending()
  const pages = useDeploymentsPages()
  const cards = useCachedOverview()?.cards ?? []
  const shapeStore = identity?.[2] ? shapeKey(identity) : ''
  const data = personal && identity ? server.data : undefined
  const shown = (p: Place): ShownPlace => ({ ...p, to: linkOf(p, pages), tone: toneOf(p, cards) })
  let pins: ShownPlace[] = []
  let recents: ShownPlace[] = []
  if (data && identity) {
    const pages = readPages(identity)
    // The server's first, then what this browser still has to hand over.
    pins = [...data.pins.flatMap((p) => fromServer(p) ?? []).map(shown), ...local.pins.filter(pending('pin', data))]
    recents = [
      ...data.recents.flatMap((p) => fromServer(p, pages[p.kind + '/' + p.id]) ?? []).map(shown),
      ...local.recents.filter(pending('recent', data)),
    ].slice(0, RECENTS_MAX)
  }
  const shape = data ? JSON.stringify({ pins: pins.length, recents: recents.length, rail: railPlaces(pins, recents).length }) : ''
  useEffect(() => {
    if (!shape || !shapeStore) return
    try { localStorage.setItem(shapeStore, shape) } catch { /* Only the loading height is lost. */ }
  }, [shape, shapeStore])
  // A shape is only kept while the lists live on the server: once the
  // capability is confirmed off, drop it so a later load draws at once.
  useEffect(() => {
    if (!settled || !answered || personal || !shapeStore) return
    try { localStorage.removeItem(shapeStore) } catch { /* Nothing to drop. */ }
  }, [settled, answered, personal, shapeStore])
  if (data) return { ready: true, pins, recents }
  // A browser that last drew the server's lists holds their height until
  // they, or the answer that they are off, arrive. One that never has draws
  // its own lists, which the server's then take over in place.
  const waiting = personal ? !server.isError && server.fetchStatus !== 'paused' : !settled
  if (waiting && identity && hasShape(shapeStore)) return { ready: true, hold: readShape(identity), pins: [], recents: [] }
  // A failed read, or no network, shows what this browser still has.
  return local
}

/** Today's browser-storage lists, exactly as without the capability. */
function useLocalPlaces(): { ready: boolean; pins: ShownPlace[]; recents: ShownPlace[] } {
  const identity = useHostingIdentity()
  const pages = useDeploymentsPages()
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
      const place = projectPlace(card.thing.project, cards)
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
  const shown = (p: Place): ShownPlace => ({ ...p, to: linkOf(p, pages, cards), tone: toneOf(p, cards) })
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
