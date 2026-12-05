// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
vi.mock('@/hooks/license/use-license-status', () => ({
  useLicenseStatus: () => ({ data: { license: { tier: 'free' } } }),
}))
vi.mock('@/lib/posthog', () => ({ captureEvent: vi.fn() }))
import { captureEvent } from '@/lib/posthog'
import { PlanLimitNotice } from './plan-limit-notice'

vi.mock('@tanstack/react-router', () => ({
  Link: ({
    to,
    children,
    className,
    onClick,
  }: {
    to: string
    children: ReactNode
    className?: string
    onClick?: () => void
  }) => (
    <a
      href={to}
      className={className}
      onClick={(event) => {
        event.preventDefault()
        onClick?.()
      }}
    >
      {children}
    </a>
  ),
}))

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('PlanLimitNotice', () => {
  it('shows the cap and an Upgrade link to billing', () => {
    render(
      <PlanLimitNotice
        error={{
          code: 8,
          rawMessage:
            'Channel limit reached: your plan includes 3 and you have 3. Upgrade your plan to add more channels: https://everstack.ai/pricing',
        }}
      />,
    )
    expect(screen.getByRole('status').textContent).toContain(
      'your plan includes 3 and you have 3',
    )
    expect(screen.getByText('Upgrade').getAttribute('href')).toBe(
      '/settings/billing',
    )
    expect(screen.getByRole('status').className).toContain('bg-warning-surface')
  })

  it('renders nothing for other errors', () => {
    const { container } = render(
      <PlanLimitNotice error={{ code: 13, rawMessage: 'internal' }} />,
    )
    expect(container.innerHTML).toBe('')
  })
})

it('reports one shown event across rerenders and the clicked event on Upgrade', () => {
  const error = {
    code: 8,
    rawMessage: 'Channel limit reached: your plan includes 3.',
  }
  const { rerender } = render(<PlanLimitNotice error={null} />)
  expect(captureEvent).not.toHaveBeenCalled()
  rerender(<PlanLimitNotice error={error} />)
  rerender(<PlanLimitNotice error={{ ...error }} />)
  expect(captureEvent).toHaveBeenCalledTimes(1)
  expect(captureEvent).toHaveBeenCalledWith('limit_prompt_shown', {
    limit: 'plan',
    plan: 'free',
  })
  fireEvent.click(screen.getByText('Upgrade'))
  expect(captureEvent).toHaveBeenLastCalledWith('limit_prompt_clicked', {
    limit: 'plan',
    plan: 'free',
  })
})
