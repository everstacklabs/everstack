import { Server } from 'lucide-react'
import { expect, it } from 'vitest'
import { hostingGroups } from './hosting-navigation'
import { buildProducts, productForPath } from './products'


const info = {
  name: 'Sample', databases: true, sites: true,
  deployments: [], variables: [], jobs: [], domains: [],
}

it('gives only the overview to Hosting and keeps existing destinations in their products', () => {
  expect(productForPath(products, '/hosting/')?.id).toBe('hosting')
  expect(productForPath(products, '/hosting/')?.Icon).toBe(Server)
  const groups = hostingGroups(products, info)
  expect(groups.map(({ name }) => name)).toEqual(['', 'Run', 'Watch', 'AI'])
  const links = groups.flatMap(({ links }) => links)
  expect(links.map(({ label }) => label)).toEqual([
    'Overview', 'Databases', 'Storage', 'Functions', 'Sandboxes', 'Sites',
    'Logs', 'Traces', 'Issues', 'Alerts', 'Agents', 'Models',
  ])
  expect(links[1]).toMatchObject({ href: '/deployments/sandboxes', search: { view: 'databases' } })
  for (const { href } of links.slice(1)) {
    expect(productForPath(products, href)?.id).not.toBe('hosting')
  }
})

it('hides unavailable resources, inaccessible pages and groups left empty', () => {
  const visible = products.filter((p) => p.id === 'hosting' || p.id === 'sandboxes')
  const grouped = hostingGroups(visible)
  expect(grouped.map(({ name }) => name)).toEqual(['', 'Run'])
  expect(grouped[1].links.map(({ label }) => label)).toEqual(['Storage', 'Sandboxes'])
})

it('only adds scoped pickers with eligible destinations and reports known counts', () => {
  const targets = [{ id: 'one', name: 'App' }]
  const all = [...products, settings]
  const groups = hostingGroups(all, { ...info, deployments: targets, variables: targets,
    jobs: targets, domains: targets, issues: '17+', waiting: 2 })
  const links = groups.flatMap((group) => group.links)
  expect(links.filter((link) => link.picker).map((link) => link.label)).toEqual(['Deployments', 'Variables', 'Jobs', 'Domains'])
  expect(links.find((link) => link.label === 'Issues')?.count).toBe('17+')
  expect(links.find((link) => link.label === 'Domains')?.count).toBe(2)
  expect(links.find((link) => link.label === 'Deployments')?.count).toBeUndefined()
  expect(groups.at(-1)?.links.map(({ label }) => label)).toEqual(['Integrations', 'Usage', 'Activity', 'Settings'])
  expect(hostingGroups(all.filter((p) => p.id !== 'sandboxes'), { ...info, domains: targets })
    .flatMap((group) => group.links).some((link) => link.picker)).toBe(false)
})
