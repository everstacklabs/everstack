// Sample data for the scoped page tests: a lone project with one quiet app
// (zero traffic, no preview) and a busy one with a failing app. Test only.
import type { DeploymentCard, DeploymentsOverview } from '@/server/hosting-deployments'
import type { ResolvedScope, ScopeEcho } from '@/server/hosting-scopes'

export const NOW = new Date('2026-12-18T14:20:00Z')
export const ago = (minutes: number) => new Date(NOW.getTime() - minutes * 60_000).toISOString()

const shop = { id: 'p1', slug: 'shop', name: 'shop' }
const production = { id: 'e1', slug: 'production', name: 'Production', kind: 'production' }
const can = { read: true, write: true, production: true, delete: true }
const member = { read: true, write: true, production: false, delete: false }

export type World = 'lone' | 'busy'
export type Role = 'owner' | 'member'

export const THINGS = {
  storefront: { kind: 'app', id: 'sb-store', slug: 'storefront', name: 'Storefront', component_id: 'c1' },
  scratch: { kind: 'sandbox', id: 'sb-scratch', slug: 'scratch', name: 'scratch', component_id: 'c2' },
} as const

export function resolved(level: 'environment' | 'resource', role: Role = 'owner', thing: keyof typeof THINGS = 'storefront'): ResolvedScope {
  const base = '/deployments/projects/shop'
  const env = `${base}/production`
  const r = THINGS[thing]
  const scope: ScopeEcho = level === 'environment'
    ? { level, project_id: shop.id, environment_id: production.id }
    : { level, project_id: shop.id, environment_id: production.id, kind: r.kind, resource_id: r.id }
  return {
    scope,
    project: shop,
    environment: production,
    ...(level === 'resource' ? { resource: { kind: r.kind, id: r.id, component_id: r.component_id, slug: r.slug, name: r.name } } : {}),
    crumbs: [{ label: 'shop', path: base }, { label: 'Production', path: env }, ...(level === 'resource' ? [{ label: r.name, path: `${env}/services/${r.slug}` }] : [])],
    path: level === 'resource' ? `${env}/services/${r.slug}` : env,
    can: role === 'member' ? member : can,
  }
}

const inShop = { project: shop, environment: 'Production', environment_id: production.id }

export function overview(world: World): DeploymentsOverview {
  const storefront: DeploymentCard = world === 'lone'
    ? { group: 'quiet', status: 'running', thing: { kind: 'app', id: THINGS.storefront.id, name: 'Storefront', ...inShop }, release: { id: 'r1', at: ago(60 * 26) }, copies: 1, last_hour: { requests: 0, failed: 0 }, day: { requests: 0, failed: 0 } }
    : {
      group: 'needs_you', rule: 'failing', new: true, thing: { kind: 'app', id: THINGS.storefront.id, name: 'Storefront', ...inShop, image: 'next' },
      release: { id: 'r10', at: ago(42) }, since_release: { requests: 2140, failed: 38 }, last_hour: { requests: 1800, failed: 30 }, copies: 2, preview_release: 'r10',
    }
  const busy: DeploymentCard[] = world === 'busy' ? [
    { group: 'changed', rule: 'shipped', actor: 'Jonas', at: ago(195), release: { id: 'r22', at: ago(195) }, thing: { kind: 'app', id: 'sb-help', name: 'help-center', ...inShop }, last_hour: { requests: 1320, failed: 0 } },
    { group: 'changed', rule: 'variable_changed', actor: 'Ada', variable: 'SMTP_HOST', at: ago(80), thing: { kind: 'worker', id: 'sb-mail', name: 'mailer', ...inShop } },
    { group: 'quiet', status: 'running', thing: { kind: 'sandbox', id: THINGS.scratch.id, name: 'scratch', ...inShop, image: 'ubuntu' } },
    { group: 'quiet', status: 'ready', thing: { kind: 'postgres', id: 'db-orders', name: 'orders', ...inShop } },
    { group: 'quiet', status: 'running', thing: { kind: 'app', id: 'sb-loose', name: 'loose-api' } },
    { group: 'quiet', status: 'running', thing: { kind: 'app', id: 'sb-other', name: 'blog', project: { id: 'p2', slug: 'blog', name: 'blog' }, environment: 'Production', environment_id: 'e2' } },
  ] : []
  return { now: NOW.toISOString(), since: ago(1200), last_visit: ago(1200), cards: [storefront, ...busy] }
}

/** Production as the add flow reads it: one shown app, and one no card shows. */
export function environment() {
  const app = (id: string, host: string) => ({ id: `c-${id}`, slug: id, name: id, kind: 'app', placement: 'placed', sandbox_id: id, app: { url: `https://${host}`, targets: 1, ready: 1 } })
  return { ...production, project: { ...shop, production_id: production.id, revision: 1 }, truncated: false, links: [],
    components: [app(THINGS.storefront.id, 'shop.example.dev'), app('sb-hidden', 'hidden.example.dev')] }
}

