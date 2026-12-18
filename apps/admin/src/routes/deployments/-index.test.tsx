// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { isRedirect } from '@tanstack/react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { DeploymentsNav, DeploymentsSettled } from '@/lib/hosting-redesign'

const caps = vi.hoisted(() => ({ read: (async () => ({})) as () => Promise<unknown> }))
vi.mock('@/server/hosting-policy', async (original) => ({
  ...(await original<typeof import('@/server/hosting-policy')>()),
  projectCapabilities: () => caps.read(),
}))
vi.mock('@/lib/active-org', async (original) => ({
  ...(await original<typeof import('@/lib/active-org')>()),
  getActiveOrgId: () => 'org',
}))

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  Navigate: ({ to }: { to: string }) => <p data-testid="navigate">{to}</p>,
}))
vi.mock('@/components/deployments-live/deployments-live', () => ({ DeploymentsLive: () => <h1>Deployments entry</h1> }))
vi.mock('@/components/hosting/hosting-skeleton', () => ({ HostingSkeleton: () => <p data-testid="waiting" /> }))

const { Route } = await import('./index')

beforeAll(async () => { await Route.options.component?.preload?.() }, 30_000)
afterEach(cleanup)

function open(on: boolean, settled: boolean) {
  const Page = Route.options.component!
  render(<DeploymentsNav value={on}><DeploymentsSettled value={settled}><Page /></DeploymentsSettled></DeploymentsNav>)
}

it('sends every instance without the capability to Studio, as before', () => {
  open(false, true)
  expect(screen.getByTestId('navigate').textContent).toBe('/deployments/studio')
})

it('waits for the first capability answer instead of guessing', () => {
  open(false, false)
  expect(screen.getByTestId('waiting')).toBeTruthy()
  expect(screen.queryByTestId('navigate')).toBeNull()
})

it('goes to Studio when the first answer is slow', () => {
  vi.useFakeTimers()
  try {
    open(false, false)
    expect(screen.getByTestId('waiting')).toBeTruthy()
    act(() => { vi.advanceTimersByTime(2000) })
    expect(screen.getByTestId('navigate').textContent).toBe('/deployments/studio')
  } finally {
    vi.useRealTimers()
  }
})

it('shows the entry page only with a confirmed capability', () => {
  open(true, true)
  expect(screen.getByRole('heading', { name: 'Deployments entry' })).toBeTruthy()
  expect(screen.queryByTestId('navigate')).toBeNull()
})

describe('deciding before the page renders', () => {
  const flags = (nav: boolean) => ({ enabled: true, redesign: true, feature: (name: string) => name === 'deployments_nav' && nav })
  function client(session = true) {
    const c = new QueryClient()
    if (session) c.setQueryData(['auth', 'session'], { authenticated: true, user: { user: { id: 'u' }, organizations: [{ id: 'org' }] } })
    return c
  }
  const decide = (c: QueryClient) => (Route.options.beforeLoad as unknown as (a: { context: { queryClient: QueryClient } }) => Promise<void>)({ context: { queryClient: c } })
  async function outcome(c: QueryClient) {
    try {
      await decide(c)
      return 'entry'
    } catch (error) {
      if (isRedirect(error)) return error.options.to
      throw error
    }
  }

  it('sends an instance without the capability to Studio', async () => {
    caps.read = async () => flags(false)
    expect(await outcome(client())).toBe('/deployments/studio')
  })

  it('keeps the entry page with a confirmed capability', async () => {
    caps.read = async () => flags(true)
    expect(await outcome(client())).toBe('entry')
  })

  it('sends a failed read to Studio', async () => {
    caps.read = async () => { throw new Error('down') }
    expect(await outcome(client())).toBe('/deployments/studio')
  })

  it('sends a slow read to Studio after two seconds', async () => {
    vi.useFakeTimers()
    try {
      caps.read = () => new Promise(() => {})
      const result = outcome(client())
      await vi.advanceTimersByTimeAsync(2000)
      expect(await result).toBe('/deployments/studio')
    } finally {
      vi.useRealTimers()
    }
  })

  it('leaves an unknown session to the page, which waits', async () => {
    caps.read = async () => flags(false)
    expect(await outcome(client(false))).toBe('entry')
  })
})
