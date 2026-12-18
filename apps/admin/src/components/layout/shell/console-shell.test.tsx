// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterContextProvider, RouterProvider } from '@tanstack/react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SIDEBAR_WIDTH, useSidebarStore } from '@/stores/sidebar-store'
import { ProductionPage } from '@/components/hosting/project-overview'
import { emptyHosting, serviceProject, usePublishDetail } from '@/components/hosting/project-navigation'
import type { Environment } from '@/server/hosting-projects'
import { ConsoleShell } from './console-shell'
import { BarSwitcher } from './bar-menu'
import { usePublishHosting, type HostingInfo } from './hosting-scope'
import { activePage, activeTab, buildProducts, productForPath } from './products'

const state = vi.hoisted(() => ({ path: '/hosting', desktop: true, enabled: true, hold: undefined as number | undefined }))
vi.mock('./use-console-nav', () => ({
  useConsoleNav() {
    const { products, settings } = buildProducts({
      hostingRedesign: state.enabled, guardrails: false, catalog: false, customDomain: false, canManageBilling: false, badges: {},
    })
    const current = productForPath(products, state.path)
    return { pathname: state.path, products, settings, current, page: activePage(current, state.path), tab: activeTab(current, state.path), hold: state.hold }
  },
}))
vi.mock('./signals', () => ({
  useAssistantItems: () => ({ shown: [], total: 0 }),
  useStack: () => ({ items: [{ kind: 'agent', id: 'agent', name: 'Support' }], setup: [] }),
}))
vi.mock('@/hooks/use-hosting-capabilities', async (load) => ({
  ...await load<typeof import('@/hooks/use-hosting-capabilities')>(),
  useHostingIdentity: () => ['gateway', 'org', 'user'],
}))
vi.mock('@/hooks/auth', () => ({ useSession: () => ({ data: { user: { organizations: [{ name: 'Acme' }] } } }) }))
vi.mock('@/hooks/license/use-license-status', () => ({ useLicenseStatus: () => ({}) }))
vi.mock('@/hooks/license/use-trial-status', () => ({ useTrialStatus: () => ({}) }))
vi.mock('@/hooks/use-gateway-version', () => ({ useGatewayVersion: () => ({}) }))
vi.mock('@/hooks/ee/use-feature-gate', () => ({ useFeatureGate: () => ({ isBlocked: false }) }))
vi.mock('@/hooks/evaluations/use-annotations', () => ({ useAnnotationQueues: () => ({}) }))
vi.mock('../sidebar/user-menu', () => ({ UserMenu: () => <button>Account</button> }))
vi.mock('../topbar/topbar-actions', () => ({ TopbarActions: () => null }))
vi.mock('./ask-palette', () => ({
  AskPalette: ({ open, findHosting }: { open: boolean; findHosting: boolean }) =>
    open && <div role="dialog">{findHosting ? 'Find resources' : 'Ask the assistant'}</div>,
}))
vi.mock('@iconify/react', () => ({ Icon: ({ icon }: { icon: string }) => <svg data-icon={icon} /> }))

const home: HostingInfo = {
  name: 'Acme', start: vi.fn(), projects: [{ id: 'p', name: 'Shop', slug: 'shop' }],
  databases: false, stores: [], sites: false, deployments: [], variables: [], jobs: [], domains: [],
}
const project: HostingInfo = {
  ...home, projects: undefined, name: 'Shop', project: { id: 'p', slug: 'shop', scope: 'org' },
  switcher: <BarSwitcher>Shop</BarSwitcher>, environmentSwitcher: <BarSwitcher>Production</BarSwitcher>,
  deployments: [{ name: 'Storefront', id: 'store' }], crumb: 'Storefront',
}

function Page({ info }: { info: HostingInfo }) {
  usePublishHosting(info)
  return <main>Page</main>
}

