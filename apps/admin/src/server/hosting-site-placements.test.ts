import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import type { ProjectCapabilities as Parsed, HostingFeature } from '@/lib/hosting-capabilities'
import { productAccess } from './hosting-policy'
import type { PlacedSite, UnplacedSite } from './hosting-products'
import { listProjectServices, ProjectError, readProduction, unplacedProducts } from './hosting-projects'
import { changeSite, checkSiteChange, type SiteChange } from './hosting-site-placements'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))
const base = 'https://gateway.example.test/v1/hosting/'
const uuid = (i: number) => '12345678-1234-4234-8234-' + String(i).padStart(12, '0')
const shop = { name: 'Shop', slug: 'shop', id: uuid(1), production_id: uuid(2), revision: 5 }
const docs = { name: 'Docs', slug: 'docs', id: uuid(11), production_id: uuid(12), revision: 3 }
const product = { slug: 'marketing', status: 'active', current_version: 4, file_count: 12, total_bytes: 40960,
  last_published_at: '2026-12-16T12:34:56Z', url: 'https://marketing.sites.example.test' } as const
const loose: UnplacedSite = { kind: 'site', id: uuid(20), name: 'marketing', status: 'active', product }
const placed: PlacedSite = { kind: 'site', id: uuid(30), slug: 'marketing', name: 'Marketing', placement: 'placed',
  placement_id: uuid(31), product_id: loose.id, product }
const environment = (project: typeof shop, components: unknown[]) => ({ project, id: project.production_id,
  slug: 'production', kind: 'production', components, links: [], bucket_links: [], truncated: false })
const signal = new AbortController().signal
const fetcher = vi.fn()
const json = (value: unknown, status = 200) => fetcher.mockResolvedValueOnce(Response.json(value, { status }))
const calls = () => (fetcher.mock.calls as [string, RequestInit][]).map(([url, init]) => ({
  path: url.replace(base, ''), method: init.method ?? 'GET', body: init.body ? JSON.parse(String(init.body)) : undefined,
}))

function caps(flags: Partial<Record<HostingFeature, boolean>>, role: Partial<Parsed> = {}): Parsed {
  return { redesign: true, enabled: true, write: true, production: true, place: true, remove: true,
    feature: (key) => flags[key] === true, ...role }
}

beforeEach(() => {
  setActiveOrgId('org')
  vi.stubGlobal('fetch', fetcher)
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetcher.mockReset()
  setActiveOrgId(null)
})

describe('access', () => {
  it('reads websites only with product placements and Sites read, and places only with every grant', () => {
    expect(productAccess(caps({ sites: true }))).toMatchObject({ sites: false, canPlaceSites: false, mode: undefined })
    expect(productAccess(caps({ product_placements: true }))).toMatchObject({ sites: false, mode: undefined })
    const reader = productAccess(caps({ product_placements: true, sites: true }))
    expect(reader).toMatchObject({ sites: true, canPlaceSites: false, buckets: false })
    expect(productAccess(caps({ product_placements: true, sites: true, can_place_sites: true }))).toMatchObject({ canPlaceSites: true })
    for (const role of [{ production: false }, { write: false }, { place: false }, { enabled: false }, { redesign: false }]) {
      expect(productAccess(caps({ product_placements: true, sites: true, can_place_sites: true }, role)).canPlaceSites).toBe(false)
    }
    expect(productAccess(undefined)).toMatchObject({ sites: false, buckets: false, mode: undefined })
  })

  it('changes the cache mode whenever the role or a grant changes', () => {
    const modes = new Set([
      productAccess(caps({ product_placements: true, sites: true })).mode,
      productAccess(caps({ product_placements: true, sites: true, can_place_sites: true })).mode,
      productAccess(caps({ product_placements: true, sites: true, can_place_sites: true }, { remove: false })).mode,
      productAccess(caps({ product_placements: true, sites: true, buckets: true })).mode,
      productAccess(caps({ buckets: true })).mode,
    ])
    expect(modes.size).toBe(5)
    expect(modes.has(undefined)).toBe(false)
    expect(productAccess(caps({ duplicate_review: true }))).toMatchObject({ duplicates: false, mode: undefined })
  })

  // No backend serves include=duplicates yet. Only an explicit
  // duplicate_review capability may ever ask for it.
  it('asks for duplicates only with duplicate_review', async () => {
    expect(productAccess(caps({ product_placements: true, sites: true })).duplicates).toBe(false)
    expect(productAccess(caps({ product_placements: true, sites: true, duplicate_review: true })).duplicates).toBe(true)
    json({ resources: [loose], suggestions: [] })
    await unplacedProducts(signal, productAccess(caps({ product_placements: true, sites: true, can_place_sites: true })).duplicates)
    expect(calls().map((call) => call.path)).toEqual(['unplaced?include=products'])
  })
})

