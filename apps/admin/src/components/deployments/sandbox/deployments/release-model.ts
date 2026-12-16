/**
 * What a deployment says about itself, worked out from the gateway's
 * release rows: its status, its source in words, how long it took, the
 * steps it went through and what can be done with it. No React here.
 */
import type { AppStatus, Release, ReleaseKind } from '@/server/sandbox-app'
import type { StatusName } from './status'

type AppRefs = Pick<AppStatus, 'active_release' | 'pending_release' | 'worker'>

export function blockedReason(app: AppStatus, running: boolean, redesign = true): string {
  if (!running) return 'Start the sandbox to deploy.'
  if (app.pending_release) return redesign
    ? 'A deployment is in progress. Wait for it to finish before deploying again.'
    : 'A deployment is in progress. Wait for it to finish, or unpublish to cancel it.'
  return ''
}

export function portProblem(port: string, managed: boolean, app: AppStatus): string {
  if (!port) return 'Choose a port.'
  const n = Number(port)
  if (!Number.isInteger(n) || n < 1024 || n > 65535) return 'Ports run from 1024 to 65535.'
  if (n === 8080) return 'Port 8080 is reserved. Choose another.'
  if (managed && app.published && n === app.port) return `Port ${n} is serving the current deployment. Choose an unused one.`
  return ''
}

/** Prefer a familiar app port, skipping the release that is still serving and all detected listeners. */
export function suggestPort(current: number, listeners: readonly { port: number }[]): string {
  const taken = new Set([current, 8080, ...listeners.map((item) => item.port)])
  for (let n = 3000; n <= 65535; n++) if (!taken.has(n)) return String(n)
  for (let n = 1024; n < 3000; n++) if (!taken.has(n)) return String(n)
  return ''
}

/** The release currently active, including private workers. */
export const isCurrent = (release: Release, app: AppRefs): boolean =>
  !!app.active_release && release.id === app.active_release

/** The service type survives deactivation. Older responses may mark only the release. */
export function isWorkerApp(app: AppStatus): boolean {
  const id = app.active_release || app.pending_release
  return app.worker === true || !!app.history?.some((release) => (!id || release.id === id) && release.worker)
}

export function isWorkerRelease(release: Release, app: AppStatus): boolean {
  return release.worker === true || app.worker === true || (isCurrent(release, app) && isWorkerApp(app))
}

/** Pinned rollbacks and variable-only redeploys reuse the recorded service type. */
export function repeatEndpoint(worker: boolean, port: string) {
  return worker ? { worker: true, public: false } as const : { public: true, port: Number(port) } as const
}

/**
 * A release's status as the product names it. The gateway stores queued,
 * building, live, failed and retired, and reports the current release as
 * live or unhealthy; the rest follows from where the release sits:
 *
 *   ready      live and serving traffic
 *   retired    served traffic once, replaced since
 *   cancelled  never went live: unpublished while it was queued or building
 */
export function releaseStatus(release: Release, app: AppRefs): StatusName {
  switch (release.state) {
    case 'queued':
      return 'queued'
    case 'building':
      return 'building'
    case 'failed':
      return 'failed'
    case 'unhealthy':
      return 'unhealthy'
    case 'live':
      return isCurrent(release, app) ? 'ready' : 'retired'
    case 'retired':
      // Releases from before step times were recorded have no finish time either.
      return !release.live_at && release.finished_at ? 'cancelled' : 'retired'
    default:
      return 'stale'
  }
}

export const releaseIsBusy = (release: Release): boolean =>
  release.state === 'queued' || release.state === 'building'

/**
 * The deployment never started because the gateway was checking out too
 * many at once. Nothing is wrong with it: deploying again is the fix.
 */
export const gatewayWasBusy = (release: Release): boolean =>
  release.state === 'failed' && /^too many deployments are running/i.test((release.detail ?? '').trim())

export function releaseKind(release: Release): ReleaseKind {
  return release.kind ?? (release.repo ? 'github' : 'workspace')
}

const KIND_LABEL: Record<ReleaseKind, string> = {
  github: 'GitHub',
  workspace: 'Workspace',
  running_port: 'Running port',
}
export const kindLabel = (kind: ReleaseKind): string => KIND_LABEL[kind]

