import { when } from '@/components/deployments-live/copy'
import type { Feature, ThingKind } from './scope'
import type { SetupRow } from './parts'

/**
 * What each kind's thing page shows: its slices (each a shared feature at
 * this thing's scope), whether Metrics draws the page's one chart, and its
 * Setup rows. A kind missing here has no thing page in this build; adding
 * one is a row here plus its setup rows.
 *
 * A slice is listed only when its feature has a scoped read today. Traces
 * (phase 6), Issues and Alerts (phase 5) are hidden, not drawn empty.
 */
export type SliceKey = Extract<Feature, 'metrics' | 'logs' | 'activity' | 'usage'>

export type SetupFacts = {
  sandboxId: string
  /** "Medium, 1 vCPU, 1 GB" or undefined until read. */
  size?: string
  /** The release serving it, with when it went live. */
  release?: { id: string; at: string }
  /** The newest release, when it failed and never went live. */
  failed?: { id: string; at: string }
  address?: string
  openSize: () => void
}

export type KindPage = {
  main: SliceKey[]
  side: SliceKey[]
  /** Metrics is the page's one chart; otherwise numbers only. */
  chart: boolean
  setup: (facts: SetupFacts) => SetupRow[]
}

const enc = encodeURIComponent

// Release numbers arrive with the release pages (3b); until then, when it shipped.
const releaseWords = (at: string) => `Shipped ${when(at, new Date())}`

function appSetup(f: SetupFacts): SetupRow[] {
  // Source, Variables and Scale need the build settings routes, which are
  // not on this gateway yet: those rows are hidden, not shown empty.
  const rows: SetupRow[] = []
  const page = (release: { id: string }) => `/hosting/apps/${enc(f.sandboxId)}/releases/${enc(release.id)}`
  if (f.failed) rows.push({ key: 'failed', label: 'Release', value: `Failed ${when(f.failed.at, new Date())}`, to: page(f.failed) })
  if (f.release) rows.push({ key: 'release', label: f.failed ? 'Still serving' : 'Release', value: releaseWords(f.release.at), to: page(f.release) })
  rows.push({ key: 'address', label: 'Address', value: f.address ?? 'None yet', to: `/deployments/sandboxes/${enc(f.sandboxId)}/deployments/domain` })
  rows.push({ key: 'size', label: 'Size', value: f.size ?? 'Checking', onOpen: f.openSize })
  return rows
}

function sandboxSetup(f: SetupFacts): SetupRow[] {
  return [
    { key: 'size', label: 'Size', value: f.size ?? 'Checking', onOpen: f.openSize },
    { key: 'network', label: 'Network', value: 'Ports and traffic', to: `/deployments/sandboxes/${enc(f.sandboxId)}/network` },
    { key: 'automations', label: 'Automations', value: 'Schedules and webhooks', to: `/deployments/sandboxes/${enc(f.sandboxId)}/automations` },
  ]
}

const app: KindPage = { main: ['metrics', 'logs', 'activity'], side: ['usage'], chart: true, setup: appSetup }

export const KIND_PAGES: Partial<Record<ThingKind, KindPage>> = {
  app,
  worker: app,
  sandbox: { main: ['metrics', 'logs', 'activity'], side: ['usage'], chart: false, setup: sandboxSetup },
}

export function kindPage(kind: string): KindPage | undefined {
  return KIND_PAGES[kind as ThingKind]
}

/** Whether a grown slice exists for this kind: anything else is a 404. */
export function kindHasFeature(kind: string, feature: Feature): boolean {
  const page = kindPage(kind)
  return !!page && [...page.main, ...page.side].includes(feature as SliceKey)
}

export const kindWord: Record<ThingKind, string> = {
  app: 'App', worker: 'Worker', sandbox: 'Sandbox', postgres: 'Postgres', redis: 'Redis', function: 'Function', site: 'Site', bucket: 'Bucket',
}