describe('reads', () => {
  it('keeps the original GETs without product placements or buckets', async () => {
    json(environment(shop, []))
    await readProduction('shop', signal, productAccess(caps({ sites: true, can_place_sites: true })))
    json({ services: [] })
    await listProjectServices(signal, productAccess(caps({ sites: true })))
    expect(calls().map((call) => call.path)).toEqual(['projects/shop/environments/production', 'projects?view=services'])
  })

  it('reads placed and missing website cards and drops site activity for other readers', async () => {
    const missing = { kind: 'site', id: uuid(40), slug: 'old-site', name: 'Old site', placement: 'missing', placement_id: uuid(41) }
    json({ ...environment(shop, [placed, missing]), activity: [
      { id: 'a', occurred_at: product.last_published_at, actor_name: 'Mo', action: 'resource_added', component_name: 'Marketing', resource_kind: 'site' },
    ] })
    const access = productAccess(caps({ product_placements: true, sites: true }))
    const data = await readProduction('shop', signal, access)
    expect(data.components).toMatchObject([{ product_id: loose.id, product: { url: product.url + '/' } }, { placement: 'missing' }])
    expect(data.activity).toHaveLength(1)
    expect(calls()[0].path).toBe('projects/shop/environments/production?include=products')
    // A bucket-only reader must never be handed a website card.
    json(environment(shop, [placed]))
    await expect(readProduction('shop', signal, productAccess(caps({ buckets: true })))).rejects.toBeInstanceOf(ProjectError)
    // A missing card never carries a product to link to.
    json(environment(shop, [{ ...missing, product_id: loose.id }]))
    await expect(readProduction('shop', signal, access)).rejects.toBeInstanceOf(ProjectError)
  })

  it('sends a public link only from a supplied published origin', async () => {
    json(environment(shop, [{ ...placed, product: { ...product, url: 'https://marketing.example.test/path?token=x' } },
      { ...placed, id: uuid(32), slug: 'unpublished', placement_id: uuid(33), product_id: uuid(34),
        product: { ...product, slug: 'unpublished', current_version: undefined } }]))
    const data = await readProduction('shop', signal, productAccess(caps({ product_placements: true, sites: true })))
    expect(data.components.map((item) => item.kind === 'site' && item.placement === 'placed' && item.product.url))
      .toEqual([undefined, undefined])
  })

  it('pages the products inventory with one include mode and an opaque cursor', async () => {
    const cursor = 'a+b/c=?&include=duplicates'
    json({ resources: [loose, { kind: 'app', id: 'box-1', name: 'web', status: 'running' }],
      suggestions: [{ repository: 'acme/web', sandbox_ids: ['box-1'] }], next: cursor })
    json({ resources: [{ ...loose, id: uuid(21), name: 'docs', product: { ...product, slug: 'docs' } }],
      suggestions: [{ repository: 'acme/web', sandbox_ids: ['box-2'] }] })
    const data = await unplacedProducts(signal)
    expect(calls().map((call) => call.path)).toEqual([
      'unplaced?include=products', 'unplaced?include=products&after=' + encodeURIComponent(cursor),
    ])
    expect(data.sites.map((site) => site.id)).toEqual([uuid(20), uuid(21)])
    expect(data.resources).toEqual([{ kind: 'app', id: 'box-1', name: 'web', status: 'running' }])
    expect(data.suggestions).toEqual([{ repository: 'acme/web', sandbox_ids: ['box-1', 'box-2'] }])
  })

  it('takes legacy rows only from the duplicates inventory when both are active', async () => {
    fetcher.mockImplementation(async (url: string) => Response.json(url.includes('include=duplicates')
      ? { resources: [{ kind: 'app', id: 'box-9', name: 'copy', status: 'running' }], suggestions: [] }
      : { resources: [loose, { kind: 'app', id: 'box-1', name: 'web', status: 'running' }],
        suggestions: [{ repository: 'acme/web', sandbox_ids: ['box-1'] }] }))
    const data = await unplacedProducts(signal, true)
    expect(data.resources.map((item) => item.id)).toEqual(['box-9'])
    expect(data.suggestions).toEqual([])
    expect(data.sites.map((site) => site.id)).toEqual([loose.id])
    expect(calls().map((call) => call.path).sort()).toEqual(['unplaced?include=duplicates', 'unplaced?include=products'])
  })

  it('rejects a website listed twice across pages', async () => {
    json({ resources: [loose], suggestions: [], next: 'two' })
    json({ resources: [loose], suggestions: [] })
    await expect(unplacedProducts(signal)).rejects.toBeInstanceOf(ProjectError)
  })
})

