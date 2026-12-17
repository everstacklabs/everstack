import { z } from 'zod'
import { getApiBaseUrl } from '@/lib/api-url'
import { databaseStates } from './app-services'
import { hostingRequest } from './hosting-policy'

const id = z.string().regex(/^[a-z0-9_][a-z0-9_.:-]{0,255}$/i)
const slug = z.string().regex(/^[a-z][a-z0-9-]{0,46}[a-z0-9]$/)
const revision = z.number().int().positive().safe()
const kind = z.enum(['app', 'worker', 'sandbox', 'postgres', 'redis'])
const project = z.object({
  id, slug, name: z.string().min(1), revision, production_id: id,
})
export { project as projectSchema }
export const bucketId = z.string().regex(/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/)
  .refine((value) => value !== '00000000-0000-0000-0000-000000000000')
const count = z.number().int().nonnegative().safe()
export const bucketUsage = z.object({
  bytes: count, objects: count, reserved_bytes: count, reserved_objects: count,
  pending_removal_bytes: count, pending_removal_objects: count, observed_at: z.string().datetime({ offset: true }),
})
const bucketComponent = z.object({
  kind: z.literal('bucket'), placement: z.literal('placed'), id: bucketId, slug, name: z.string().min(1),
  bucket_id: bucketId, placement_id: bucketId, state: z.enum(['ready', 'closing']), usage: bucketUsage,
  sandbox_id: z.never().optional(), service_id: z.never().optional(), database_status: z.never().optional(),
  app: z.never().optional(),
})
const component = z.object({
  id, slug, name: z.string(), kind, placement: z.enum(['placed', 'machine_replaced', 'missing']),
  sandbox_id: id.optional(), service_id: id.optional(), database_status: z.enum(databaseStates).optional(),
  app: z.object({
    serving_release: id.optional(), pending_release: id.optional(), last_failure: id.optional(),
    failed_at: z.string().optional(), url: z.string().optional(), verified_domain: z.string().optional(),
    healthy: z.boolean().optional(), checked_at: z.string().optional(), targets: z.number(), ready: z.number(),
  }).optional(),
})
// The gateway omits panels independently when it cannot read them. A bad
// measurement must not take the project or the other figures down with it.
const reading = z.number().finite().nonnegative()
const traffic = z.object({
  partial: z.boolean(),
  minutes: z.array(z.object({ requests: reading.int().safe().nullable() })).min(1).max(60),
  p50_response_ms: reading.optional().catch(undefined),
  failure_fraction: reading.max(1).optional().catch(undefined),
})
const environment = z.object({
  id, slug: z.literal('production'), kind: z.literal('production'), project, truncated: z.boolean(),
  traffic: traffic.optional().catch(undefined),
  issues: z.object({ open_count: reading.int().safe() }).optional().catch(undefined),
  components: z.array(component),
  activity: z.array(z.object({
    id, occurred_at: z.string(), actor_name: z.string(), action: z.string(), component_name: z.string(), component_id: id.optional(),
    sandbox_id: id.optional(), release_id: id.optional(), branch: z.string().optional(), sha: z.string().optional(),
    reason: z.string().optional(), attempt: z.number().int().optional(),
  })).max(5).optional().catch(undefined),
  links: z.array(z.object({
    component_id: id, service_id: id, state: z.enum(['saved', 'serving', 'both']),
    outside_environment: z.boolean().optional(),
  })),
})
// Old gateways and loose-resource reads keep their closed set of kinds.
const withBuckets = environment.extend({
  components: z.array(z.union([component, bucketComponent])).max(200),
  bucket_links: z.array(z.never()).max(0),
}).refine(({ components, project }) => {
  const buckets = components.filter((item) => item.kind === 'bucket')
  return new Set(components.map((item) => item.id)).size === components.length &&
    new Set(buckets.map((item) => item.bucket_id)).size === buckets.length &&
    (!buckets.length || (bucketId.safeParse(project.id).success && bucketId.safeParse(project.production_id).success))
})
const inventory = z.object({
  resources: z.array(z.object({ id, name: z.string(), kind, status: z.string() })),
  suggestions: z.array(z.object({ repository: z.string(), sandbox_ids: z.array(id) })),
  next: z.string().optional(),
})
const review = z.object({
  code: z.literal('automation_confirmation_required'),
  fingerprint: z.string().regex(/^[0-9a-f]{64}$/),
  automations: z.array(z.object({
    kind: z.enum(['cron', 'webhook', 'linked_app', 'production_database']), id: z.string().min(1), name: z.string(),
    sandbox_id: z.string().optional(), command: z.string().optional(), schedule: z.string().optional(), event: z.string().optional(),
  })).max(200),
})