export function logs(world: World, scope: ScopeEcho, n = 24) {
  const lines = world === 'lone' ? [
    ['info', 'Listening on :3000'],
    ['info', 'Ready in 412 ms'],
  ] : [
    ['error', 'GET /api/stock 500 TypeError: Cannot read properties of undefined (reading \'sku\')'],
    ['info', 'GET /products/blue-mug 200 41 ms'],
    ['warn', 'Slow query on orders: 1.8 s'],
    ['info', 'GET / 200 18 ms'],
  ]
  const rows = Array.from({ length: Math.min(n, world === 'lone' ? 2 : n) }, (_, i) => {
    const [level, line] = lines[i % lines.length]
    return { id: `l${i}`, ts: ago(i * 2 + 1), sandbox_id: i % 2 ? 'sb-store' : 'sb-store-2', source: 'app', stream: level === 'error' ? 'stderr' : 'stdout', level, line, kind: 'app', resource_id: THINGS.storefront.id }
  })
  return { scope, rows, retention_days: 7, about: false }
}

export function counts(world: World, scope: ScopeEcho) {
  const n = world === 'lone' ? [2, 2, 2, 2] : [48_210, 9_120, 8_430, 3_140]
  const levels = ['instance', 'project', 'environment', 'resource'] as const
  return { scope, counts: levels.slice(0, scope.level === 'resource' ? 4 : 3).map((level, i) => ({ level, count: n[i], about: false })) }
}

export function activity(world: World, scope: ScopeEcho) {
  const rows = world === 'lone'
    ? [{ id: 'a1', occurred_at: ago(60 * 26), actor_name: 'Mira', action: 'resource_added', component_id: 'c1', component_name: 'Storefront', resource_kind: 'app' }]
    : [
      { id: 'a1', occurred_at: ago(42), actor_name: 'Mira', action: 'release_served', component_id: 'c1', component_name: 'Storefront', resource_kind: 'app' },
      { id: 'a2', occurred_at: ago(80), actor_name: 'Ada', action: 'variable_changed', variable_name: 'SMTP_HOST', component_id: 'c3', component_name: 'mailer', resource_kind: 'worker' },
      { id: 'a3', occurred_at: ago(195), actor_name: 'Jonas', action: 'release_served', component_id: 'c4', component_name: 'help-center', resource_kind: 'app' },
      { id: 'a4', occurred_at: ago(600), actor_name: 'Mira', action: 'release_failed', component_id: 'c1', component_name: 'Storefront', resource_kind: 'app' },
    ]
  return { scope, rows }
}

export function metrics(world: World, scope: ScopeEcho) {
  const to = NOW.getTime()
  const from = to - 24 * 3_600_000
  const step = 900_000
  const points = (f: (i: number) => number) => Array.from({ length: 96 }, (_, i) => ({ bucket: new Date(from - (from % step) + i * step).toISOString(), value: f(i) }))
  const series = world === 'lone' ? [] : [
    { kind: 'app', resource_id: THINGS.storefront.id, metric: 'requests', points: points((i) => Math.round(900 + 600 * Math.sin(i / 9) + (i > 80 ? 400 : 0))) },
    { kind: 'app', resource_id: THINGS.storefront.id, metric: 'failed_requests', points: points((i) => (i > 92 ? 9 : 0)) },
  ]
  return {
    scope, range: '24h' as const, from: new Date(from).toISOString(), to: NOW.toISOString(), series,
    releases: world === 'lone' ? [] : [{ kind: 'app', resource_id: THINGS.storefront.id, release_id: 'r10', at: ago(42) }],
    machines: (world === 'lone' ? ['sb-store'] : ['sb-store', 'sb-store-2']).map((id, i) => ({
      kind: 'app', resource_id: THINGS.storefront.id, sandbox_id: id, cpu_percent: world === 'lone' ? 1 : 38 - i * 8, memory_usage: 700 * 2 ** 20, memory_limit: 2048 * 2 ** 20, at: NOW.toISOString(),
    })),
    truncated: false,
  }
}

export function usage(world: World, scope: ScopeEcho) {
  return {
    scope, available: true, full_view: true,
    usage: {
      month: '2026-12', gaps: [] as string[],
      totals: {
        metrics: world === 'lone' ? [] : [
          { metric: 'compute.cpu', quantity: '1', quality: 'estimated' as const, unit: 'h', estimate_micros: '4900000' },
          { metric: 'gateway.cost', quantity: '1', quality: 'measured' as const, unit: 'usd', estimate_micros: '1900000' },
        ],
        sandbox_charge_micros: null as string | null, sandbox_quality: 'unavailable' as 'measured' | 'estimated' | 'partial' | 'unavailable',
        estimate_micros: (world === 'lone' ? '410000' : '7600000') as string | null, estimate_quality: 'estimated' as 'measured' | 'estimated' | 'partial' | 'unavailable',
      },
    },
  }
}