describe('writes', () => {
  const place: SiteChange = { action: 'place', request_id: uuid(50), destination: shop, name: 'Marketing', slug: 'marketing',
    site: loose, automation_acknowledged: true }
  const move: SiteChange = { action: 'move', request_id: uuid(51), source: shop, destination: docs, name: 'Marketing',
    slug: 'marketing', item: placed }
  const environmentPath = 'projects/' + shop.id + '/environments/' + shop.production_id + '/placements'

  it('sends exactly the contract bodies', async () => {
    json({ component_id: uuid(60), placement_id: uuid(61), kind: 'site', revision: 6 })
    await expect(changeSite(place, signal)).resolves.toBe(uuid(60))
    json({ component_id: uuid(62), placement_id: uuid(63), kind: 'site', revision: 4, source_revision: 6 })
    await expect(changeSite(move, signal)).resolves.toBe(uuid(62))
    json({ ...shop, revision: 6 })
    await changeSite({ action: 'detach', source: shop, item: placed }, signal)
    expect(calls()).toEqual([
      { path: environmentPath, method: 'POST', body: { request_id: uuid(50), revision: 5, site_id: loose.id, slug: 'marketing',
        name: 'Marketing', automation_acknowledged: true } },
      { path: environmentPath + '/' + placed.id + '/move', method: 'POST', body: { request_id: uuid(51), revision: 5,
        placement_id: placed.placement_id, destination_project_id: docs.id, destination_environment_id: docs.production_id,
        destination_revision: 3, slug: 'marketing', name: 'Marketing' } },
      { path: environmentPath + '/' + placed.id, method: 'DELETE', body: { revision: 5, placement_id: placed.placement_id } },
    ])
  })

  it.each([
    [500, 'unknown'], [503, 'unknown'], [409, 'changed'], [404, 'missing'], [403, 'denied'], [401, 'denied'], [400, undefined],
  ])('makes one request and never repeats it after %i', async (status, reason) => {
    json({ error: 'internal detail that must not be shown' }, status)
    const failure = await changeSite(place, signal).catch((error: unknown) => error)
    expect(failure).toBeInstanceOf(ProjectError)
    expect((failure as ProjectError).reason).toBe(reason)
    expect((failure as ProjectError).message).not.toContain('internal detail')
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('treats an unreadable or stale success as unknown', async () => {
    fetcher.mockResolvedValueOnce(new Response('not json'))
    await expect(changeSite(place, signal)).rejects.toMatchObject({ reason: 'unknown' })
    json({ component_id: uuid(60), placement_id: uuid(61), kind: 'site', revision: 5 })
    await expect(changeSite(place, signal)).rejects.toMatchObject({ reason: 'unknown' })
    json({ component_id: placed.id, placement_id: placed.placement_id, kind: 'site', revision: 4, source_revision: 6 })
    await expect(changeSite(move, signal)).rejects.toMatchObject({ reason: 'unknown' })
    expect(fetcher).toHaveBeenCalledTimes(3)
  })

  it('refuses a missing acknowledgment, a move to the same project and a missing card move', async () => {
    await expect(changeSite({ ...place, automation_acknowledged: false } as unknown as SiteChange, signal)).rejects.toBeInstanceOf(ProjectError)
    await expect(changeSite({ ...move, destination: shop }, signal)).rejects.toBeInstanceOf(ProjectError)
    await expect(changeSite({ ...move, item: { ...placed, placement: 'missing' } as unknown as PlacedSite }, signal))
      .rejects.toBeInstanceOf(ProjectError)
    expect(fetcher).not.toHaveBeenCalled()
  })
})

describe('checking an ambiguous result', () => {
  const access = productAccess(caps({ product_placements: true, sites: true, can_place_sites: true }))
  const place: SiteChange = { action: 'place', request_id: uuid(50), destination: shop, name: 'Marketing', slug: 'marketing',
    site: loose, automation_acknowledged: true }
  function serve(map: Record<string, unknown>) {
    fetcher.mockImplementation(async (url: string) => {
      const path = url.replace(base, '')
      return path in map ? Response.json(map[path]) : Response.json({}, { status: 404 })
    })
  }
  const service = { project_id: shop.id, project_slug: 'shop', slug: 'marketing', name: 'Marketing', kind: 'site',
    target_id: loose.id, component_id: placed.id }

  it('reports a committed placement with the new component', async () => {
    serve({ 'projects/shop/environments/production?include=products': environment({ ...shop, revision: 6 }, [placed]),
      'projects?view=services&include=products': { services: [service] },
      'unplaced?include=products': { resources: [], suggestions: [] } })
    await expect(checkSiteChange(place, access, signal)).resolves.toEqual({ done: true, component: placed.id })
    expect(calls().every((call) => call.method === 'GET')).toBe(true)
  })

  it('allows the same request again only while nothing changed', async () => {
    serve({ 'projects/shop/environments/production?include=products': environment(shop, []),
      'projects?view=services&include=products': { services: [] },
      'unplaced?include=products': { resources: [loose], suggestions: [] } })
    await expect(checkSiteChange(place, access, signal)).resolves.toEqual({ done: false })
    serve({ 'projects/shop/environments/production?include=products': environment({ ...shop, revision: 7 }, []),
      'projects?view=services&include=products': { services: [] },
      'unplaced?include=products': { resources: [loose], suggestions: [] } })
    await expect(checkSiteChange(place, access, signal)).rejects.toMatchObject({ reason: 'changed' })
  })

  it('confirms a removal or allows the identical removal again', async () => {
    const detach: SiteChange = { action: 'detach', source: shop, item: placed }
    serve({ 'projects/shop/environments/production?include=products': environment({ ...shop, revision: 6 }, []),
      'projects?view=services&include=products': { services: [] },
      'unplaced?include=products': { resources: [loose], suggestions: [] } })
    await expect(checkSiteChange(detach, access, signal)).resolves.toEqual({ done: true })
    serve({ 'projects/shop/environments/production?include=products': environment(shop, [placed]),
      'projects?view=services&include=products': { services: [service] },
      'unplaced?include=products': { resources: [], suggestions: [] } })
    await expect(checkSiteChange(detach, access, signal)).resolves.toEqual({ done: false })
  })
})
