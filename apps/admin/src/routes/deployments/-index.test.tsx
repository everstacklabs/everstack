// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isRedirect } from '@tanstack/react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { DeploymentsNav, DeploymentsSettled } from '@/lib/hosting-redesign'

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
const { getApiBaseUrl } = await import('@/lib/api-url')

beforeAll(async () => { await Route.options.component?.preload?.() }, 30_000)
afterEach(cleanup)

function open(on: boolean, settled: boolean) {
  const Page = Route.options.component!
  render(
    <QueryClientProvider client={new QueryClient()}>
      <DeploymentsNav value={on}><DeploymentsSettled value={settled}><Page /></DeploymentsSettled></DeploymentsNav>
    </QueryClientProvider>,
  )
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

// What happens on failed and slow reads is in -waiting.test.tsx, over the
// real layout. Before the page renders only an answer already held counts.
describe('deciding before the page renders', () => {
  const flags = (nav: boolean) => ({ enabled: true, redesign: true, feature: (name: string) => name === 'deployments_nav' && nav })
  function decide(held?: boolean, user = 'u', org = 'org') {
    const client = new QueryClient()
    client.setQueryData(['auth', 'session'], { authenticated: true, user: { user: { id: user }, organizations: [{ id: org }] } })
    if (held !== undefined) client.setQueryData(['hosting-capabilities', getApiBaseUrl(), 'org', 'u'], flags(held))
    try {
      const result: unknown = (Route.options.beforeLoad as unknown as (a: unknown) => unknown)({ context: { queryClient: client } })
      // Nothing to wait for: the page's own wait is the whole wait.
      expect(result).toBeUndefined()
      expect(client.isFetching()).toBe(0)
      return 'page'
    } catch (error) {
      if (isRedirect(error)) return error.options.to
      throw error
    }
  }

  it('leaves at once for Studio when the held answer is off', () => {
    expect(decide(false)).toBe('/deployments/studio')
  })

  it('leaves every other case to the page, without a read', () => {
    expect(decide(true)).toBe('page')
    expect(decide()).toBe('page')
  })

  it('never uses an answer held for another person or organization', () => {
    expect(decide(false, 'someone-else')).toBe('page')
    expect(decide(false, 'u', 'another-org')).toBe('page')
  })
})
