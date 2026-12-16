import { expect, it } from 'vitest'
import type { Component, Environment, Resource } from '@/server/hosting-projects'
import { containsResource, placement, projectMap, suggestedApps, validName } from './project-model'

const app: Component = {
  id: 'web', name: 'Web', slug: 'web', kind: 'app', placement: 'placed', sandbox_id: 'box',
  app: { serving_release: '14', healthy: true, targets: 2, ready: 2, url: 'https://shop.example.test', verified_domain: 'site.example.test' },
}
const database: Component = {
  id: 'db', name: 'DB', slug: 'db', kind: 'redis', placement: 'placed', service_id: 'service', database_status: 'ready',
}
const environment: Environment = {
  id: 'prod', slug: 'production', kind: 'production', truncated: false,
  project: { id: 'id', production_id: 'prod', name: 'Shop', slug: 'shop', revision: 2 },
  components: [app, database], links: [
    { component_id: 'web', service_id: 'service', state: 'both' },
    { component_id: 'web', service_id: 'other', state: 'serving', outside_environment: true },
  ],
}

it('connects map nodes by id and keeps external references out of local wires', () => {
  const { map, outside } = projectMap(environment)
  expect(map.apps[0]).toMatchObject({ id: 'box', name: 'Web', status: 'Live', imageRelease: '14',
    host: 'shop.example.test', domain: 'site.example.test' })
  expect(map.apps[0].databases).toEqual(map.databases)
  expect(map.databases[0].linked_apps).toEqual(['box'])
  expect(outside).toEqual([{ ...environment.links[1], name: 'Web' }])
  expect(containsResource(environment, { kind: 'app', id: 'box' })).toBe(true)
  expect(containsResource(environment, { kind: 'redis', id: 'box' })).toBe(false)
})

it('never follows a stale placement even if an old machine id is still present', () => {
  const data = { ...environment, components: [
    { ...app, placement: 'machine_replaced' as const }, { ...database, placement: 'missing' as const },
  ] }
  const { map, missing } = projectMap(data)
  expect(missing).toHaveLength(2)
  expect(map.cards).toEqual([])
  expect(map.databases).toEqual([])
  expect(containsResource(data, { kind: 'app', id: 'box' })).toBe(false)
})

it.each([
  [{ healthy: false }, 'Unhealthy', undefined],
  [{ healthy: undefined }, 'Published', undefined],
  [{ serving_release: undefined, last_failure: '15' }, 'Failed', undefined],
  [{ serving_release: undefined, pending_release: '15' }, 'Building', undefined],
  [{ pending_release: '15' }, 'Building', '14'],
  [{ last_failure: '13' }, 'Live', '14'],
] as const)('uses only healthy serving releases for previews (%j)', (state, status, image) => {
  const { map } = projectMap({ ...environment, components: [{ ...app, app: { ...app.app!, ...state } }] })
  expect(map.apps[0].status).toBe(status)
  expect(map.apps[0].imageRelease).toBe(image)
})

const web: Resource = { id: 'box', name: 'Web', kind: 'app', status: 'running' }
it('selects only suggested apps from this repository, even with overlapping service ids', () => {
  const inventory = {
    resources: [web, { ...web, kind: 'postgres' as const }, { ...web, id: 'other' }],
    suggestions: [{ repository: 'org/shop', sandbox_ids: ['box'] }],
  }
  expect(suggestedApps(inventory, 'org/shop')).toEqual([web])
  expect(suggestedApps(inventory, 'other')).toEqual([])
})

it('fits unique component slugs to the API and counts UTF-8 bytes for names', () => {
  const taken = new Set(['web', 'web-2', 'a'.repeat(48)])
  expect(placement(web, taken)).toEqual({ name: 'Web', sandbox_id: 'box', slug: 'web-3' })
  expect(placement(web, taken, 'a'.repeat(80)).slug).toBe('a'.repeat(46) + '-2')
  expect(placement({ ...web, kind: 'postgres' }, taken, '123')).toEqual({ name: '123', service_id: 'box', slug: 'postgres-123' })
  expect(placement(web, taken, '作業').slug).toBe('app')
  expect(validName('作'.repeat(32))).toBe(true)
  expect(validName('作'.repeat(33))).toBe(false)
  expect(validName('a\tb')).toBe(false)
  expect(validName('   ')).toBe(false)
})
