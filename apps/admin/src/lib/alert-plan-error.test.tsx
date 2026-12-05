// @vitest-environment jsdom
import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@everstack/ui/components'
import { isAuthError } from './auth-redirect'
import {
  clearRefusedTargetKind,
  isAlertPlanRefusal,
  noteRefusedTargetKind,
  resetLockedTargetKinds,
  showAlertPlanError,
  useLockedTargetKinds,
} from './alert-plan-error'
vi.mock('@everstack/ui/components', () => ({ toast: { error: vi.fn() } }))
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  resetLockedTargetKinds()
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

// Kind numbers as the alerts proto defines them.
const CHANNEL = 1
const WEBHOOK = 2
const EMAIL = 3
const ORG = 'org-a'

// The server's messages, from internal/alerts/entitlements.go and email_policy.go.
const KIND_REFUSED =
  'Webhook and channel alert delivery is on the Build plan. Starter alerts are delivered by email.'
const ONE_RECIPIENT =
  'Starter alerts can email one address. Upgrade to Build to email more people.'
const ONE_EMAIL_TARGET =
  'Starter includes one email target. Upgrade to Build for more targets.'

const refusal = (rawMessage: string, code: unknown = 9) => ({
  code,
  rawMessage,
  message: `[failed_precondition] ${rawMessage}`,
})

describe('email target plan refusals', () => {
  it.each([ONE_RECIPIENT, ONE_EMAIL_TARGET])(
    'shows %j with the link to plans',
    (message) => {
      expect(showAlertPlanError(refusal(message), 'target')).toBe(true)
      expect(vi.mocked(toast.error).mock.calls[0]![0]).toBe(message)
    },
  )

  it('drops the code name the gateway puts in front of the message', () => {
    // The real grpc-message from a local gateway for eleven addresses.
    const error = refusal('failed_precondition: An email target can have at most 10 addresses.')
    expect(showAlertPlanError(error, 'target')).toBe(true)
    expect(vi.mocked(toast.error).mock.calls[0]![0]).toBe(
      'An email target can have at most 10 addresses.',
    )
  })

  it('accepts the code by name as well as by number', () => {
    expect(isAlertPlanRefusal(refusal(KIND_REFUSED, 'failed_precondition'), 'target')).toBe(true)
    expect(isAlertPlanRefusal(refusal(KIND_REFUSED), 'rule')).toBe(false)
  })
})

describe('locked target kinds', () => {
  it('marks a kind the plan refused, once', () => {
    const { result } = renderHook(() => useLockedTargetKinds(ORG))
    expect(result.current.size).toBe(0)
    act(() => {
      expect(noteRefusedTargetKind(refusal(KIND_REFUSED), WEBHOOK, EMAIL, ORG)).toBe(true)
      noteRefusedTargetKind(refusal(KIND_REFUSED), WEBHOOK, EMAIL, ORG)
    })
    expect([...result.current]).toEqual([WEBHOOK])
    act(() => {
      noteRefusedTargetKind(refusal(KIND_REFUSED), CHANNEL, EMAIL, ORG)
    })
    expect([...result.current].sort()).toEqual([CHANNEL, WEBHOOK])
  })

  it('never locks email: its refusals limit the amount, not the kind', () => {
    const { result } = renderHook(() => useLockedTargetKinds(ORG))
    act(() => {
      expect(noteRefusedTargetKind(refusal(ONE_RECIPIENT), EMAIL, EMAIL, ORG)).toBe(false)
      expect(noteRefusedTargetKind(refusal(ONE_EMAIL_TARGET), EMAIL, EMAIL, ORG)).toBe(false)
    })
    expect(result.current.size).toBe(0)
  })

  it('ignores refusals that are not about the plan', () => {
    const { result } = renderHook(() => useLockedTargetKinds(ORG))
    act(() => {
      expect(
        noteRefusedTargetKind(
          refusal('channel integrations are not available on this gateway'),
          CHANNEL,
          EMAIL,
          ORG,
        ),
      ).toBe(false)
      expect(noteRefusedTargetKind({ code: 3, rawMessage: 'plan' }, WEBHOOK, EMAIL, ORG)).toBe(false)
      expect(noteRefusedTargetKind(new Error('network'), WEBHOOK, EMAIL, ORG)).toBe(false)
    })
    expect(result.current.size).toBe(0)
  })

  it('unlocks a kind once a save of it succeeds', () => {
    const { result } = renderHook(() => useLockedTargetKinds(ORG))
    act(() => {
      noteRefusedTargetKind(refusal(KIND_REFUSED), WEBHOOK, EMAIL, ORG)
      noteRefusedTargetKind(refusal(KIND_REFUSED), CHANNEL, EMAIL, ORG)
    })
    act(() => clearRefusedTargetKind(WEBHOOK, ORG))
    expect([...result.current]).toEqual([CHANNEL])
  })

  it('keeps each organization separate', () => {
    const a = renderHook(() => useLockedTargetKinds(ORG))
    const b = renderHook(() => useLockedTargetKinds('org-b'))
    act(() => {
      noteRefusedTargetKind(refusal(KIND_REFUSED), WEBHOOK, EMAIL, ORG)
    })
    expect([...a.result.current]).toEqual([WEBHOOK])
    expect(b.result.current.size).toBe(0)
  })
})
