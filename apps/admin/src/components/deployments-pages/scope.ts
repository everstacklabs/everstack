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