function visit(path: string, info = home) {
  state.path = path
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory({ initialEntries: [path] }) })
  return render(
    <RouterContextProvider router={router}>
      <ConsoleShell><Page info={info} /></ConsoleShell>
    </RouterContextProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  state.desktop = true
  state.enabled = true
  state.hold = undefined
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('matchMedia', (media: string) => ({
    matches: state.desktop, media, addEventListener() {}, removeEventListener() {},
  }))
  useSidebarStore.persist.setOptions({ storage: { getItem: () => null, setItem() {}, removeItem() {} } })
  useSidebarStore.setState({ width: SIDEBAR_WIDTH.default, collapsed: false })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function mainNavigation() {
  return within(screen.getByRole('navigation', { name: 'Main' }))
}

function shellMetrics(active: string, label: string) {
  const nav = mainNavigation()
  const row = nav.getByRole('link', { name: active })
  const header = screen.getByRole('banner')
  const org = within(header).getByRole('button', { name: 'Acme' })
  expect(org.querySelector('[data-icon="lucide:chevrons-up-down"]')).toBeTruthy()
  expect(within(header).getByRole('button', { name: 'Help' })).toBeTruthy()
  expect(row.getAttribute('aria-current')).toBe('page')
  return [
    header.className, org.className, screen.getByRole('navigation', { name: 'Main' }).className,
    screen.getByRole('separator', { name: 'Resize sidebar' }).getAttribute('aria-valuenow'),
    [...row.classList].filter((name) => name !== 'active'),
    [...row.querySelector('svg')!.classList].filter((name) => !name.startsWith('lucide-')),
    nav.getByText(label).closest('div')?.className,
  ]
}

it('uses the Agents shell on home and standalone pages, and its exact row and label styles in a project', () => {
  visit('/deployments/studio')
  const reference = shellMetrics('Agents', 'Products')
  cleanup()
  for (const path of ['/hosting', '/hosting/apps/web', '/hosting/apps/web/releases/1', '/hosting/databases/orders']) {
    visit(path, path === '/hosting' ? home : { ...home, projects: undefined, crumb: 'Web' })
    const nav = mainNavigation()
    expect(shellMetrics('Hosting', 'Products')).toEqual(reference)
    expect(nav.getByText('Your stack')).toBeTruthy()
    expect(nav.getByText('Sandboxes')).toBeTruthy()
    expect(nav.getByText('Settings')).toBeTruthy()
    expect(nav.queryByText('Shop')).toBeNull()
    fireEvent.click(nav.getByText('Ask or go to…'))
    expect(screen.getByRole('dialog').textContent).toBe('Ask the assistant')
    cleanup()
  }
  const start = vi.fn()
  visit('/hosting/apps/store', { ...project, start })
  expect(shellMetrics('Overview', 'Run')).toEqual(reference)
  const bar = within(screen.getByRole('banner'))
  for (const name of ['Shop', 'Production']) {
    expect(bar.getByRole('button', { name }).className).toBe(bar.getByRole('button', { name: 'Acme' }).className)
  }
  expect(bar.getByText('Storefront')).toBeTruthy()
  const nav = mainNavigation()
  expect(nav.getByRole('link', { name: 'All projects' }).getAttribute('href')).toBe('/hosting')
  expect(nav.getByRole<HTMLButtonElement>('button', { name: /Environments Coming soon/ }).disabled).toBe(true)
  expect(nav.queryByText('Products')).toBeNull()
  fireEvent.click(nav.getByText('Find in Shop'))
  expect(start).toHaveBeenCalledOnce()
})

it.each(['/hosting', '/hosting/apps/web', '/hosting/databases/orders'])('keeps Ask shortcuts on %s even with a start action', (path) => {
  visit(path, home)
  expect(fireEvent.keyDown(document, { key: '/' })).toBe(true)
  expect(screen.queryByRole('dialog')).toBeNull()
  fireEvent.keyDown(document, { key: 'k', metaKey: true })
  expect(screen.getByRole('dialog').textContent).toBe('Ask the assistant')
  fireEvent.keyDown(document, { key: 'k', ctrlKey: true })
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(home.start).not.toHaveBeenCalled()
})

it('keeps project shortcuts local and leaves slash alone in a text field', () => {
  const start = vi.fn()
  visit('/hosting/shop/production', { ...project, start })
  fireEvent.keyDown(document, { key: 'k', metaKey: true })
  fireEvent.keyDown(document, { key: '/' })
  const input = document.createElement('input')
  document.body.append(input)
  fireEvent.keyDown(input, { key: '/' })
  input.remove()
  expect(start).toHaveBeenCalledTimes(2)
  expect(screen.queryByRole('dialog')).toBeNull()
})

it.each([false, true])('preserves the project navigation while its data loads (collapsed %s)', (collapsed) => {
  useSidebarStore.setState({ collapsed })
  visit('/hosting/reports/production', {
    ...home, name: 'reports', projects: undefined, start: undefined, pendingProject: true,
    switcher: <BarSwitcher disabled>reports</BarSwitcher>, environmentSwitcher: <BarSwitcher disabled>Production</BarSwitcher>,
  })
  const nav = mainNavigation()
  expect(nav.getByRole('link', { name: 'All projects' })).toBeTruthy()
  expect(nav.queryByText('Your stack')).toBeNull()
  expect(nav.queryByText('Ask or go to…')).toBeNull()
  for (const name of [/Find in reports/, /Overview/, /Deployments/, /Settings/]) {
    expect(nav.getByRole<HTMLButtonElement>('button', { name }).disabled).toBe(true)
  }
  expect(within(screen.getByRole('banner')).getByText('reports')).toBeTruthy()
})

it.each([false, true])('uses the saved width, rail and reset on Hosting (project %s)', (scoped) => {
  useSidebarStore.setState({ width: 308 })
  visit(scoped ? '/hosting/shop/production' : '/hosting', scoped ? project : home)
  const handle = screen.getByRole('separator', { name: 'Resize sidebar' })
  const width = () => handle.closest('aside')?.style.getPropertyValue('--es-sidebar-w')
  expect(width()).toBe('308px')
  fireEvent.keyDown(handle, { key: 'ArrowLeft' })
  expect(width()).toBe('292px')
  fireEvent.doubleClick(handle)
  expect(width()).toBe(SIDEBAR_WIDTH.default + 'px')
  fireEvent.keyDown(window, { key: '\\', ctrlKey: true })
  expect(handle.getAttribute('aria-valuetext')).toBe('Collapsed')
  expect(mainNavigation().getByRole('link', { name: scoped ? 'Overview' : 'Hosting' })).toBeTruthy()
  expect(!!mainNavigation().queryByText('All projects')).toBe(scoped)
})

it.each([false, true])('opens the shared phone drawer and dismisses it for a search (project %s)', async (scoped) => {
  state.desktop = false
  const start = vi.fn()
  visit(scoped ? '/hosting/shop/production' : '/hosting', { ...(scoped ? project : home), start })
  expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Open navigation' }))
  const drawer = await screen.findByRole('dialog', { name: 'Navigation' })
  expect(within(drawer).getByRole('button', { name: 'Close navigation' })).toBeTruthy()
  fireEvent.click(mainNavigation().getByText(scoped ? 'Find in Shop' : 'Ask or go to…'))
  expect(screen.queryByRole('dialog', { name: 'Navigation' })).toBeNull()
  await waitFor(() => expect(start).toHaveBeenCalledTimes(scoped ? 1 : 0))
  if (!scoped) expect(screen.getByText('Ask the assistant')).toBeTruthy()
})

// Drawer actions lose their triggers when the drawer closes. Settings still
// has a permanent trigger on the page.
it.each([
  ['New project', 'Open navigation'],
  ['Find in Shop', 'Open navigation'],
  ['Settings', 'Project settings'],
  ['Rename project', 'Project settings'],
])('restores focus after %s from the drawer to %s', async (action, target) => {
  state.desktop = false
  state.path = '/hosting/shop/production'
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory({ initialEntries: [state.path] }) })
  const client = new QueryClient()
  const key = ['gateway', 'org', 'user']
  const shop = { name: 'Shop', slug: 'shop', id: 'p', revision: 1, production_id: 'prod' }
  client.setQueryData(['hosting-capabilities', ...key], { redesign: true, enabled: true, write: true, place: false })
  client.setQueryData(['hosting-projects', ...key], [shop])
  client.setQueryData(['hosting-production', ...key, 'shop'], {
    project: shop, id: 'prod', kind: 'production', slug: 'production', components: [], links: [],
  })
  render(<QueryClientProvider client={client}>
    <RouterContextProvider router={router}>
      <ConsoleShell><ProductionPage slug="shop" /></ConsoleShell>
    </RouterContextProvider>
  </QueryClientProvider>)
  const opener = screen.getByRole('button', { name: 'Open navigation' })
  opener.focus()
  fireEvent.click(opener)
  const drawer = await screen.findByRole('dialog', { name: 'Navigation' })
  if (action === 'New project' || action === 'Find in Shop') {
    const creating = action === 'New project'
    const trigger = within(drawer).getByRole('button', { name: creating ? 'Switch project, Shop' : /Find in Shop/ })
    if (creating) {
      fireEvent.keyDown(trigger, { key: 'Enter' })
      fireEvent.click(await screen.findByRole('menuitem', { name: 'New project' }))
    } else fireEvent.click(trigger)
    const panel = await screen.findByRole('dialog', { name: creating ? 'New project' : 'Add to Shop' })
    expect(trigger.isConnected).toBe(false)
    const close = within(panel).getByRole('button', { name: 'Close' })
    // A pointer press focuses Close before click. fireEvent.click alone skips
    // this step and can hide an attempted focus return while the trap is live.
    close.focus()
    fireEvent.click(close)
  } else {
    fireEvent.click(within(drawer).getByRole('button', { name: 'Settings' }))
    const rename = await screen.findByRole('menuitem', { name: 'Rename project' })
    if (action === 'Settings') fireEvent.keyDown(rename, { key: 'Escape' })
    else {
      fireEvent.click(rename)
      const dialog = within(await screen.findByRole('dialog', { name: 'Rename project' }))
      fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
    }
  }
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: target })))
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByRole('menu')).toBeNull()
})

