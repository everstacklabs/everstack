// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { Code, ConnectError } from '@everstack/client'
import { ListError } from './list-error'

const { signOut } = vi.hoisted(() => ({ signOut: vi.fn() }))
vi.mock('@/hooks/auth', () => ({ useSignOut: () => ({ mutate: signOut, isPending: false }) }))
vi.mock('@everstack/ui/components', () => ({ Button: ({ children, variant: _variant, ...props }: any) => <button {...props}>{children}</button> }))
vi.mock('@everstack/ui/rows', () => ({ RuleIcon: () => <span /> }))
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it.each([new Error('[unknown] missing trailer'), new TypeError('Failed to fetch'), new Error('permission service unavailable')])('hides transport details and refetches on retry (%s)', (error) => {
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const retry = vi.fn()
  render(<ListError title="Couldn't load runs" error={error} onRetry={retry} />)
  expect(screen.getByText("Couldn't load runs")).toBeTruthy()
  expect(screen.queryByText(error.message)).toBeNull()
  expect(log).toHaveBeenCalledWith("Couldn't load runs", error)
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(retry).toHaveBeenCalledOnce()
})

it('keeps retry disabled while its existing query is refetching', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  const retry = vi.fn()
  render(<ListError title="Couldn't load functions" error={new Error('transport')} onRetry={retry} retrying />)
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(retry).not.toHaveBeenCalled()
})

it.each([Code.Unavailable, Code.Unknown, Code.Internal])('retries transport code %s without exposing RPC text', (code) => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  render(<ListError title="Couldn't load API keys" error={new ConnectError('private RPC detail', code)} onRetry={vi.fn()} />)
  expect(screen.getByRole('alert').textContent).toContain("Couldn't load API keys")
  expect(screen.queryByText(/private RPC detail/)).toBeNull()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy()
})

it('explains permission denials without a retry', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  render(<ListError title="Couldn't load API keys" error={new ConnectError('private RPC detail', Code.PermissionDenied)} onRetry={vi.fn()} />)
  expect(screen.getByRole('alert').textContent).toBe("You don't have access to this.")
  expect(screen.queryByRole('button')).toBeNull()
})

it('routes ended sessions through the existing sign-out flow', () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  render(<ListError title="Couldn't load API keys" error={new ConnectError('private RPC detail', Code.Unauthenticated)} onRetry={vi.fn()} />)
  expect(screen.getByRole('alert').textContent).toContain('Your session ended.')
  expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Sign in again' }))
  expect(signOut).toHaveBeenCalledOnce()
})
