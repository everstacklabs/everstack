import { afterEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { projectCapabilities } from './hosting-policy'
import {
  createProject, deleteProject, listProjects, placeResource, readProduction, removeResource, renameProject, unplacedResources,
} from './hosting-projects'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))

const project = { id: 'one', name: 'Shop', revision: 5, slug: 'shop', production_id: 'prod' }
const input = { name: 'App', slug: 'app', sandbox_id: 'machine' }
const signal = new AbortController().signal
const request = vi.fn()
function respond(...pages: Response[]) {
  setActiveOrgId('active')
  vi.stubGlobal('fetch', request)
  for (const page of pages) request.mockResolvedValueOnce(page)
}

afterEach(() => {
  setActiveOrgId(null)
  vi.unstubAllGlobals()
  request.mockReset()
})

it.each([
  [404, {}, false, false, false, false],
  [200, { enabled: false, can_write: true }, false, false, false, false],
  [200, { enabled: true }, true, false, false, false],
  [200, { enabled: true, can_write: true, can_place: true }, true, true, false, false],
  [200, { enabled: true, can_write: true, can_change_production: true }, true, true, false, false],
  [200, { enabled: true, can_write: true, can_place: true, can_change_production: true, can_delete: true }, true, true, true, true],
  [200, { enabled: true, can_write: 1, can_place: 'true', can_change_production: true, can_delete: true }, true, false, false, true],
] as const)('accepts only explicit capability decisions (%i %j)', async (status, body, enabled, write, place, remove) => {
  respond(Response.json(body, { status }))
  expect(await projectCapabilities(signal)).toMatchObject({ enabled, write, place, remove })
})

it('follows opaque cursors and combines suggestions split across inventory pages', async () => {
  const page = (id: string, next?: string) => Response.json({
    resources: [{ id, name: id, kind: 'worker', status: 'running', private: 'omit' }],
    suggestions: [{ repository: 'org/app', sandbox_ids: [id] }], next,
  })
  respond(Response.json({ projects: [project], next: 'shop' }), Response.json({ projects: [] }),
    page('one', 'sandbox/one+'), page('two'))
  expect(await listProjects(signal)).toEqual([project])
  const inventory = await unplacedResources(signal)
  expect(inventory.suggestions).toEqual([{ repository: 'org/app', sandbox_ids: ['one', 'two'] }])
  expect(inventory.resources).toHaveLength(2)
  expect(JSON.stringify(inventory)).not.toContain('private')
  expect(request.mock.calls[1][0]).toMatch(/projects\?after=shop$/)
  expect(request.mock.calls[3][0]).toMatch(/unplaced\?after=sandbox%2Fone%2B$/)
})

it('drops invalid measurements independently and preserves the rest of the project', async () => {
  const environment = { project, id: 'prod', slug: 'production', kind: 'production', components: [], links: [], truncated: false }
  const traffic = { partial: true, minutes: [{ requests: 10 }, { requests: null }] }
  respond(
    Response.json({ ...environment, traffic: { ...traffic, p50_response_ms: -1, failure_fraction: 2 }, issues: { open_count: -5 } }),
    Response.json({ ...environment, traffic: { ...traffic, minutes: [{ requests: -1 }] }, issues: { open_count: 0 } }),
  )
  const one = await readProduction('shop', signal)
  expect(one.project).toEqual(project)
  expect(one.traffic).toEqual(traffic)
  expect(one.issues).toBeUndefined()
  const two = await readProduction('shop', signal)
  expect(two.traffic).toBeUndefined()
  expect(two.issues?.open_count).toBe(0)
})

it('rejects redirects, incomplete or mismatched reads and illegal slugs', async () => {
  respond(Response.json({ enabled: 'yes' }), Response.json({ projects: [project], next: 'shop' }),
    Response.json({ projects: [project], next: 'shop' }),
    Response.json({ project, id: 'different', slug: 'production', kind: 'production', components: [], links: [], truncated: false }))
  await expect(projectCapabilities(signal)).rejects.toThrow(/check production access/)
  await expect(listProjects(signal)).rejects.toThrow()
  await expect(readProduction('shop', signal)).rejects.toThrow()
  await expect(readProduction('../log', signal)).rejects.toThrow()
  expect(request).toHaveBeenCalledTimes(4)
  expect(request.mock.calls.every(([, init]) => init.redirect === 'error')).toBe(true)
})

