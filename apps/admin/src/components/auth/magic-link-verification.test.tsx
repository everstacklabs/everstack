// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const mutateAsync = vi.fn()
let isError = false

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/login">{children}</a>,
}))
vi.mock('@/hooks/auth', () => ({
  useVerifyMagicLink: () => ({ mutateAsync, isError }),
}))
vi.mock('@/components/layout/auth-layout', () => ({
  AuthLayout: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}))
vi.mock('@/components/brand/everstack-logo', () => ({
  EverstackLogo: () => null,
}))

const { MagicLinkVerification: Page } = await import('./magic-link-verification')

describe('MagicLinkVerification (/verify-magic-link)', () => {
  const replace = vi.fn()
  const replaceState = vi.fn()

  function openAt(hash: string) {
    vi.stubGlobal('location', { pathname: '/verify-magic-link', hash, replace })
    vi.stubGlobal('history', { state: null, replaceState })
  }

  beforeEach(() => {
    isError = false
    mutateAsync.mockReset()
    replace.mockReset()
    replaceState.mockReset()
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  // The emailed link carries the token in the fragment. The page must spend
  // it exactly once, take it out of the address bar, and land on the app.
  it('verifies the token from the fragment and enters the app', async () => {
    openAt('#token=abc%2B%2F%3D')
    mutateAsync.mockResolvedValue({ success: true })

    render(<Page />)

    await waitFor(() => expect(replace).toHaveBeenCalledWith('/'))
    expect(mutateAsync).toHaveBeenCalledTimes(1)
    expect(mutateAsync).toHaveBeenCalledWith({ token: 'abc+/=' })
    expect(replaceState).toHaveBeenCalledWith(null, '', '/verify-magic-link')
  })

  it('explains a missing token instead of calling the server', () => {
    openAt('')

    render(<Page />)

    expect(mutateAsync).not.toHaveBeenCalled()
    expect(screen.getByText('Link not valid')).toBeTruthy()
  })

  it('shows the failure when the server rejects the token', async () => {
    openAt('#token=used')
    mutateAsync.mockRejectedValue(new Error('invalid token'))
    isError = true

    render(<Page />)

    await waitFor(() => expect(mutateAsync).toHaveBeenCalledTimes(1))
    expect(screen.getByText('Link not valid')).toBeTruthy()
    expect(replace).not.toHaveBeenCalled()
    expect(replaceState).toHaveBeenCalledWith(null, '', '/verify-magic-link')
  })
})
