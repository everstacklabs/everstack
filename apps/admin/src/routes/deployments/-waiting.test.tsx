// @vitest-environment jsdom
// /deployments and /deployments/projects over the real layout, capability
// read, marker and routes, with only the network faked. An instance never
// confirmed to have Deployments behaves as it did before the pages existed,
// also when reads fail; a person known to have them is told we are waiting.
import type { PropsWithChildren } from 'react'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRouteWithContext, createRoute, createRouter, Outlet, RouterProvider, useLocation } from '@tanstack/react-router'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { PageAccess } from '@/components/auth/page-access'
import { myAccessKey } from '@/hooks/auth/use-my-access'
import { setActiveOrgId } from '@/lib/active-org'

const GATEWAY = 'https://gw.example.test'
const session = { authenticated: true, user: { user: { id: 'member' }, organizations: [{ id: 'first' }] } }
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/use-onboarding-sync', () => ({ useOnboardingSync: () => {} }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => GATEWAY }))
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({ data: session }) }))
vi.mock('@/hooks/use-features', () => ({ useFeatureSet: () => undefined }))
vi.mock('@/hooks/auth', () => ({ usePermissions: () => ({ can: () => false }) }))
vi.mock('@/hooks/license/use-license-status', () => ({
  licenseKeys: { status: () => ['license'] }, useIsCommunityEdition: () => false, useLicenseStatus: () => ({ data: undefined }),
}))
// The real nav hook writes the marker.
vi.mock('@/components/layout/shell/console-shell', async () => {
  const { useConsoleNav } = await import('@/components/layout/shell/use-console-nav')
  const { HostingScope } = await import('@/components/layout/shell/hosting-scope')
  const { useHostingRedesign } = await import('@/lib/hosting-redesign')
  function ConsoleShell({ children }: PropsWithChildren) {
    useConsoleNav()
    return useHostingRedesign() ? <HostingScope>{children}</HostingScope> : <>{children}</>
  }
  return { ConsoleShell }
})
vi.mock('@/components/deployments-live/deployments-live', () => ({ DeploymentsLive: () => <h1>Entry</h1> }))
vi.mock('@/components/hosting/project-list', () => ({ ProjectList: () => <h1>Project list</h1> }))
vi.mock('@/components/hosting/hosting-skeleton', () => ({ HostingSkeleton: () => <p>Skeleton</p> }))

const { MainLayout } = await import('@/components/layout/main-layout')
const { Route: Index } = await import('./index')
const { Route: Projects } = await import('./projects')

const seen = (org = 'first', user = 'member', gateway = GATEWAY) => 'deployments-nav-seen:' + JSON.stringify([gateway, org, user])
const NOTICE = /Still waiting for this instance to answer/
const on = async () => Response.json({ enabled: true, hosting_redesign: true, deployments_nav: true })
const off = async () => Response.json({ enabled: true, hosting_redesign: true, deployments_nav: false })
const slow = () => new Promise<Response>(() => {})
const FAILED: [string, () => Promise<Response>][] = [
  ['500', async () => new Response(null, { status: 500 })],
  ['network error', async () => { throw new TypeError('Failed to fetch') }],
  ['unreadable body', async () => new Response('<html>')],
]

let read: () => Promise<Response>
let storage: Map<string, string>
let client: QueryClient
beforeAll(async () => {
  for (const { options } of [Index, Projects]) await (options.component as { preload?: () => Promise<void> }).preload?.()
}, 30_000)
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  storage = new Map()
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => storage.set(k, v), removeItem: (k: string) => storage.delete(k),
  })
  vi.stubGlobal('fetch', vi.fn(() => read()))
  vi.stubGlobal('scrollTo', vi.fn())
  setActiveOrgId('first')
  client = new QueryClient()
  client.setQueryData(['auth', 'session'], session)
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  setActiveOrgId(null)
})

const flush = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
/** Time passes, and then a read started by what it drew also answers. */
const pass = async (ms = 0) => { await flush(ms); await flush(0) }

async function open(path: string, first: () => Promise<Response>, permissions?: string[]) {
  read = first
  client.setQueryData([...myAccessKey, GATEWAY, 'first'], { enforced: !!permissions, permissions: permissions ?? [] })
  const root = createRootRouteWithContext<{ queryClient: QueryClient }>()({
    component: () => <MainLayout><PageAccess pathname={useLocation().pathname}><Outlet /></PageAccess></MainLayout>,
  })
  const at = (route: unknown, path: string) => (route as { update: (o: object) => never }).update({ id: path, path, getParentRoute: () => root })
  const plain = (path: string, text: string) => createRoute({ getParentRoute: () => root, path, component: () => <h1>{text}</h1> })
  const router = createRouter({
    routeTree: root.addChildren([at(Index, '/deployments/'), at(Projects, '/deployments/projects'), plain('/deployments/studio', 'Studio'), plain('/sites', 'Sites')]),
    history: createMemoryHistory({ initialEntries: [path] }),
    context: { queryClient: client },
  })
  render(<QueryClientProvider client={client}><RouterProvider router={router as never} /></QueryClientProvider>)
  await pass()
  return router
}

const PAGES = [
  { path: '/deployments', shown: 'Entry', without: 'Studio' },
  { path: '/deployments/projects', shown: 'Project list', without: 'Not Found' },
]

