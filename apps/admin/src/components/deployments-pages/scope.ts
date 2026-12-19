import { z } from 'zod'
import type { NarrowScope, ResolvedScope } from '@/server/hosting-scopes'

/**
 * Where a shared feature (Logs, Activity, Metrics, Usage) reads from.
 *
 * - `narrow`: a project, an environment or one thing in it. Reads go to
 *   the scoped routes (`hosting-scopes.ts`) and must echo `resolved.scope`.
 * - `thing`: one machine in no project. There is no narrow read without a
 *   project, so its adapters are today's per-machine services.
 * - `instance`: the whole instance. Only reachable by widening, which opens
 *   Observability; no page in this module reads at instance level.
 */
export type Scope =
  | { level: 'narrow'; ref: NarrowScope; resolved: ResolvedScope; base: string }
  | { level: 'thing'; kind: ThingKind; sandboxId: string; name: string; base: string }
  | { level: 'instance' }

export type ThingKind = 'app' | 'worker' | 'sandbox' | 'postgres' | 'redis' | 'function' | 'site' | 'bucket'

/** The shared features a scope page can grow to full size. */
export const FEATURES = ['logs', 'traces', 'issues', 'alerts', 'usage', 'activity', 'metrics'] as const
export type Feature = (typeof FEATURES)[number]

export function isFeature(value: string): value is Feature {
  return (FEATURES as readonly string[]).includes(value)
}

export const featureTitle: Record<Feature, string> = {
  logs: 'Logs', traces: 'Traces', issues: 'Issues', alerts: 'Alerts', usage: 'Usage', activity: 'Activity', metrics: 'Metrics',
}

/** The Logs page's time ranges, in the order the picker shows them. */
export const LOG_RANGES = [
  { value: '1h', label: 'Last hour' },
  { value: '6h', label: 'Last 6 hours' },
  { value: '24h', label: 'Last 24 hours' },
  { value: '7d', label: 'Last 7 days' },
] as const
export type LogRange = (typeof LOG_RANGES)[number]['value']

/** The address keeps the range, so a reload, a link and the way back show the same lines. */
export const featureSearch = z.object({ range: z.enum(['1h', '6h', '24h', '7d']).optional().catch(undefined) })

export function logRange(search: unknown): LogRange {
  return featureSearch.safeParse(search).data?.range ?? '1h'
}

/** Every link at a narrow scope starts with that scope's own prefix. */
export function featureHref(scope: Scope, feature?: Feature): string {
  if (scope.level === 'instance') return feature === 'logs' ? '/observability/logs' : '/deployments'
  return feature ? `${scope.base}/${feature}` : scope.base
}

const segment = (value: string) => encodeURIComponent(value)

export function projectBase(project: string, env: string) {
  return `/deployments/projects/${segment(project)}/${segment(env)}`
}

export function thingBase(project: string, env: string, thing: string) {
  return `${projectBase(project, env)}/services/${segment(thing)}`
}

export function unplacedBase(kind: string, id: string) {
  return `/deployments/unplaced/${segment(kind)}/${segment(id)}`
}

/** The name a scope page carries in its header and crumbs. */
export function scopeName(scope: Scope): string {
  if (scope.level === 'thing') return scope.name
  if (scope.level === 'instance') return 'everything'
  const { resolved } = scope
  if (resolved.resource) return resolved.resource.name
  if (resolved.environment) return `${resolved.project.name}, ${resolved.environment.name}`
  return resolved.project.name
}