export type Project = z.infer<typeof project>
export type BucketComponent = z.infer<typeof bucketComponent>
export type Component = z.infer<typeof component> | BucketComponent
export type Environment = Omit<z.infer<typeof environment>, 'components'> & { components: Component[] }
export type Inventory = z.infer<typeof inventory>
export type Resource = Inventory['resources'][number]
export type Review = z.infer<typeof review>
export type Placement = { name: string; slug: string; sandbox_id?: string; service_id?: string }

export class ProjectError extends Error {
  constructor(message: string, readonly reason?: 'changed' | 'missing' | 'denied' | 'conflict' | 'volume' | 'unknown',
    readonly review?: Review) {
    super(message)
  }
}

function problem(status: number, body: unknown, action?: 'place' | 'remove') {
  if (status === 409) {
    if (z.object({ code: z.literal('bucket_present') }).safeParse(body).success) {
      return new ProjectError('Delete file storage in its Settings before removing this project or resource.', 'changed')
    }
    const confirmed = review.safeParse(body)
    if (confirmed.success && action && confirmed.data.automations.every((item) =>
      (item.kind === 'production_database') === (action === 'remove'))) {
      return new ProjectError('Review the connections to production.', undefined, confirmed.data)
    }
    const message = z.object({ error: z.string() }).safeParse(body).data?.error
    switch (message) {
      case 'project changed, reload before editing':
        return new ProjectError('This project changed elsewhere. Reload it and review your changes.', 'changed')
      case 'name or resource already in use':
        return new ProjectError('This name or resource is already in use. Choose another name or reload the list.', 'conflict')
      case 'project or component limit reached':
        return new ProjectError('Limit reached. Remove an unused project or resource before adding another.')
      case 'a deployment or replica is using this machine':
        return new ProjectError('This machine is busy. Wait for the deployment to finish or remove it from the replica pool.')
      case "Production apps can't use volumes yet. Unmount the volume first.":
        return new ProjectError(message, 'volume')
      case 'Disconnect Tailscale from this machine first.':
      case 'Reduce the number or size of scheduled jobs, webhooks or linked apps before placing this resource in production.':
        return new ProjectError(message)
    }
    if (message && /^A volume is also mounted by sandbox ".+"\. Unmount it there first\.$/.test(message)) {
      return new ProjectError(message)
    }
    return new ProjectError('Couldn’t confirm this change. Reload and try again.', 'changed')
  }
  if (status === 404) return new ProjectError('The project or resource no longer exists. Reload the list.', 'missing')
  if (status === 403) return new ProjectError('Your access changed. Reload to check your permissions.', 'denied')
  if (status === 400) return new ProjectError('Check the name and try again.')
  return new ProjectError('Couldn’t confirm the change. Check the project before trying again.', 'unknown')
}

function parse<T extends z.ZodTypeAny>(schema: T, data: unknown): z.output<T> {
  const result = schema.safeParse(data)
  if (!result.success) throw problem(0, null)
  return result.data
}