describe.each(PAGES)('$path', ({ path, shown, without }) => {
  const studio = path === '/deployments'

  describe('for a person never confirmed to have it', () => {
    it('opens on an on answer', async () => {
      await open(path, on)
      expect(screen.getByText(shown)).toBeTruthy()
      expect(storage.get(seen())).toBe('1')
    })

    it.each([['404', async () => new Response(null, { status: 404 })], ...FAILED] as typeof FAILED)('a %s goes where it always did, at once', async (_, first) => {
      await open(path, first)
      expect(screen.getByText(without)).toBeTruthy()
      await pass(60_000)
      expect(screen.getByText(without)).toBeTruthy()
      expect(screen.queryByText(NOTICE)).toBeNull()
    })

    it('a slow read shows the loading state, never the notice', async () => {
      await open(path, slow)
      await pass(1_999)
      expect(screen.getByText('Skeleton')).toBeTruthy()
      await pass(1)
      // Studio after two seconds; the project list waits for the read.
      expect(screen.getByText(studio ? 'Studio' : 'Skeleton')).toBeTruthy()
      await pass(10_000)
      expect(screen.getByText(studio ? 'Studio' : 'Skeleton')).toBeTruthy()
      expect(screen.queryByText(NOTICE)).toBeNull()
    })

    it('a click while the read is slow waits no longer than a load', async () => {
      const router = await open('/sites', slow)
      await pass(1_000)
      await act(async () => { void router.navigate({ to: path as never }); await vi.advanceTimersByTimeAsync(0) })
      expect(screen.getByText('Skeleton')).toBeTruthy()
      await pass(2_000)
      expect(screen.getByText(studio ? 'Studio' : 'Skeleton')).toBeTruthy()
    })

    it('a failed read followed by a good one', async () => {
      await open(path, FAILED[0][1])
      expect(screen.getByText(without)).toBeTruthy()
      read = on
      await pass(31_000)
      // Studio was the answer; the project list appears where it is.
      expect(screen.getByText(studio ? 'Studio' : shown)).toBeTruthy()
    })

    it.each([
      ['another person', seen('first', 'someone-else')], ['another organization', seen('second')], ['another gateway', seen('first', 'member', 'https://other.example.test')],
    ])('the marker of %s is not used', async (_, key) => {
      storage.set(key, '1')
      await open(path, FAILED[0][1])
      expect(screen.getByText(without)).toBeTruthy()
      expect(storage.get(key)).toBe('1')
    })

    it('works without site storage', async () => {
      vi.stubGlobal('localStorage', { getItem: () => { throw new Error('denied') }, setItem: () => { throw new Error('denied') } })
      await open(path, FAILED[0][1])
      expect(screen.getByText(without)).toBeTruthy()
    })
  })

  describe('for a person known to have it', () => {
    beforeEach(() => { storage.set(seen(), '1') })

    it('a 404 is an answer: off, and remembered', async () => {
      await open(path, async () => new Response(null, { status: 404 }))
      expect(screen.getByText(without)).toBeTruthy()
      expect(storage.get(seen())).toBe('0')
      // A blip after a confirmed off does not bring the notice back.
      read = FAILED[0][1]
      await pass(60_000)
      expect(screen.getByText(without)).toBeTruthy()
    })

    it.each([...FAILED, ['slow read', slow]] as typeof FAILED)('a %s waits, says so, and keeps the marker', async (_, first) => {
      await open(path, first)
      expect(screen.getByText('Skeleton')).toBeTruthy()
      await pass(2_000)
      expect(screen.getByText(NOTICE)).toBeTruthy()
      expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy()
      expect(screen.queryByRole('link', { name: 'Go to Studio' })?.getAttribute('href')).toBe(studio ? '/deployments/studio' : undefined)
      await pass(65_000)
      expect(screen.getByText(NOTICE)).toBeTruthy()
      expect(storage.get(seen())).toBe('1')
    })

    it.each([['on', on, shown, '1'], ['off', off, without, '0']] as const)('Try again after a failed read: %s', async (_, next, text, marker) => {
      await open(path, FAILED[0][1])
      await pass(2_000)
      read = next
      fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
      await pass()
      expect(screen.getByText(text)).toBeTruthy()
      expect(storage.get(seen())).toBe(marker)
    })

    it('a failed read followed by a good one opens by itself', async () => {
      await open(path, FAILED[0][1])
      await pass(2_000)
      read = on
      await pass(31_000)
      expect(screen.getByText(shown)).toBeTruthy()
      expect(screen.queryByText(NOTICE)).toBeNull()
    })

    it('a held on counts without the marker', async () => {
      storage.clear()
      client.setQueryData(['hosting-capabilities', GATEWAY, 'first', 'member'], { redesign: true, enabled: true, feature: (name: string) => name === 'deployments_nav' })
      await open(path, FAILED[0][1])
      await pass(2_000)
      expect(screen.getByText(NOTICE)).toBeTruthy()
    })

    it('a held off outranks a marker that could not be updated', async () => {
      vi.stubGlobal('localStorage', { getItem: (k: string) => storage.get(k) ?? null, setItem: () => { throw new Error('full') } })
      await open(path, off)
      read = FAILED[0][1]
      await pass(60_000)
      expect(screen.getByText(without)).toBeTruthy()
      expect(storage.get(seen())).toBe('1')
    })

    it('an open page stays through failed refreshes', async () => {
      await open(path, on)
      read = FAILED[0][1]
      await pass(60_000)
      expect(screen.getByText(shown)).toBeTruthy()
      expect(storage.get(seen())).toBe('1')
    })
  })
})

describe('/deployments for a role that may read it but not Studio', () => {
  const role = ['sandboxes.view']
  it('known to have it: waits instead of refusing', async () => {
    storage.set(seen(), '1')
    await open('/deployments', FAILED[0][1], role)
    await pass(2_000)
    expect(screen.getByText(NOTICE)).toBeTruthy()
  })
  it('never confirmed: the role notice, as before', async () => {
    await open('/deployments', FAILED[0][1], role)
    expect(screen.getByText(/Your role cannot view this page/)).toBeTruthy()
  })
})
