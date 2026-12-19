// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useDeploymentsEntry } from '@/components/deployments-live/use-deployments'
import { setActiveOrgId } from '@/lib/active-org'
import { useHostingRolloutFlags } from './use-hosting-capabilities'

const key = [window.location.origin, 'org-1', 'user-1'] as const
vi.mock('./auth/use-auth', () => ({ useSession: () => ({ data: { user: { user: { id: 'user-1' }, organizations: [{ id: 'org-1' }] } } }) }))

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' } })

beforeEach(() => { client = new QueryClient(); setActiveOrgId('org-1') })
afterEach(() => { cleanup(); setActiveOrgId(null); vi.unstubAllGlobals() })

describe('the two Deployments switches', () => {
  // Neither needs the other, and both need the nav.
  it.each([
    [true, false, false], [true, true, false], [true, false, true], [true, true, true],
    [false, true, true],
  ])('nav %s, pages %s, personal %s', async (nav, pages, personal) => {
    let down = false
    vi.stubGlobal('fetch', vi.fn(async () => (down
      ? json({}, 503)
      : json({ enabled: true, hosting_redesign: true, deployments_nav: nav, deployments_pages: pages, deployments_personal: personal }))))
    const { result } = renderHook(() => useHostingRolloutFlags(key), { wrapper })
    await waitFor(() => expect(result.current.answered).toBe(true))
    const want = { deployments: nav, pages: nav && pages, personal: nav && personal }
    expect(result.current).toMatchObject(want)
    // A read that fails later takes nothing back, and turns nothing on.
    down = true
    await client.refetchQueries({ queryKey: ['hosting-capabilities'] })
    await waitFor(() => expect(result.current.answered).toBe(false))
    expect(result.current).toMatchObject(want)
  })
})

describe('the visit', () => {
  it('for someone else is not asked again, reads the session again, and still shows the page', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      const path = new URL(url, 'https://gw.test').pathname
      asked.push(path)
      return path.endsWith('/me/visit') ? json({ error: 'signed in as another person' }, 409) : json({ now: '', since: '', cards: [] })
    }))
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    const { result } = renderHook(() => useDeploymentsEntry('24h'), { wrapper })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(asked.filter((path) => path.endsWith('/me/visit'))).toHaveLength(1)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['auth', 'session'] })
  })
})
