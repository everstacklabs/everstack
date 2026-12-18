// Link guard, source half: the scoped pages read only through the scoped
// client (or, for a thing in no project, that machine's own services) and
// write no path outside their scope except the documented exits. The
// runtime half (hrefs on rendered pages) is in pages.test.tsx.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { links, target } from '@/components/deployments-live/copy'
import type { DeploymentCard } from '@/server/hosting-deployments'

const here = new URL('.', import.meta.url).pathname
const src = join(here, '..', '..')
const read = (file: string) => readFileSync(join(src, file), 'utf8')
const pageFiles = readdirSync(here).filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && f !== 'test-world.ts')

/**
 * Every server or data hook a page module may import, and why. Anything
 * else (an instance-wide log, trace or usage reader) fails the test.
 */
const READS: Record<string, string> = {
  '@/server/hosting-scopes': 'the scoped client: every read names a project scope and is echo-checked',
  '@/server/hosting-deployments': 'the overview the entry already shows this caller, for the header and banner only',
  '@/hooks/use-hosting-capabilities': 'identity for query keys',
  '@/hooks/use-deployments-awaited': 'whether the gateway still owes an answer about these pages',
  '@/hooks/auth/use-auth': 'the instance name on the widen step',
  '@/hooks/deployments/use-sandbox': 'the thing\u2019s own size, by its id',
  '@/hooks/deployments/use-sandbox-log-history': 'a thing in no project: its own machine\u2019s log history',
  '@/components/deployments/sandbox/events-list': 'a thing in no project: its own machine\u2019s events',
  '@/components/deployments/sandbox/deployments/use-deployments': 'the app\u2019s own address',
  '@/components/hosting/use-projects': 'the caller\u2019s rights, the project names for the switcher, and this project\u2019s Production for Add and its addresses',
  '@/server/hosting-policy': 'which products that Production read may include',
  '@/server/hosting-projects': 'types only',
}

/** Paths a page may link to outside its own scope prefix. */
const EXITS = [
  "'/observability/logs'", // widen to the instance: the only way out
  "'/deployments'", // the entry, from an instance-level scope only
  '`/deployments/sandboxes/${encodeURIComponent(sandboxId)}/settings`',
  '`/deployments/sandboxes/${enc(f.sandboxId)}/deployments/domain`',
  '`/deployments/sandboxes/${enc(f.sandboxId)}/network`',
  '`/deployments/sandboxes/${enc(f.sandboxId)}/automations`',
  '`/hosting/apps/${enc(f.sandboxId)}/releases/${enc(release.id)}`', // until release pages move (3b)
  '`/deployments/projects/${segment(project)}/${segment(env)}`', // the scope prefix itself
  '`/deployments/unplaced/${segment(kind)}/${segment(id)}`', // the scope prefix itself
]

describe('link guard (source)', () => {
  it('the scoped client imports no instance reader', () => {
    const imports = [...read('server/hosting-scopes.ts').matchAll(/from '([^']+)'/g)].map((m) => m[1])
    expect(imports.sort()).toEqual(['./hosting-policy', '@/lib/api-url', 'zod'])
    // hostingRequest only: request options, no fetcher.
    expect(read('server/hosting-scopes.ts')).toMatch(/import \{ hostingRequest \} from '\.\/hosting-policy'/)
  })

  it.each(pageFiles)('%s reads only through the allowed modules', (file) => {
    const source = read(`components/deployments-pages/${file}`)
    const data = [...source.matchAll(/from '(@\/(?:server|hooks)\/[^']+|@\/components\/(?:deployments|hosting)\/[^']*(?:use-|events-list)[^']*)'/g)].map((m) => m[1])
    for (const module of data) expect(READS[module], `${file} imports ${module}`).toBeDefined()
  })

  it.each(pageFiles)('%s writes no path outside its scope except the exits', (file) => {
    const source = read(`components/deployments-pages/${file}`)
    const paths = [...source.matchAll(/(['`])\/[a-z][^'`]*\1/g)].map((m) => m[0])
    for (const path of paths) expect(EXITS, `${file}: ${path}`).toContain(path)
  })
})

describe('entry card links', () => {
  const shop = { id: 'p1', slug: 'shop', name: 'shop' }
  const card = (thing: Partial<DeploymentCard['thing']>, extra: Partial<DeploymentCard> = {}): DeploymentCard =>
    ({ group: 'needs_you', rule: 'failing', release: { id: 'r1', at: '2026-12-18T10:00:00Z' }, thing: { kind: 'app', id: 'sb1', name: 'Storefront', ...thing }, ...extra })

  it('are master\u2019s without the capability', () => {
    const placed = card({ project: shop, environment_id: 'e1' })
    expect(target(placed)).toBe('/hosting/apps/sb1')
    expect(links(placed)).toEqual([{ label: 'Logs', to: '/deployments/sandboxes/sb1/logs' }, { label: 'The release', to: '/hosting/apps/sb1/releases/r1' }])
    const sandbox = card({ kind: 'sandbox', project: shop, environment_id: 'e1' })
    expect(target(sandbox)).toBe('/deployments/sandboxes/sb1')
    const variable = card({ project: shop, environment_id: 'e1' }, { group: 'changed', rule: 'variable_changed' })
    expect(links(variable)).toEqual([{ label: 'Activity', to: '/deployments/sandboxes/sb1/activity' }])
  })

  it('open the thing\u2019s scoped page with it', () => {
    const placed = card({ project: shop, environment_id: 'e1' })
    expect(target(placed, true)).toBe('/deployments/projects/shop/e1/services/sb1')
    expect(links(placed, true)[0]).toEqual({ label: 'Logs', to: '/deployments/projects/shop/e1/services/sb1/logs' })
    const variable = card({ kind: 'worker', project: shop, environment_id: 'e1' }, { group: 'changed', rule: 'variable_changed' })
    expect(links(variable, true)).toEqual([{ label: 'Activity', to: '/deployments/projects/shop/e1/services/sb1/activity' }])
    expect(target(card({}), true)).toBe('/deployments/unplaced/app/sb1')
  })

  it('keep a private machine, a loose sandbox and kinds without a page where they were', () => {
    expect(target(card({ project: shop, environment_id: 'e1' }, { restricted: true }), true)).toBe('/deployments/sandboxes')
    expect(target(card({ kind: 'sandbox' }), true)).toBe('/deployments/sandboxes/sb1')
    expect(target(card({ kind: 'postgres', project: shop, environment_id: 'e1' }), true)).toBe('/hosting/databases/sb1')
    // An older gateway sends no environment id: master's page.
    expect(target(card({ project: shop }), true)).toBe('/hosting/apps/sb1')
  })
})

describe('master\u2019s routes', () => {
  // This build does not take over the loose sandbox console: its files
  // never consult the pages capability, so they render master's page
  // with it on or off.
  const dir = join(src, 'routes/deployments/sandboxes')
  const files = readdirSync(dir, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.tsx') && !f.includes('test'))
  it.each(files)('sandboxes/%s is untouched by the capability', (file) => {
    const source = readFileSync(join(dir, file), 'utf8')
    expect(source).not.toMatch(/useDeploymentsPages|deployments-pages/)
  })
})