it('opens project settings from a service drawer and restores focus on the destination page', async () => {
  state.desktop = false
  state.path = '/hosting/databases/orders'
  const key = ['gateway', 'org', 'user']
  const caps = { redesign: true, enabled: true, write: true, place: false, production: false, remove: false }
  const env: Environment = {
    project: { name: 'Shop', slug: 'shop', id: 'p', revision: 1, production_id: 'prod' },
    id: 'prod', kind: 'production', slug: 'production', links: [], truncated: false,
    components: [{ id: 'db', name: 'Orders', slug: 'orders', service_id: 'orders', kind: 'postgres', placement: 'placed', database_status: 'ready' }],
  }
  const client = new QueryClient()
  client.setQueryData(['hosting-capabilities', ...key], caps)
  client.setQueryData(['hosting-production', ...key, 'shop'], env)
  const detail = serviceProject(env, env.components[0], caps, JSON.stringify(key))
  function DatabasePage() {
    const palette = usePublishDetail(emptyHosting, detail)
    return <main>Orders{palette}</main>
  }
  const root = createRootRoute({ component: () => <ConsoleShell><Outlet /></ConsoleShell> })
  const routeTree = root.addChildren([
    createRoute({ getParentRoute: () => root, path: '/hosting/databases/$id', component: DatabasePage }),
    createRoute({ getParentRoute: () => root, path: '/hosting/$project/production', component: () => <ProductionPage slug="shop" /> }),
  ])
  const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [state.path] }) })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Open navigation' }))
  const drawer = await screen.findByRole('dialog', { name: 'Navigation' })
  fireEvent.click(within(drawer).getByRole('button', { name: 'Settings' }))
  const rename = await screen.findByRole('menuitem', { name: 'Rename project' })
  expect(router.state.location.pathname).toBe('/hosting/shop/production')
  expect(screen.queryByRole('dialog', { name: 'Navigation' })).toBeNull()
  fireEvent.keyDown(rename, { key: 'Escape' })
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Project settings' })))
  expect(document.body.style.pointerEvents).not.toBe('none')
})