async function request(path: string, signal: AbortSignal, method = 'GET', body?: object) {
  signal.throwIfAborted()
  const options = hostingRequest(signal)
  const response = await fetch(getApiBaseUrl() + '/v1/hosting/' + path, {
    ...options, method,
    ...(body && { headers: { ...options.headers, 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  })
  const data: unknown = response.status === 204 ? null : await response.json().catch(() => null)
  options.signal.throwIfAborted()
  if (!response.ok) {
    const action = method === 'DELETE' ? 'remove' : path.endsWith('/placements') ? 'place' : undefined
    throw problem(response.status, data, action)
  }
  return data
}

async function pages<T extends { next?: string }>(path: string, schema: z.ZodType<T>, signal: AbortSignal) {
  const seen = new Set<string>()
  const result: T[] = []
  let cursor = ''
  do {
    if (seen.has(cursor) || seen.size >= 100) throw problem(0, null)
    seen.add(cursor)
    const separator = path.includes('?') ? '&' : '?'
    const page = parse(schema, await request(path + (cursor ? separator + 'after=' + encodeURIComponent(cursor) : ''), signal))
    result.push(page)
    cursor = page.next ?? ''
  } while (cursor)
  return result
}

export async function listProjects(signal: AbortSignal) {
  const schema = z.object({ projects: z.array(project), next: z.string().optional() })
  return (await pages('projects', schema, signal)).flatMap((page) => page.projects)
}

const destination = z.object({
  project_id: id, project_slug: slug, slug, name: z.string().min(1), kind, target_id: id,
})

// Search locally. Neither palette input nor pasted source links belong in
// request URLs, logs or query cache keys.
export async function listProjectServices(signal: AbortSignal, buckets = false) {
  const bucket = destination.extend({ project_id: bucketId, kind: z.literal('bucket'), target_id: bucketId, component_id: bucketId })
  const row = buckets ? z.union([destination, bucket]) : destination
  const schema = z.object({ services: z.array(row).max(200), next: z.string().optional() })
  return (await pages('projects?view=services' + (buckets ? '&include=products' : ''), schema, signal)).flatMap((page) => page.services)
}

export async function unplacedResources(signal: AbortSignal): Promise<Inventory> {
  const results = await pages('unplaced', inventory, signal)
  const repositories = new Map<string, Set<string>>()
  for (const { suggestions } of results) {
    for (const { repository, sandbox_ids } of suggestions) {
      const ids = repositories.get(repository) ?? new Set<string>()
      sandbox_ids.forEach((value) => ids.add(value))
      repositories.set(repository, ids)
    }
  }
  return {
    resources: results.flatMap((page) => page.resources),
    suggestions: Array.from(repositories, ([repository, ids]) => ({ repository, sandbox_ids: [...ids] })),
  }
}

export async function readProduction(projectSlug: string, signal: AbortSignal, buckets = false): Promise<Environment> {
  if (!slug.safeParse(projectSlug).success) throw problem(404, null)
  const path = 'projects/' + projectSlug + '/environments/production' + (buckets ? '?include=products' : '')
  const data = parse(buckets ? withBuckets : environment, await request(path, signal))
  if (data.project.slug !== projectSlug || data.project.production_id !== data.id) throw problem(0, null)
  return data
}

export async function createProject(name: string, signal: AbortSignal) {
  return parse(project, await request('projects', signal, 'POST', { name }))
}

export async function renameProject(p: Project, name: string, signal: AbortSignal) {
  return parse(project, await request('projects/' + p.id, signal, 'PATCH', { name, revision: p.revision }))
}

export async function deleteProject(p: Project, signal: AbortSignal, fingerprint?: string) {
  await request('projects/' + p.id, signal, 'DELETE', { revision: p.revision, automation_fingerprint: fingerprint })
}

function placements(p: Project) {
  return 'projects/' + p.id + '/environments/' + p.production_id + '/placements'
}

export async function placeResource(p: Project, input: Placement, signal: AbortSignal, fingerprint?: string) {
  const body = { revision: p.revision, ...input, automation_fingerprint: fingerprint }
  return parse(z.object({ component_id: id, revision, kind }), await request(placements(p), signal, 'POST', body))
}

export async function removeResource(p: Project, componentId: string, signal: AbortSignal, fingerprint?: string) {
  const body = { revision: p.revision, automation_fingerprint: fingerprint }
  return parse(project, await request(placements(p) + '/' + componentId, signal, 'DELETE', body))
}
