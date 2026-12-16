// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { type SandboxInstance } from '@/server/sandbox'
import { AccessSettings } from './access-settings'

const { rpc, permissions } = vi.hoisted(() => ({ rpc: vi.fn(), permissions: { can: vi.fn(() => true) } }))
vi.mock('@/server/sandbox', () => ({ sandboxRPC: rpc }))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => permissions }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({ SANDBOX_INSTANCES_KEY: ['sandbox-instances'] }))
vi.mock('@tanstack/react-router', () => ({ Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a> }))

function show(state = 'running') {
  const client = new QueryClient()
  const instance: SandboxInstance = {
    id: 'alpha',
    sessionId: 'session',
    tenantId: 'tenant',
    backend: 'test',
    containerId: '',
    image: '',
    status: state === 'sleeping' ? 'stopped' : state,
    lifecycleState: state,
    config: { network_mode: 'allow' },
    createdAt: '',
    expiresAt: '',
  }
  render(<QueryClientProvider client={client}><AccessSettings instance={instance} /></QueryClientProvider>)
  return client
}
afterEach(() => { cleanup(); rpc.mockReset(); permissions.can.mockReturnValue(true) })

it('saves desktop access without waking a sleeping guest and refreshes both views', async () => {
  rpc.mockResolvedValue({ status: 'enabled' })
  const client = show('sleeping')
  const refresh = vi.spyOn(client, 'invalidateQueries')
  expect(rpc).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('switch', { name: 'Allow desktop access' }))
  await waitFor(() => expect(refresh).toHaveBeenCalledTimes(2))
  expect(rpc.mock.calls[0][1]).toMatchObject({ sandboxId: 'alpha', op: 'desktop/enable' })
})

it('does not query a guest or allow actions for read-only users', () => {
  permissions.can.mockReturnValue(false)
  show()
  fireEvent.click(screen.getByRole('switch', { name: 'Allow desktop access' }))
  expect(rpc).not.toHaveBeenCalled()
  expect(screen.queryByText('Join tailnet')).toBeNull()
})

it('clears the key after enrollment and only offers ssh after explicit enablement', async () => {
  const joined = { status: 'connected', tailscaleIp: '100.64.0.1' }
  rpc.mockResolvedValueOnce({ status: 'disconnected' }).mockResolvedValueOnce(joined)
    .mockResolvedValueOnce({ ...joined, tailscaleSsh: true }).mockResolvedValueOnce({ status: 'disconnected' })
  const client = show()
  const input = await screen.findByLabelText('Tailscale auth key') as HTMLInputElement
  expect(input.type).toBe('password')
  const key = 'tskey-auth-' + 'fixtureOnly'
  fireEvent.change(input, { target: { value: key } })
  fireEvent.click(screen.getByText('Join tailnet'))
  await screen.findByText('100.64.0.1')
  expect(rpc.mock.calls[1][1]).toEqual({ sandboxId: 'alpha', op: 'tailscale/join', tailscaleAuthKey: key })
  expect(document.body.textContent).not.toContain(key)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  expect(screen.queryByText('Copy command')).toBeNull()
  fireEvent.click(screen.getByRole('switch', { name: 'Tailscale SSH' }))
  await screen.findByText('ssh sandbox@100.64.0.1')
  fireEvent.click(screen.getByText('Disconnect'))
  expect((await screen.findByLabelText('Tailscale auth key') as HTMLInputElement).value).toBe('')
  expect(screen.queryByText('Copy command')).toBeNull()
})

it('never displays raw enrollment failures or retains the key', async () => {
  rpc.mockResolvedValueOnce({ status: 'disconnected' }).mockRejectedValueOnce(new Error('sensitive raw failure'))
  show()
  const input = await screen.findByLabelText('Tailscale auth key') as HTMLInputElement
  fireEvent.change(input, { target: { value: 'private' } })
  fireEvent.click(screen.getByText('Join tailnet'))
  expect((await screen.findByRole('alert')).textContent).not.toContain('sensitive')
  expect(input.value).toBe('')
})
