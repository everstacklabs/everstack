import { expect, it } from 'vitest'
import type { Release } from '@/server/sandbox-app'
import {
  canRedeploy,
  canRollBack,
  durationWords,
  mergeHistory,
  refWords,
  releaseDuration,
  releaseFilter,
  releaseMatches,
  releaseStatus,
  releaseSteps,
  repoName,
} from './release-model'

const at = (seconds: number) => new Date(Date.UTC(2026, 11, 13, 10, 0, seconds)).toISOString()

function release(over: Partial<Release> = {}): Release {
  return { id: 'r1', state: 'live', detail: '', kind: 'github', repo: 'https://github.com/acme/site', ref: 'main', port: 3000, created_at: at(0), ...over }
}

const app = { active_release: 'r1', pending_release: undefined }

it('names a release by where it sits, not only by its stored state', () => {
  expect(releaseStatus(release(), app)).toBe('ready')
  expect(releaseStatus(release({ state: 'unhealthy' }), app)).toBe('unhealthy')
  // Live once, replaced since.
  expect(releaseStatus(release({ id: 'r0' }), app)).toBe('retired')
  expect(releaseStatus(release({ id: 'r0', state: 'retired', live_at: at(40), finished_at: at(40) }), app)).toBe('retired')
  // Unpublished while it was still building: it never went live.
  expect(releaseStatus(release({ id: 'r0', state: 'retired', finished_at: at(20) }), app)).toBe('cancelled')
  // A release from before step times were recorded is not called cancelled.
  expect(releaseStatus(release({ id: 'r0', state: 'retired' }), app)).toBe('retired')
  expect(releaseStatus(release({ id: 'r2', state: 'queued' }), { ...app, pending_release: 'r2' })).toBe('queued')
  expect(releaseStatus(release({ id: 'r2', state: 'building' }), { ...app, pending_release: 'r2' })).toBe('building')
  expect(releaseStatus(release({ id: 'r3', state: 'failed' }), app)).toBe('failed')
})

it('puts every loaded page in one list, newest first, each release once', () => {
  const first = { published: true, revision: 1, keep_running: true, history: [release({ id: 'c', created_at: at(30) }), release({ id: 'b', created_at: at(20) }), release({ id: 'old-current', created_at: at(1) })] }
  const second = { published: true, revision: 1, keep_running: true, history: [release({ id: 'b', created_at: at(20), state: 'failed' as const }), release({ id: 'a', created_at: at(10) })] }
  expect(mergeHistory([first, second]).map((item) => item.id)).toEqual(['c', 'b', 'a', 'old-current'])
  // The later page's copy of a row wins.
  expect(mergeHistory([first, second]).find((item) => item.id === 'b')?.state).toBe('failed')
  expect(mergeHistory([undefined])).toEqual([])
})

it('says durations the way people read them, and counts a running build', () => {
  expect([400, 42_000, 72_000, 7_380_000].map(durationWords)).toEqual(['<1s', '42s', '1m 12s', '2h 3m'])
  expect(durationWords(undefined)).toBe('')
  expect(releaseDuration(release({ duration_ms: 5000 }), Date.parse(at(99)))).toBe(5000)
  expect(releaseDuration(release({ state: 'building', started_at: at(10) }), Date.parse(at(25)))).toBe(15_000)
  // Queued: nothing has started, so there is nothing to time.
  expect(releaseDuration(release({ state: 'queued' }), Date.parse(at(25)))).toBeUndefined()
})

it('offers rollback only for a pinned commit that went live and is not serving now', () => {
  const old = release({ id: 'r0', state: 'retired', commit_sha: 'a'.repeat(40), live_at: at(5), finished_at: at(5) })
  expect(canRollBack(old, app)).toBe(true)
  expect(canRollBack(release({ commit_sha: 'a'.repeat(40) }), app)).toBe(false) // the current one
  expect(canRollBack({ ...old, commit_sha: undefined }, app)).toBe(false) // nothing pinned
  expect(canRollBack({ ...old, state: 'failed' }, app)).toBe(false)
  expect(canRollBack({ ...old, live_at: undefined }, app)).toBe(false) // cancelled before it went live
  expect(canRedeploy(old)).toBe(true)
  expect(canRedeploy(release({ kind: 'running_port' }))).toBe(false)
})

it('reads the source in words', () => {
  expect(repoName('https://github.com/acme/site.git')).toBe('acme/site')
  expect(refWords(release({ ref: 'HEAD' }))).toBe('Default branch')
  expect(refWords(release({ ref: 'feat/x' }))).toBe('feat/x')
  expect(refWords(release({ kind: 'workspace', repo: undefined }))).toBe('')
  expect(releaseMatches(release({ commit_message: 'Fix the checkout total' }), 'CHECKOUT')).toBe(true)
  expect(releaseMatches(release(), 'nothing-like-this')).toBe(false)
  expect(['ready', 'failed', 'unhealthy', 'building', 'retired', 'cancelled'].map((name) => releaseFilter(name as never))).toEqual(['ready', 'failed', 'failed', 'in_progress', 'inactive', 'inactive'])
})

it('lays out the steps a deployment went through', () => {
  const live = release({ build: 'npm run build', queued_at: at(0), started_at: at(2), checkout_at: at(2), build_at: at(6), readiness_at: at(30), live_at: at(34), finished_at: at(34) })
  expect(releaseSteps(live, app).map((step) => [step.name, step.status, step.ms])).toEqual([
    ['queued', 'succeeded', 2000],
    ['checkout', 'succeeded', 4000],
    ['build', 'succeeded', 24_000],
    ['readiness', 'succeeded', 4000],
    ['live', 'succeeded', undefined],
  ])

  // Stopped in the build: that step failed, the rest were never reached.
  const failed = release({ id: 'r9', state: 'failed', build: 'npm run build', queued_at: at(0), checkout_at: at(2), build_at: at(6), finished_at: at(16) })
  expect(releaseSteps(failed, app).map((step) => step.status)).toEqual(['succeeded', 'succeeded', 'failed', 'skipped', 'skipped'])

  // Still building: the step in hand is in progress, later ones are pending.
  const building = release({ id: 'r8', state: 'building', build: 'npm run build', queued_at: at(0), checkout_at: at(2), build_at: at(6) })
  expect(releaseSteps(building, { ...app, pending_release: 'r8' }).map((step) => step.status)).toEqual(['succeeded', 'succeeded', 'in_progress', 'pending', 'pending'])

  // A port someone started by hand has nothing to check out or build.
  const port = release({ kind: 'running_port', repo: undefined, queued_at: at(0), readiness_at: at(0), live_at: at(1), finished_at: at(1) })
  expect(releaseSteps(port, app).map((step) => [step.name, step.status, step.applies])).toEqual([
    ['queued', 'succeeded', true],
    ['checkout', 'skipped', false],
    ['build', 'skipped', false],
    ['readiness', 'succeeded', true],
    ['live', 'succeeded', true],
  ])
})
