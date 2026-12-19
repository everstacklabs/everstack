// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { DeploymentsAnswered, DeploymentsNav, DeploymentsSettled, HostingRedesign } from '@/lib/hosting-redesign'

// The real useConsoleNav, over the capability answer the layout provides.
const identity = ['https://gw.test', 'org-1', 'user-1'] as const
vi.mock('@/hooks/use-hosting-capabilities', () => ({ useHostingIdentity: () => identity }))
vi.mock('./use-displayed-pathname', () => ({ useDisplayedPathname: () => '/deployments/studio' }))
vi.mock('@/hooks/use-features', () => ({ useFeatureSet: () => undefined }))
vi.mock('@/hooks/auth', () => ({ usePermissions: () => ({ can: () => false }) }))
vi.mock('@/hooks/auth/use-my-access', async (load) => ({ ...await load<object>(), useMyAccess: () => ({ data: undefined }) }))
vi.mock('@/hooks/license/use-license-status', () => ({
  licenseKeys: { status: () => ['license'] }, useIsCommunityEdition: () => false, useLicenseStatus: () => ({ data: undefined }),
}))

const { useConsoleNav } = await import('./use-console-nav')
const { buildProducts } = await import('./products')

const SEEN = 'deployments-nav-seen:' + JSON.stringify(identity)
const unlisted = ['observability', 'gateway', 'evaluations', 'agents', 'sandboxes', 'functions', 'memory']
type Answer = { settled: boolean; answered: boolean; redesign: boolean; nav: boolean }
const waiting: Answer = { settled: false, answered: false, redesign: false, nav: false }
const failed: Answer = { settled: true, answered: false, redesign: false, nav: false }
const off: Answer = { settled: true, answered: true, redesign: false, nav: false }
const on: Answer = { settled: true, answered: true, redesign: true, nav: true }

let storage: Map<string, string>
beforeEach(() => {
  storage = new Map()
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => storage.set(k, v), removeItem: (k: string) => storage.delete(k),
  })
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

/** One page load: every list it draws as the answer arrives, frame by frame. */
function load(...answers: Answer[]) {
  const client = new QueryClient()
  let now = answers[0]
  const frames: string[] = []
  const held: unknown[] = []
  const view = renderHook(() => {
    const nav = useConsoleNav()
    frames.push(nav.products.map((p) => p.id).join())
    held.push((nav as { hold?: unknown }).hold)
  }, {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <HostingRedesign value={now.redesign}><DeploymentsNav value={now.nav}>
          <DeploymentsSettled value={now.settled}><DeploymentsAnswered value={now.answered}>{children}</DeploymentsAnswered></DeploymentsSettled>
        </DeploymentsNav></HostingRedesign>
      </QueryClientProvider>
    ),
  })
  for (const next of answers.slice(1)) { now = next; view.rerender() }
  view.unmount()
  // Nothing is ever a placeholder.
  expect(held.every((h) => h === undefined)).toBe(true)
  return frames.filter((f, i) => f !== frames[i - 1])
}

const listed = buildProducts({ hostingRedesign: true, deploymentsNav: true, guardrails: false, customDomain: false, catalog: false, canManageBilling: false, badges: {} })
  .products.map((p) => p.id).join()

it('draws the original list from the first frame on an instance without the nav, on every load', () => {
  expect(load(waiting, off)).toEqual([unlisted.join()])
  expect(load(waiting, off)).toEqual([unlisted.join()])
})

it('swaps once per browser on a listed instance, then draws the remembered nav with nothing moving', () => {
  expect(load(waiting, on)).toEqual([unlisted.join(), listed])
  expect(load(waiting, on)).toEqual([listed])
  expect(load(waiting, on)).toEqual([listed])
})

it('keeps what it remembers when the capability read fails', () => {
  load(waiting, on)
  load(waiting, failed)
  expect(storage.get(SEEN)).toBe('1')
  expect(load(waiting, on)).toEqual([listed])
})
