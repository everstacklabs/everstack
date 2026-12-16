import { describe, expect, it } from 'vitest'
import type { AppDatabase } from '@/server/app-services'
import type { SandboxInstance } from '@/server/sandbox'
import type { AppStatus } from '@/server/sandbox-app'
import type { Site } from '@/server/sites'
import { publicAddress } from '@/lib/hosting-address'
import { appSnapshot, buildMap, needsAttention } from './map-model'

const box = (id: string, state = 'started', labels?: Record<string, string>): SandboxInstance => ({
  id, name: 'Same name', state, labels, status: 'running', sessionId: '', tenantId: 'org',
  backend: 'docker', containerId: '', image: '', createdAt: '', expiresAt: '',
})
const service = (id: string, linked_apps: string[]): AppDatabase =>
  ({ id, name: id, kind: 'postgres', linked_apps, status: 'ready' })
const live: AppStatus = {
  published: true, healthy: true, status: 'live', revision: 2, keep_running: true,
  url: 'https://web.example.test',
}
const app = appSnapshot(live)
const sites = [{ id: 'web', slug: 'docs', status: 'expired' } as Site]

describe('hosting map', () => {
  it('matches only exact visible sandbox IDs and keeps unrelated resources', () => {
    const databases = [service('inventory', ['b', 'b', 'a', 'other']), service('cache', ['a']), service('c', [])]
    const map = buildMap([
      { sandbox: box('a'), app },
      { sandbox: box('b'), app },
      { sandbox: box('web'), app: null },
      { sandbox: box('other'), app: null, failed: true },
    ], databases, sites)
    expect(map.apps.map((item) => item.databases.map((db) => db.id))).toEqual([['inventory', 'cache'], ['inventory']])
    expect(map.sandboxes.map(({ sandbox }) => sandbox.id)).toEqual(['web', 'other'])
    expect(map.sites).toEqual(sites)
    expect(map.databases).toHaveLength(3)
    expect(map.apps[0].host).toBe('web.example.test')
    expect(map.apps[0].preview).toBeUndefined()
  })

  it('keeps only a ready picture for the current public release, even during a later build', () => {
    const current = {
      ...live, active_release: 'live-1',
      preview: { release_id: 'live-1', ready: true, icon: true, url: 'https://private.test' },
    }
    const card = (change: Partial<AppStatus>, state = 'started', labels?: Record<string, string>) =>
      buildMap([{ sandbox: box('a', state, labels), app: appSnapshot({ ...current, ...change }) }], [], []).apps[0]
    const expected = { releaseId: 'live-1', ready: true, icon: true }
    expect(card({}).preview).toEqual(expected)
    expect(card({ pending_release: 'next' }).preview).toEqual(expected)
    expect(JSON.stringify(appSnapshot(current))).not.toContain('private.test')
    expect(card({ active_release: 'next' }).preview).toBeUndefined()
    expect(card({ active_release: undefined }).preview).toBeUndefined()
    expect(card({ preview: { ...current.preview, ready: false } }).preview).toBeUndefined()
    expect(card({ published: false }).preview).toBeUndefined()
    expect(card({ healthy: false }).preview).toBeUndefined()
    // Even a worker without a machine label must ignore a stale preview.
    expect(card({ worker: true }).preview).toBeUndefined()
    expect(card({ worker: true })).toEqual(card({ worker: true, preview: undefined }))
    expect(card({}, 'running', { kind: 'worker' }).preview).toBeUndefined()
    expect(card({}, 'stopped').preview).toBeUndefined()
  })

  it('drops stale app data and reports a failed refresh even for a labelled worker', () => {
    const map = buildMap([
      { sandbox: box('web'), failed: true, app },
      { sandbox: box('jobs', 'running', { kind: 'worker' }), failed: true, app: null },
    ], [], [])
    expect(map.apps).toEqual([])
    expect(map.sandboxes.map(({ sandbox }) => sandbox.id)).toEqual(['web', 'jobs'])
  })

  it('shows explicitly labelled workers without promoting every empty sandbox to an app', () => {
    const empty = appSnapshot({ published: false, revision: 0, keep_running: false })
    const map = buildMap([
      { sandbox: box('a', 'running', { kind: 'worker', framework: 'express' }), app: empty },
      { sandbox: box('b'), app: empty },
    ], [], [])
    expect(map.apps).toHaveLength(1)
    expect(map.apps[0]).toMatchObject({ worker: true, status: 'Running', framework: 'express', host: undefined })
    expect(map.sandboxes[0].sandbox.id).toBe('b')
  })

  it('does not label a deactivated managed worker as running just because the sandbox is up', () => {
    const inactive = appSnapshot({
      published: false, worker: true, revision: 2, keep_running: false,
      history: [{ id: 'previous', state: 'retired', worker: true, port: 0, detail: '', created_at: '' }],
    })
    const map = buildMap([{ sandbox: box('jobs'), app: inactive }], [], [])
    expect(map.apps[0]).toMatchObject({ worker: true, status: 'Unpublished' })
  })

  it.each<[string, Partial<AppStatus>, string]>([
    ['started', { healthy: false }, 'Unhealthy'],
    ['started', { healthy: undefined }, 'Published'],
    ['started', { published: false }, 'Unpublished'],
    ['started', { status: 'unhealthy' }, 'Unhealthy'],
    ['started', { status: 'failed' }, 'Failed'],
    ['started', { pending_release: 'next' }, 'Building'],
    ['started', { status: 'building', published: false }, 'Building'],
    ['stopped', {}, 'Stopped'],
    ['sleeping', {}, 'Sleeping'],
    ['archived', {}, 'Archived'],
    ['error', {}, 'Error'],
  ])('reports the correct status for %s with %j', (state, overrides, expected) => {
    const map = buildMap([{ sandbox: box('a', state), app: appSnapshot({ ...live, ...overrides }) }], [], [])
    expect(map.apps[0].status).toBe(expected)
  })

  it('reports real failures, including a failed candidate with a healthy active release', () => {
    const snapshot = appSnapshot({
      ...live,
      history: [{ id: 'fail', state: 'failed', port: 80, created_at: '', detail: 'private', commit_message: 'Latest change\nprivate', start: 'private' }],
    })
    expect(snapshot?.release?.title).toBe('Latest change')
    expect(JSON.stringify(snapshot)).not.toContain('private')
    const map = buildMap([
      { sandbox: box('a'), app: snapshot },
      { sandbox: box('b', 'error'), app: null },
    ], [{ ...service('db', []), status: 'storage_error' }], sites)
    expect(needsAttention(map).map(({ id }) => id)).toEqual(['a', 'db', 'b', 'docs'])
    expect(map.apps[0].status).toBe('Live')
    expect(needsAttention(buildMap([], [], []))).toEqual([])
  })
})

describe('publicAddress', () => {
  it('accepts gateway HTTPS origins', () => {
    expect(publicAddress('https://app.example.test:8443/')).toEqual({
      href: 'https://app.example.test:8443/', host: 'app.example.test:8443',
    })
  })

  it.each([
    '', undefined, null, {}, 'http://example.test', 'javascript:alert(1)', 'data:text/html,Hi',
    'https:relative', '//example.test', 'https://user:pass@evil.test', 'https://a.test/?token=secret',
    'https://a.test/#data', 'https://a.test/private', 'https://a.test/..', 'https://a.test:99999',
    'https://a.test\n/path', 'https://<img>.example.test', 'https://a.test\\@b.test',
  ])('rejects %j', (url) => expect(publicAddress(url)).toBeUndefined())
})
