import { expect, it } from 'vitest'
import { hostingGroups } from './hosting-navigation'
import { buildProducts, productForPath } from './products'


it('gives only the overview to Hosting and keeps existing destinations in their products', () => {
  expect(productForPath(products, '/hosting/')?.id).toBe('hosting')
  const groups = hostingGroups(products, true, true)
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
  const grouped = hostingGroups(visible, false, false)
  expect(grouped.map(({ name }) => name)).toEqual(['', 'Run'])
  expect(grouped[1].links.map(({ label }) => label)).toEqual(['Storage', 'Sandboxes'])
})