/** `owner/repo` from the address a release stores. */
export function repoName(repo: string | undefined): string {
  return (repo ?? '')
    .trim()
    .replace(/^https:\/\/github\.com\//, '')
    .replace(/\.git$/, '')
    .replace(/^\/+|\/+$/g, '')
}

export const releaseSha = (release: Release): string => release.commit_sha || release.commit || ''
export const shortSha = (release: Release): string => releaseSha(release).slice(0, 7)

/** The first line of the commit message, when GitHub was asked for it. */
export const commitTitle = (release: Release): string => (release.commit_message ?? '').split('\n')[0].trim()

/** The branch, tag or SHA asked for. `HEAD` is the default branch. */
export function refWords(release: Release): string {
  if (releaseKind(release) !== 'github') return ''
  const ref = (release.ref ?? '').trim()
  return !ref || ref === 'HEAD' ? 'Default branch' : ref
}

/** Where a commit can be read on GitHub. */
export function commitUrl(release: Release): string | undefined {
  const name = repoName(release.repo)
  const sha = releaseSha(release)
  return name && sha ? `https://github.com/${name}/commit/${sha}` : undefined
}

/** "42s", "1m 12s", "2h 3m". */
export function durationWords(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return ''
  const seconds = Math.round(ms / 1000)
  if (seconds < 1) return '<1s'
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

/**
 * How long a deployment took, or has been running so far. A queued one has
 * not started, so it has no duration.
 */
export function releaseDuration(release: Release, now: number): number | undefined {
  if (typeof release.duration_ms === 'number') return release.duration_ms
  if (release.state !== 'building' || !release.started_at) return undefined
  const started = Date.parse(release.started_at)
  return Number.isNaN(started) ? undefined : Math.max(0, now - started)
}

/**
 * Every loaded page as one list, newest first. The first page also carries
 * the current release wherever it sits in time, and refetches can overlap,
 * so rows are keyed by id and put back in order.
 */
export function mergeHistory(pages: readonly (AppStatus | undefined)[]): Release[] {
  const byId = new Map<string, Release>()
  for (const page of pages) for (const release of page?.history ?? []) byId.set(release.id, release)
  return [...byId.values()].sort(
    (a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0),
  )
}

/**
 * A release the gateway can roll back to: a pinned commit that went live
 * and is not the one serving now.
 */
export function canRollBack(release: Release, app: AppRefs): boolean {
  return !!releaseSha(release) && !isCurrent(release, app) && (release.state === 'retired' || release.state === 'live') && releaseStatus(release, app) !== 'cancelled'
}

/** A release whose source can be deployed again: a repository or the workspace, not a port someone started by hand. */
export const canRedeploy = (release: Release): boolean => releaseKind(release) !== 'running_port'

export type ReleaseFilter = 'ready' | 'failed' | 'in_progress' | 'inactive'

export function releaseFilter(status: StatusName): ReleaseFilter {
  if (status === 'ready') return 'ready'
  if (status === 'failed' || status === 'unhealthy' || status === 'error') return 'failed'
  if (status === 'queued' || status === 'building') return 'in_progress'
  return 'inactive'
}

/** The words a row can be found by. */
export function releaseMatches(release: Release, query: string, app?: AppStatus): boolean {
  const term = query.trim().toLowerCase()
  if (!term) return true
  const worker = app && isWorkerRelease(release, app)
  return [releaseSha(release), release.commit_message, release.commit_author, release.ref, repoName(release.repo), release.id, kindLabel(releaseKind(release)), worker ? 'Private worker' : '']
    .some((value) => (value ?? '').toLowerCase().includes(term))
}

export type StepName = 'queued' | 'checkout' | 'build' | 'readiness' | 'live'
export type ReleaseStep = {
  name: StepName
  label: string
  /** The step is part of this kind of deployment (a port publish checks nothing out). */
  applies: boolean
  status: StatusName
  /** When the step began. */
  at?: string
  /** How long it ran, once the next step began. */
  ms?: number
}

const STEP_LABEL: Record<StepName, string> = {
  queued: 'Queued',
  checkout: 'Checkout',
  build: 'Build',
  readiness: 'Readiness check',
  live: 'Live',
}

/**
 * The steps a deployment went through, from the times the gateway records.
 * A step that was not part of this deployment (no repository to check out,
 * no build command) is skipped; the step a failed deployment stopped in is
 * the failed one, and the ones after it never started.
 */
export function releaseSteps(release: Release, app: AppRefs, worker = release.worker || app.worker): ReleaseStep[] {
  const kind = releaseKind(release)
  const status = releaseStatus(release, app)
  const ended = release.finished_at ?? release.live_at
  const stopped = status === 'failed' || status === 'cancelled'
  const times: Record<StepName, string | undefined> = {
    queued: release.queued_at ?? release.created_at,
    checkout: release.checkout_at,
    build: release.build_at,
    readiness: release.readiness_at,
    live: release.live_at,
  }
  const applies: Record<StepName, boolean> = {
    queued: true,
    checkout: kind === 'github',
    build: kind !== 'running_port' && !!(release.build ?? '').trim(),
    readiness: true,
    live: true,
  }
  const order: StepName[] = ['queued', 'checkout', 'build', 'readiness', 'live']
  const reached = order.filter((name) => !!times[name])
  const last = reached[reached.length - 1]
  const span = (from: string | undefined, to: string | undefined) => {
    const a = from ? Date.parse(from) : NaN
    const b = to ? Date.parse(to) : NaN
    return Number.isNaN(a) || Number.isNaN(b) || b < a ? undefined : b - a
  }
  return order.map((name) => {
    const at = times[name]
    const label = name === 'readiness' && worker ? 'Process check' : STEP_LABEL[name]
    const step: ReleaseStep = { name, label, applies: applies[name], status: 'pending', at }
    if (!applies[name]) return { ...step, status: 'skipped' }
    // A step with no time: not reached yet, never reached, or (a release from
    // before step times were recorded) passed without one.
    const untimed: StatusName = stopped ? 'skipped' : releaseIsBusy(release) ? 'pending' : 'succeeded'
    // Going live is a moment, not a wait.
    if (name === 'live') return { ...step, status: at ? 'succeeded' : untimed }
    if (!at) return { ...step, status: untimed }
    const next = reached[reached.indexOf(name) + 1]
    if (name !== last) return { ...step, status: 'succeeded', ms: span(at, times[next]) }
    // The last step reached: still running, or where it stopped.
    if (status === 'failed') return { ...step, status: 'failed', ms: span(at, ended) }
    if (status === 'cancelled') return { ...step, status: 'cancelled', ms: span(at, ended) }
    if (releaseIsBusy(release)) return { ...step, status: name === 'queued' ? 'queued' : 'in_progress' }
    return { ...step, status: 'succeeded', ms: span(at, ended) }
  })
}