it('hides the rail hint while choosing a deployment with the keyboard', async () => {
  useSidebarStore.setState({ collapsed: true })
  visit('/hosting/shop/production', project)
  const trigger = mainNavigation().getByRole('button', { name: 'Deployments' })
  trigger.focus()
  await waitFor(() => expect(document.querySelector('[data-hover-panel]')).toBeTruthy())
  fireEvent.keyDown(trigger, { key: 'Enter' })
  await screen.findByRole('menuitem', { name: 'Storefront' })
  await waitFor(() => expect(document.querySelector('[data-hover-panel]')).toBeNull(), { timeout: 500 })
})

it('releases the phone drawer after choosing a project deployment', async () => {
  state.desktop = false
  visit('/hosting/shop/production', project)
  fireEvent.click(screen.getByRole('button', { name: 'Open navigation' }))
  fireEvent.keyDown(mainNavigation().getByRole('button', { name: /Deployments/ }), { key: 'Enter' })
  const service = await screen.findByRole('menuitem', { name: 'Storefront' })
  expect(service.getAttribute('href')).toBe('/hosting/apps/store#releases')
  fireEvent.click(service)
  expect(screen.queryByRole('dialog', { name: 'Navigation' })).toBeNull()
  expect(document.body.style.pointerEvents).not.toBe('none')
  fireEvent.click(screen.getByRole('button', { name: 'Open navigation' }))
  expect(await screen.findByRole('dialog', { name: 'Navigation' })).toBeTruthy()
})

