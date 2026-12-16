// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { listGitHubBranches, listGitHubInstallations, listGitHubRepositories } from '@/server/github'
import type { Environment, Project } from '@/server/hosting-projects'
import { newProgress, reconcileProgress, startResources, type StartPlan } from './start-create'
import { githubLink } from './start-options'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))
const scope = ['https://gateway.example.test', 'org', 'person'] as const
const project: Project = { slug: 'shop', production_id: 'prod', name: 'Shop', id: 'shop-id', revision: 1 }
const environment: Environment = {
  id: 'prod', kind: 'production', slug: 'production', project, truncated: false, links: [],
  components: [{ id: 'web', sandbox_id: 'web-box', name: 'Web', slug: 'web', kind: 'app', placement: 'placed',
    app: { serving_release: 'live', healthy: true, ready: 1, targets: 1 } }],
}
const projects = '/v1/hosting/projects'
const production = projects + '/shop/environments/production'
const placements = projects + '/shop-id/environments/prod/placements'
const stores = '/v1/sandbox/app-services'
const rpc = '/everstack.agents.v1.AgentsService/'
const app = '/v1/sandbox/instances/web-box/app'
const fresh = '/v1/sandbox/instances/new-box/app'
const machine = { name: 'Shop', templateId: 'tpl-node', networkMode: 'allow', cpuLimit: 1, memoryMb: 1024, diskMb: 20480 }
const source = {
  repo: { fullName: 'owner/shop', private: true, installationId: 85 },
  branch: 'main', start: 'npm start', build: 'npm run build', port: 3000,
  entries: [{ name: 'MODE', value: 'test', secret: true }],
} satisfies NonNullable<StartPlan['source']>
const postgres = { name: 'shop-db', kind: 'postgres' } as const
const redis = { name: 'shop-redis', kind: 'redis' } as const
const connect = [{ id: 'web-box', name: 'Web', release: 'live', worker: false }]
const response = (data: unknown, status = 200) => Response.json(data, { status })

beforeEach(() => setActiveOrgId(scope[1]))
afterEach(() => {
  vi.unstubAllGlobals()
  setActiveOrgId(null)
})

function gateway(override?: (path: string, method: string) => Response | undefined) {
  const writes: { path: string; body: unknown }[] = []
  const snapshot = structuredClone(environment)
  const services: unknown[] = []
  const fetch = vi.fn(async (url: string, init: RequestInit) => {
    const { origin, pathname, search } = new URL(url)
    expect(origin).toBe(scope[0])
    expect(new Headers(init.headers).get('x-org-id')).toBe(scope[1])
    expect(init.credentials).toBe('include')
    expect(init.signal).toBeTruthy()
    const path = pathname + search
    const method = init.method || 'GET'
    const body = init.body && JSON.parse(String(init.body))
    if (method === 'POST' && path !== rpc + 'GetSandboxInstance') writes.push({ path, body })
    const explicit = override?.(path, method)
    if (explicit) return explicit
    if (path === projects && method === 'POST') return response(project)
    if (path === production && method === 'GET') return response(snapshot)
    if (path === rpc + 'CreateSandbox') return response({ id: 'new-box' })
    if (path === rpc + 'GetSandboxInstance') {
      expect(body).toEqual({ tenantId: scope[1], sandboxId: 'new-box' })
      return response({ instance: { id: 'new-box', lifecycleState: 'running', status: 'SANDBOX_STATUS_RUNNING' } })
    }
    if (path === placements) {
      expect(body.revision).toBe(snapshot.project.revision)
      const kind = body.sandbox_id ? 'sandbox' : (services[0] as { kind: 'postgres' | 'redis' }).kind
      snapshot.components.push({
        ...body, kind, id: body.slug, placement: 'placed', database_status: body.service_id ? 'ready' : undefined,
      })
      return response({ kind, component_id: body.slug, revision: ++snapshot.project.revision })
    }
    if (path === stores && method === 'GET') {
      return response({ services, can_link: true, can_provision: true, storage_gib: 1, limit: 4 })
    }
    if (path === stores && method === 'POST') {
      const db = { ...body, id: 'db', status: 'ready', linked_apps: [], credentials: 'never-send-this' }
      services.push(db)
      return response(db)
    }
    if (path === app + '?capabilities=1' || path === fresh + '?capabilities=1') {
      return response({ enabled: true, managed_releases: true, private_repo_deploy: true, variables: true, app_services: true })
    }
    if (path === app + '/variables') return response({ version: 'v8', variables: [{ name: 'OTHER', secret: true }] })
    if (path === app && method === 'GET') {
      return response({ published: true, active_release: 'live', port: 3000, history: [{ kind: 'github', id: 'live', state: 'live' }] })
    }
    if ((path === app || path === fresh) && method === 'POST') return response({ published: false, pending_release: 'r1' })
    throw new Error('Unexpected request ' + method + ' ' + path)
  })
  vi.stubGlobal('fetch', fetch)
  return { writes, fetch, snapshot }
}

