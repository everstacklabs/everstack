import { Server } from 'lucide-react'
import { expect, it } from 'vitest'
import { canViewPath } from '@/hooks/auth/use-my-access'
import { pageResource } from '@/lib/page-resource'
import { hostingGroups } from './hosting-navigation'
import { hostingCommands, hostingSection, hostingTarget } from './hosting-targets'
import { buildProducts, productForPath } from './products'

const flags = { guardrails: false, catalog: false, customDomain: false, canManageBilling: false, badges: {} }
const { products, settings } = buildProducts({ ...flags, hostingRedesign: true })

it.each([undefined, false])('keeps the original navigation when hostingRedesign is %s', (hostingRedesign) => {
  const original = buildProducts({ ...flags, hostingRedesign }).products
  expect(original).toEqual(products.filter(({ id }) => id !== 'hosting'))
  expect(productForPath(original, '/hosting/shop/production')).toBeNull()
  expect(productForPath(original, '/sites')?.id).toBe('sandboxes')
  expect(productForPath(original, '/deployments/sandboxes/box/deployments')?.id).toBe('sandboxes')
})

const info = {
  name: 'Sample', databases: true, stores: [], sites: true,
  deployments: [], variables: [], jobs: [], domains: [],
}

it('uses the product navigation until a verified project owns the sidebar', () => {
  expect(productForPath(products, '/hosting/')?.id).toBe('hosting')
  expect(productForPath(products, '/hosting/')?.Icon).toBe(Server)
  expect(hostingGroups(products)).toEqual([])
  expect(hostingGroups(products, info)).toEqual([])
  expect(hostingGroups(products, { ...info, projects: [] })).toEqual([])
  expect(hostingGroups(products, { ...info, crumb: 'Storefront' })).toEqual([])
})

const projectInfo = { ...info, project: { id: 'p', slug: 'portal', scope: 'org' } }

it('only shows authorized project destinations, preserving the shortcuts to their original products', () => {
  const visible = products.filter((p) => p.id === 'hosting' || p.id === 'sandboxes')
  const groups = hostingGroups(visible, projectInfo)
  const links = groups.flatMap(({ links }) => links)
  expect(links.map(({ label }) => label)).toEqual([
    'Overview', 'Deployments', 'Environments', 'Variables', 'Databases', 'Storage', 'Jobs', 'Sandboxes',
    'Flags', 'Traffic', 'Domains', 'Firewall', 'Usage', 'Settings',
  ])
  expect(links.find((link) => link.label === 'Databases')).toMatchObject({ picker: 'stores', disabled: 'None' })
  expect(links.find((link) => link.label === 'Settings')?.disabled).toBe('Read only')
  for (const { href } of links.filter((link) => link.instance)) {
    expect(productForPath(products, href)?.id).not.toBe('hosting')
  }
})

it('shows the project groups and real resource counts without counting instance destinations', () => {
  const targets = [{ id: 'one', name: 'App' }]
  const all = [...products, settings]
  const groups = hostingGroups(all, { ...projectInfo, deployments: targets, variables: targets,
    jobs: targets, domains: targets, issues: '17+', waiting: 2 })
  expect(groups.map(({ name }) => name)).toEqual(['', 'Run', 'Watch', 'AI', 'Network', 'Project'])
  const links = groups.flatMap((group) => group.links)
  expect(links.filter((link) => link.picker && !link.disabled).map((link) => link.label))
    .toEqual(['Deployments', 'Variables', 'Jobs', 'Domains'])
  expect(links.find((link) => link.label === 'Issues')?.count).toBeUndefined()
  expect(links.find((link) => link.label === 'Domains')?.count).toBe(1)
  expect(links.find((link) => link.label === 'Deployments')?.count).toBe(1)
  expect(groups.at(-1)?.links.map(({ label }) => label)).toEqual(['Integrations', 'Usage', 'Activity', 'Settings'])
  expect(hostingGroups(all.filter((p) => p.id !== 'sandboxes'), { ...projectInfo, domains: targets })
    .flatMap((group) => group.links).some((link) => link.picker)).toBe(false)
})

it.each([
  '/hosting/apps/box', '/hosting/apps/box/releases/release', '/hosting/databases/orders',
])('keeps Hosting selected and requires sandbox page access for %s', (path) => {
  expect(productForPath(products, path)?.id).toBe('hosting')
  expect(pageResource(path)).toBe('sandboxes')
  expect(canViewPath({ enforced: true, permissions: ['sites.view'] }, path)).toBe(false)
  expect(canViewPath({ enforced: true, permissions: ['sandboxes.view'] }, path)).toBe(true)
  expect(productForPath(products, '/deployments/sandboxes/box/deployments')?.id).toBe('sandboxes')
})