it('uses server ids and revisions, sends the name alone and keeps all writes scoped', async () => {
  respond(Response.json(project), Response.json(project), Response.json({ revision: 6, component_id: 'cmp', kind: 'app' }),
    Response.json({ ...project, revision: 7 }), new Response(null, { status: 204 }))
  const saved = await createProject('Shop', signal)
  await renameProject(saved, 'New name', signal)
  const placed = await placeResource(saved, input, signal)
  const updated = await removeResource({ ...saved, revision: placed.revision }, placed.component_id, signal)
  await deleteProject(updated, signal)
  expect(request.mock.calls.map(([url, init]) => {
    expect(init).toMatchObject({
      headers: { 'x-org-id': 'active', 'Content-Type': 'application/json' },
      signal: expect.any(AbortSignal), credentials: 'include', cache: 'no-store',
    })
    return [init.method, url.split('/v1/hosting/')[1], JSON.parse(init.body)]
  })).toEqual([
    ['POST', 'projects', { name: 'Shop' }],
    ['PATCH', 'projects/one', { name: 'New name', revision: 5 }],
    ['POST', 'projects/one/environments/prod/placements', { ...input, revision: 5 }],
    ['DELETE', 'projects/one/environments/prod/placements/cmp', { revision: 6 }],
    ['DELETE', 'projects/one', { revision: 7 }],
  ])
})

it('does not accept a late successful write after a timeout', async () => {
  const deadline = new AbortController()
  const timeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValue(deadline.signal)
  try {
    respond(Response.json(project))
    const pending = createProject('Shop', signal)
    deadline.abort(new DOMException('Timed out', 'TimeoutError'))
    await expect(pending).rejects.toMatchObject({ name: 'TimeoutError' })
    expect(request.mock.calls[0][1].signal.aborted).toBe(true)
    expect(signal.aborted).toBe(false)
  } finally {
    timeout.mockRestore()
  }
})

it.each([
  ['Disconnect Tailscale from this machine first.', 'Disconnect Tailscale'],
  ["Production apps can't use volumes yet. Unmount the volume first.", 'Unmount the volume first.'],
  ['A volume is also mounted by sandbox "other". Unmount it there first.', '"other". Unmount it there first.'],
  ['a deployment or replica is using this machine', 'Wait for the deployment'],
  ['project or component limit reached', 'Limit reached'],
  ['name or resource already in use', 'Choose another name'],
  ['project changed, reload before editing', 'changed elsewhere'],
  ['Reduce the number or size of scheduled jobs, webhooks or linked apps before placing this resource in production.', 'Reduce the number'],
  ['unexpected private data', 'Reload and try again'],
])('presents the next step for a 409 %s', async (error, message) => {
  respond(Response.json({ error }, { status: 409 }))
  await expect(placeResource(project, input, signal)).rejects.toThrow(message)
  expect(request).toHaveBeenCalledTimes(1)
})

it('does not offer confirmation for malformed review data or an error on a different status', async () => {
  const body = { code: 'automation_confirmation_required', fingerprint: 'f'.repeat(64), automations: [] }
  respond(Response.json({ ...body, automations: [{}] }, { status: 409 }),
    Response.json({ ...body, fingerprint: 'bad' }, { status: 409 }), Response.json(body, { status: 503 }))
  for (let i = 0; i < 3; i++) await expect(placeResource(project, input, signal)).rejects.toMatchObject({ review: undefined })
})

it('accepts only the right kinds of review for each action', async () => {
  const review = (kind: string) => Response.json({
    code: 'automation_confirmation_required', fingerprint: 'a'.repeat(64), automations: [{ id: 'one', name: 'Orders', kind }],
  }, { status: 409 })
  respond(review('production_database'), review('cron'), review('linked_app'), review('production_database'))
  await expect(placeResource(project, input, signal)).rejects.toMatchObject({ review: undefined })
  await expect(deleteProject(project, signal)).rejects.toMatchObject({ review: undefined })
  await expect(removeResource(project, 'box', signal)).rejects.toMatchObject({ review: undefined })
  await expect(renameProject(project, 'Web', signal)).rejects.toMatchObject({ review: undefined })
})
