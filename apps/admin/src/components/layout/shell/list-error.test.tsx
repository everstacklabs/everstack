// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { ListError } from './list-error'

vi.mock('@everstack/ui/components', () => ({ Button: ({ children, variant: _variant, ...props }: any) => <button {...props}>{children}</button> }))
vi.mock('@everstack/ui/rows', () => ({ RuleIcon: () => <span /> }))
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it('logs the transport failure, hides its details, and refetches on retry', () => {
  const error = new Error('[unknown] missing trailer')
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
