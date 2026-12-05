// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@everstack/ui/components'
import { isAuthError } from './auth-redirect'
import { showAlertPlanError } from './alert-plan-error'
vi.mock('@everstack/ui/components', () => ({ toast: { error: vi.fn() } }))
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('alert plan refusals', () => {
  it.each([
    ['rule', 8, 'Your plan allows 1 enabled alert rule.'],
    ['target', 9, 'Webhook targets require Build.'],
  ] as const)(
    'shows the server message and billing link for %s',
    (operation, code, rawMessage) => {
      const error = { code, rawMessage, message: `[code] ${rawMessage}` }
      expect(showAlertPlanError(error, operation)).toBe(true)
      expect(isAuthError(error)).toBe(false)
      const [message, options] = vi.mocked(toast.error).mock.calls[0]!
      expect(message).toBe(rawMessage)
      render(<>{options?.description}</>)
      expect(
        screen.getByRole('link', { name: 'See plans' }).getAttribute('href'),
      ).toBe('/settings/billing')
    },
  )

  it('leaves other errors to the existing error UI', () => {
    expect(showAlertPlanError({ code: 16, message: 'Sign in' }, 'rule')).toBe(
      false,
    )
    expect(
      showAlertPlanError({ code: 9, message: 'Invalid configuration' }, 'rule'),
    ).toBe(false)
    expect(toast.error).not.toHaveBeenCalled()
  })
})