const run = (plan: StartPlan, progress = newProgress(environment), fingerprint?: string) =>
  startResources(plan, progress, scope, new AbortController().signal, () => {}, fingerprint)

it('does not send a stale installation or repository to another organization', async () => {
  const { fetch } = gateway()
  const signal = new AbortController().signal
  setActiveOrgId('next-org')
  await expect(listGitHubInstallations(scope[1], signal)).rejects.toThrow(/context changed/)
  await expect(listGitHubRepositories(scope[1], 85, { query: 'private' }, signal)).rejects.toThrow(/context changed/)
  await expect(listGitHubBranches(scope[1], 85, 'owner', 'private', {}, signal)).rejects.toThrow(/context changed/)
  expect(fetch).not.toHaveBeenCalled()
})

it('creates and places a clean sandbox before the first private GitHub release and links only a service ID', async () => {
  const { writes } = gateway()
  const progress = newProgress()
  const result = await run({ name: 'Shop', machine, source, database: postgres, connect: [] }, progress)
  expect(result).toEqual({ ...project, revision: 3 })
  expect(writes).toEqual([
    { path: projects, body: { name: 'Shop' } },
    { path: rpc + 'CreateSandbox', body: { ...machine, requestId: progress.requestId } },
    { path: placements, body: { sandbox_id: 'new-box', revision: 1, slug: 'shop', name: 'Shop' } },
    { path: stores, body: postgres },
    { path: placements, body: { service_id: 'db', revision: 2, slug: 'shop-db', name: 'shop-db' } },
    { path: fresh, body: {
      public: true, port: 3000, health_path: '/', keep_running: true,
      source: { repo: source.repo.fullName, installation_id: 85, ref: 'main', build: source.build, start: source.start },
      variables: { version: '', set: [...source.entries, { name: 'DATABASE_URL', secret: true, service_id: 'db' }] },
    } },
  ])
  expect(progress.releases.get('new-box')).toBe('r1')
})

it('omits installation, variable and database fields for a public URL with no variables', async () => {
  const { writes } = gateway()
  const repo = { ...source.repo, private: false }
  await run({ name: 'Shop', machine, source: { ...source, repo, entries: [] }, connect: [] })
  expect(writes.at(-1)).toEqual({ path: fresh, body: {
    public: true, port: 3000, keep_running: true, health_path: '/',
    source: { repo: repo.fullName, ref: 'main', build: source.build, start: source.start },
  } })
})

it.each([408, 409, 503, 200])('keeps a sandbox request frozen after an uncertain HTTP %i result', async (status) => {
  const replies = [response({ message: 'untrusted' }, status), response({}, 403)]
  const { writes } = gateway((path) => path === rpc + 'CreateSandbox' ? replies.shift() : undefined)
  const progress = newProgress()
  const plan = { name: 'Shop', machine, connect: [] }
  await expect(run(plan, progress)).rejects.toThrow(/sandbox may already exist/)
  expect(progress.manual).toBe(true)
  expect(progress.machine).toBeUndefined()
  await expect(run({ ...plan, name: 'Edited', machine: { ...machine, name: 'Edited' } }, progress)).rejects.toThrow()
  expect(writes).toHaveLength(2)
  // A rejected retry does not prove the original request failed.
  await expect(run(plan, progress)).rejects.toThrow()
  expect(progress.manual).toBe(true)
  await run(plan, progress)
  expect(progress.manual).toBe(false)
  expect(progress.machine).toBe('new-box')
  expect(writes.map(({ path }) => path)).toEqual([projects, rpc + 'CreateSandbox', rpc + 'CreateSandbox', rpc + 'CreateSandbox', placements])
  expect(writes[2]).toEqual(writes[1])
  expect(writes[3]).toEqual(writes[1])
})

it('resumes a placement after the exact 409 consent without recreating the machine or forwarding consent to a store', async () => {
  let pending = true
  const fingerprint = 'f'.repeat(64)
  const { writes } = gateway((path) => {
    if (path === placements && pending) {
      pending = false
      return response({ code: 'automation_confirmation_required', automations: [{ kind: 'cron', name: 'Daily', id: 'job' }], fingerprint }, 409)
    }
  })
  const progress = newProgress(environment)
  const plan = { name: 'Shop', machine, source, database: postgres, connect: [] }
  await expect(run(plan, progress)).rejects.toMatchObject({ review: { fingerprint } })
  expect(writes).toHaveLength(2)
  await run(plan, progress, fingerprint)
  expect(writes.map(({ path }) => path)).toEqual([rpc + 'CreateSandbox', placements, placements, stores, placements, fresh])
  expect(writes[2].body).toEqual({ ...writes[1].body as object, automation_fingerprint: fingerprint })
  expect(writes[4].body).not.toHaveProperty('automation_fingerprint')
})

