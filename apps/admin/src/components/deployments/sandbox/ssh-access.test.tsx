// @vitest-environment jsdom
// @vitest-environment-options {"url": "https://acme.everstack.ai/sandboxes/sbx_1"}

// Scan-to-connect in the SSH panel: the QR code for key-based SSH and for a
// freshly created temporary token. The QR renderer is replaced with its
// value so the test can read what a phone would scan.

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const TOKEN = 'ssht_abcdefghijklmnopqrstuvwxyz012345'

const state: { sshInfo: Record<string, unknown>; created?: Record<string, unknown>; listed?: unknown[] } = { sshInfo: {} }

vi.mock('@rc-component/qrcode', () => ({
  QRCodeSVG: ({ value }: { value: string }) => <output data-testid="qr">{value}</output>,
}))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true }) }))
vi.mock('./console-panel', () => ({ ConsoleConfirm: () => null }))
vi.mock('@/hooks/deployments/use-sandbox-ssh', () => ({
  useSandboxSSHInfo: (id?: string) => ({ data: id ? state.sshInfo : undefined, isLoading: false }),
  useSandboxSSHTokens: () => ({ data: { tokens: state.listed ?? (state.created ? [state.created.token] : []) }, isLoading: false }),
  useCreateSandboxSSHToken: () => ({
    isPending: false,
    mutate: (_vars: unknown, opts: { onSuccess: (d: unknown) => void }) => opts.onSuccess(state.created),
  }),
  useRevokeSandboxSSHToken: () => ({ isPending: false, mutate: vi.fn() }),
}))

import { SSHAccessPanel } from './ssh-access'

beforeEach(() => {
  vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn() } })
  state.listed = undefined
  state.sshInfo = {
    enabled: true,
    host: 'ssh.eu-gra-1.evs.run',
    port: 22,
    name: 'demo',
    connectionString: 'ssh soft-lynx@ssh.eu-gra-1.evs.run',
  }
  state.created = {
    connectionString: 'ssh soft-lynx@ssh.eu-gra-1.evs.run',
    rawToken: TOKEN,
    token: { id: 'tok_1', expiresAt: new Date(Date.now() + 3600_000).toISOString() },
  }
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('Connect from phone', () => {
  it('shows a key-based code without a token', () => {
    render(<SSHAccessPanel sandboxId="sbx_1" enabled />)
    fireEvent.click(screen.getByRole('button', { name: /connect from phone/i }))
    const value = screen.getByTestId('qr').textContent!
    const url = new URL(value)
    expect(url.pathname).toBe('/ssh-connect.html')
    const params = new URLSearchParams(url.hash.slice(1))
    expect(params.get('u')).toBe('soft-lynx')
    expect(params.get('h')).toBe('ssh.eu-gra-1.evs.run')
    expect(params.get('n')).toBe('demo')
    expect(params.has('t')).toBe(false)
  })

  it('carries the new token in the fragment once one is created', () => {
    render(<SSHAccessPanel sandboxId="sbx_1" enabled />)
    fireEvent.click(screen.getByRole('button', { name: /create token/i }))
    const buttons = screen.getAllByRole('button', { name: /connect from phone/i })
    expect(buttons).toHaveLength(2)
    fireEvent.click(buttons[1])
    const url = new URL(screen.getByTestId('qr').textContent!)
    expect(url.search).toBe('')
    expect(new URLSearchParams(url.hash.slice(1)).get('t')).toBe(TOKEN)
  })

  it('keeps the new token copyable while the active list refreshes, then hides it on revocation', () => {
    state.listed = [{ id: 'older' }]
    const panel = <SSHAccessPanel sandboxId="sbx_1" enabled />
    const { rerender } = render(panel)
    fireEvent.click(screen.getByRole('button', { name: /create token/i }))
    fireEvent.click(screen.getByRole('button', { name: /copy temporary ssh token/i }))
    expect(navigator.clipboard.writeText).toHaveBeenLastCalledWith(TOKEN)
    state.listed = [state.created!.token]
    rerender(<SSHAccessPanel sandboxId="sbx_1" enabled />)
    expect(screen.getAllByRole('button', { name: /connect from phone/i })).toHaveLength(2)
    state.listed = [{ id: 'tok_1', revokedAt: new Date().toISOString() }]
    rerender(<SSHAccessPanel sandboxId="sbx_1" enabled />)
    expect(screen.queryByRole('button', { name: /copy temporary ssh token/i })).toBeNull()
  })

  it('has no phone option when the sandbox has no SSH address', () => {
    state.sshInfo = { enabled: false, disabledReason: 'no ssh key registered' }
    render(<SSHAccessPanel sandboxId="sbx_1" enabled />)
    expect(screen.queryByRole('button', { name: /connect from phone/i })).toBeNull()
  })
})
