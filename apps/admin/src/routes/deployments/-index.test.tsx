// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, expect, it, vi } from 'vitest'
import { DeploymentsNav, DeploymentsSettled } from '@/lib/hosting-redesign'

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
  expect(Route.options.beforeLoad).toBeUndefined()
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