it('uses the same app, release and database destinations in pickers and search', () => {
  const app = { id: 'web', name: 'Storefront' }
  const store = { id: 'pg', name: 'orders' }
  const release = { ...app, releaseId: '14' }
  const data = { ...info, deployments: [app], domains: [{ ...app, domain: 'shop.example' }],
    variables: [app], stores: [store], releases: [release] }
  const commands = hostingCommands(data)
  expect(commands.map((row) => row.target)).toEqual([
    hostingTarget('app', app), hostingTarget('stores', store), hostingTarget('release', release),
    hostingTarget('deployments', app), hostingTarget('variables', app), hostingTarget('domains', app),
  ])
  expect(commands[1].target).toEqual({ to: '/hosting/databases/$databaseId', params: { databaseId: 'pg' } })
  expect(commands[2].target).toEqual({ to: '/hosting/apps/$sandboxId/releases/$releaseId',
    params: { sandboxId: 'web', releaseId: '14' } })
  expect(commands[3].target).toMatchObject({ to: '/hosting/apps/$sandboxId', hash: 'releases' })
  expect(commands[4].target).toMatchObject({ to: '/hosting/apps/$sandboxId', search: { tab: 'variables' } })
  expect(commands[5].target).toMatchObject({ to: '/hosting/apps/$sandboxId', search: { tab: 'domains' } })
  expect(commands[5].keywords).toContain('shop.example')
  expect(hostingGroups(products, { ...data, project: projectInfo.project }).flatMap((group) => group.links).find((link) => link.label === 'Databases')?.picker).toBe('stores')
  expect(hostingTarget('jobs', app).to).toBe('/deployments/sandboxes/$sandboxId/automations')
})

it('selects the section for the visible tab or release, even with a stale fragment', () => {
  expect(hostingSection()).toBe('overview')
  expect(hostingSection('load')).toBe('overview')
  expect(hostingSection('settings')).toBe('overview')
  expect(hostingSection('logs', 'releases')).toBe('overview')
  expect(hostingSection('domains', 'releases')).toBe('domains')
  expect(hostingSection('variables')).toBe('variables')
  expect(hostingSection(undefined, 'releases')).toBe('deployments')
  expect(hostingSection(undefined, undefined, '14')).toBe('deployments')
})

it('keeps project pickers separate from instance shortcuts, including standalone sandboxes', () => {
  const project = { id: 'p', slug: 'portal', scope: 'org' }
  const data = { ...info, project, deployments: [{ id: 'web', name: 'Web' }], machines: [{ id: 'box', name: 'Dev' }],
    stores: [{ id: 'pg', name: 'Orders' }] }
  const groups = hostingGroups([...products, settings], data)
  const all = groups.flatMap(({ links }) => links)
  const instance = all.filter((link) => link.instance)
  expect(instance.map(({ label }) => label)).toEqual(expect.arrayContaining(['Storage', 'Functions', 'Agents']))
  expect(all.find((link) => link.label === 'Usage')?.disabled).toBe('Coming soon')
  const links = all.filter((link) => !link.instance && !link.disabled)
  expect(links.map(({ label }) => label)).toEqual(['Overview', 'Deployments', 'Databases', 'Sandboxes'])
  const commands = hostingCommands(data)
  expect(commands.find((row) => row.label === 'Sandbox')?.target).toEqual({
    to: '/hosting/$project/production', params: { project: 'portal' }, search: { sandbox: 'box' },
  })
  expect(hostingTarget('machines', { id: 'box', name: 'Dev' })).toEqual({
    to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: 'box' },
  })
  expect(commands.find((row) => row.label === 'App')?.target).toMatchObject({ state: { hostingProject: project } })
})

it('opens Project Usage only when the verified project grants usage', () => {
  const all = [...products, settings]
  const usage = (extra: object) => hostingGroups(all, { ...projectInfo, ...extra })
    .flatMap(({ links }) => links).find((link) => link.label === 'Usage')
  expect(usage({})).toMatchObject({ href: '', disabled: 'Coming soon' })
  expect(usage({ usage: false })).toMatchObject({ disabled: 'Coming soon' })
  expect(usage({ usage: false })?.page).toBeUndefined()
  const granted = usage({ usage: true })
  expect(granted).toMatchObject({ page: 'usage', href: '' })
  expect(granted?.disabled).toBeUndefined()
  expect(granted?.instance).toBeUndefined()
  // A project still being verified never offers the page.
  expect(usage({ project: undefined, pendingProject: true })).toMatchObject({ disabled: 'Coming soon' })
})