it.each([false, true])('leaves the ordinary product shell untouched when the Hosting gate is off (collapsed %s)', (collapsed) => {
  state.enabled = false
  useSidebarStore.setState({ collapsed })
  visit('/deployments/studio', project)
  const nav = mainNavigation()
  expect(nav.queryByText('Hosting')).toBeNull()
  expect(nav.queryByText('All projects')).toBeNull()
  expect(nav.getByRole('link', { name: 'Sandboxes' })).toBeTruthy()
  expect(screen.queryByText('Production')).toBeNull()
  expect(document.querySelector('[data-hosting-content]')).toBeNull()
})

it('holds the products the Deployments nav may replace on a first load, then draws them once', () => {
  state.enabled = false
  state.hold = products.findIndex((p) => p.id === 'sandboxes')
  visit('/deployments/studio')
  let nav = mainNavigation()
  const section = nav.getByRole('region', { name: 'Products' })
  expect(section.getAttribute('aria-busy')).toBe('true')
  for (const label of ['Observability', 'Gateway', 'Evaluations', 'Agents']) expect(nav.getByRole('link', { name: label })).toBeTruthy()
  for (const label of ['Sandboxes', 'Functions', 'Memory']) expect(nav.queryByRole('link', { name: label })).toBeNull()
  // One placeholder per held row, each a row's height and shape.
  const held = section.querySelectorAll('div[aria-hidden="true"]')
  expect(held).toHaveLength(products.length - state.hold)
  for (const row of held) expect(row.className).toContain('h-[30px]')
  cleanup()

  state.hold = undefined
  visit('/deployments/studio')
  nav = mainNavigation()
  expect(nav.getByRole('region', { name: 'Products' }).getAttribute('aria-busy')).toBeNull()
  for (const label of ['Sandboxes', 'Functions', 'Memory']) expect(nav.getByRole('link', { name: label })).toBeTruthy()
})