it('uses the current variable version and the previous release for a pinned Redis redeploy on an unused port', async () => {
  const { writes } = gateway()
  await run({ name: 'shop-redis', database: redis, connect })
  expect(writes).toEqual([
    { path: stores, body: redis },
    { path: placements, body: { name: redis.name, slug: redis.name, service_id: 'db', revision: 1 } },
    { path: app, body: { public: true, redeploy: 'live', port: 3001,
      variables: { version: 'v8', set: [{ name: 'REDIS_URL', secret: true, service_id: 'db' }] } } },
  ])
})

it('refuses to overwrite an existing secret before provisioning', async () => {
  const { writes } = gateway((path) => path === app + '/variables' ?
    response({ version: 'v2', variables: [{ name: 'DATABASE_URL', secret: true }] }) : undefined)
  await expect(run({ name: 'shop-db', database: postgres, connect })).rejects.toThrow(/DATABASE_URL is already in use/)
  expect(writes).toEqual([])
})

it('checks provisioning permission separately before creating even an empty project', async () => {
  const { writes } = gateway((path) => path === stores ? response({ services: [], limit: 4, storage_gib: 1 }) : undefined)
  await expect(run({ name: 'shop-db', database: postgres, connect: [] }, newProgress())).rejects.toThrow(/cannot create/)
  expect(writes).toEqual([])
})

it('stops if a Production machine is replaced while its database is being provisioned', async () => {
  const { writes, snapshot } = gateway()
  snapshot.components[0].placement = 'machine_replaced'
  await expect(run({ name: 'shop-db', database: postgres, connect })).rejects.toThrow(/Production changed/)
  expect(writes.map(({ path }) => path)).toEqual([stores, placements])
})

it('does not finish a multi-step operation against the next organization', async () => {
  const { writes } = gateway((path) => {
    if (path === rpc + 'GetSandboxInstance') setActiveOrgId('other')
    return undefined
  })
  await expect(run({ name: 'Shop', machine, connect: [] })).rejects.toThrow(/instance changed/)
  expect(writes.map(({ path }) => path)).toEqual([rpc + 'CreateSandbox'])
})

it('stops on an ambiguous release response and never redeploys on a repeated confirmation', async () => {
  const { writes } = gateway((path) => path === fresh ? response({ error: 'private-input' }, 503) : undefined)
  const progress = newProgress(environment)
  const plan = { name: 'Shop', machine, source, connect: [] }
  await expect(run(plan, progress)).rejects.toThrow(/Couldn’t confirm/)
  await expect(run(plan, progress)).rejects.toThrow(/Check the project/)
  expect(writes.map(({ path }) => path)).toEqual([rpc + 'CreateSandbox', placements, fresh])
})

it('reconciles a lost sandbox placement response without duplicating the sandbox', async () => {
  let first = true
  const { writes, snapshot } = gateway((path) => {
    if (path === placements && first) { first = false; return response({}, 503) }
  })
  const progress = newProgress(environment)
  const plan = { name: 'Shop', machine, connect: [] }
  await expect(run(plan, progress)).rejects.toThrow(/Check the latest project/)
  snapshot.project.revision++
  snapshot.components.push({ kind: 'sandbox', id: 'placed', sandbox_id: 'new-box', name: 'Shop', slug: 'shop', placement: 'placed' })
  await reconcileProgress(progress, plan, new AbortController().signal)
  expect(await run(plan, progress)).toEqual({ ...project, revision: 2 })
  expect(writes.map(({ path }) => path)).toEqual([rpc + 'CreateSandbox', placements])
})

it('parses only GitHub checkout links and strips .git', () => {
  expect(githubLink(' https://github.com/owner/shop.git/ ')).toBe('owner/shop')
  expect(githubLink('github.com/owner/name.repo')).toBe('owner/name.repo')
  for (const uri of ['https://github.com.example.org/a/b', 'http://github.com/a/b', 'https://abc@github.com/a/b',
    'github.com/a/b/tree/main', 'github.com/a/b?token=value', 'github.com/a/..', 'github.com/a/.git']) {
    expect(githubLink(uri)).toBeUndefined()
  }
})
