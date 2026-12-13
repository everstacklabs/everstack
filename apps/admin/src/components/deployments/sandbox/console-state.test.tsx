// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SandboxInstance } from '@/server/sandbox'

const day = 24 * 60 * 60 * 1000
const iso = (offsetMs: number) => new Date(Date.now() + offsetMs).toISOString()

const revive = vi.fn()
const recover = vi.fn()

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children, to, params: _params, search: _search, ...rest }: any) => <a href={to} {...rest}>{children}</a>,
  useNavigate: () => vi.fn(),
}))
vi.mock('@everstack/ui/components', async (importOriginal) => ({ ...(await importOriginal<object>()), toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({
  useReviveSandbox: () => ({ mutate: revive, isPending: false }),
  useRecoverSandbox: () => ({ mutate: recover, isPending: false }),
  useRecreateSandbox: () => ({ mutate: vi.fn(), isPending: false }),
  useSandboxTemplates: () => ({ data: [] }),
  useSandboxMachines: () => ({ data: { sizes: [{ id: 'small', name: 'small', cpus: 1, memoryMb: 1024, diskMb: 20480 }] } }),
}))
vi.mock('./use-sandbox-billed', () => ({ useSandboxBilled: () => true }))

import { ConsoleState } from './console-state'

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

const sandbox = (fields: Partial<SandboxInstance>): SandboxInstance => ({
  id: 'sbx_1',
  sessionId: 'ses_1',
  name: 'warm-koi',
  image: 'ubuntu',
  status: 'stopped',
  config: { cpuLimit: 1, memoryMb: 1024, diskMb: 20480, networkMode: 'allow' },
  ...fields,
}) as SandboxInstance

const text = () => document.body.textContent ?? ''

describe('ConsoleState', () => {
  it('lays out the stopped page from the mock: what it starts as, what Start does, and Start', () => {
    render(<ConsoleState loading={false} instance={sandbox({
      lifecycleState: 'stopped',
      stoppedAt: iso(-3 * day),
      lastUsedAt: iso(-3 * day),
      revivableUntil: iso(30 * day),
      gitRepoUrl: 'https://github.com/acme/storefront.git',
      gitBranch: 'main',
      sshEnabled: true,
      autoStopInterval: 15,
    })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('warm-koi is stopped')
    expect(text()).toContain('Stopped 3 days ago. There is no confirmed copy of /workspace for this run.')
    for (const label of ['Image', 'Size', 'Network', 'Code', 'SSH', 'Auto-stop']) expect(screen.getByText(label)).toBeTruthy()
    expect(text()).toContain('acme/storefront')
    expect(text()).toContain('evs sandbox ssh warm-koi')
    expect(screen.getByText('Change')).toBeTruthy()
    expect(screen.getAllByRole('listitem')).toHaveLength(4)
    expect(text()).toContain('Stops again after 15 minutes idle')
    expect(text()).toContain('After 15 min idle')
    expect(text()).toMatch(/Start is available until/)
    const footer = screen.getByRole('contentinfo', { name: 'Sandbox status' })
    expect(footer.textContent).toContain('Workspace recovery unconfirmed')
    expect(footer.textContent).toContain('Compute stopped')
    fireEvent.click(screen.getByRole('button', { name: 'Start warm-koi' }))
    expect(revive).toHaveBeenCalledWith('sbx_1', expect.anything())
  })

  it('shows a sleeping workspace and its saved policy, and wakes the same sandbox', () => {
    render(<ConsoleState loading={false} instance={sandbox({
      lifecycleState: 'stopped', runtimeState: 'sleeping', persistent: true,
      stoppedAt: iso(-day), autoStopInterval: 30,
    })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('warm-koi is sleeping')
    expect(text()).toContain('Went to sleep 1 day ago')
    expect(text()).toContain('After 30 min idle')
    expect(text()).toContain('Compute stopped')
    fireEvent.click(screen.getByRole('button', { name: 'Wake warm-koi' }))
    expect(revive).toHaveBeenCalledWith('sbx_1', expect.anything())
  })

  it('does not offer Start for an unrecognized runtime state', () => {
    render(<ConsoleState loading={false} instance={sandbox({ runtimeState: 'quarantined', status: 'stopped' })} />)
    expect(screen.getByText('Sandbox state unavailable')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Start|Wake/ })).toBeNull()
  })

  it('leaves out the rows the sandbox has no data for', () => {
    render(<ConsoleState loading={false} instance={sandbox({ lifecycleState: 'stopped' })} />)
    expect(screen.queryByText('Code')).toBeNull()
    expect(screen.queryByText('SSH')).toBeNull()
    expect(screen.queryByText('Auto-stop')).toBeNull()
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
    expect(text()).not.toMatch(/Start is available until/)
  })

  it.each([
    ['reviving', 'Starting warm-koi', 'Your shell opens here as soon as the machine is up.', 'Starting'],
    ['pending', 'Starting warm-koi', 'Your shell opens here as soon as the machine is up.', 'Starting'],
    ['stopping', 'Stopping warm-koi', 'Saving /workspace before stopping. Compute can continue until the machine is released.', 'Stopping'],
  ])('shows %s as a busy state', (lifecycleState, title, detail, word) => {
    render(<ConsoleState loading={false} instance={sandbox({ lifecycleState })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe(title)
    expect(text()).toContain(detail)
    expect(screen.getByRole('contentinfo', { name: 'Sandbox status' }).textContent).toContain(word)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('says why a failed sandbox stopped and offers Recover', () => {
    render(<ConsoleState loading={false} instance={sandbox({ lifecycleState: 'error', errorReason: 'vm_not_found' })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('warm-koi stopped unexpectedly')
    expect(text()).toContain('Its machine went away. Recover tries to bring it back. Recreate makes a new one from the same settings.')
    expect(screen.getByRole('contentinfo', { name: 'Sandbox status' }).textContent).toContain('its machine went away')
    fireEvent.click(screen.getByRole('button', { name: 'Recover' }))
    expect(recover).toHaveBeenCalledWith('sbx_1', expect.anything())
    expect(screen.getByRole('button', { name: 'Recreate' })).toBeTruthy()
  })

  it('protects a failed workspace restore from a one-click replacement', () => {
    render(<ConsoleState loading={false} instance={sandbox({
      lifecycleState: 'error',
      continuity: { scope: 'workspace', saveState: 'restore_failed', stopReason: 'idle_timeout', durableStorage: true },
    })} />)
    expect(screen.getByRole('link', { name: 'Review activity' })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Sandbox settings' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Recover|Recreate/ })).toBeNull()
    expect(text()).toContain('Idle timeout')
    expect(text()).toContain('contact support')
  })

  it('offers Restore without inventing a save or inferring a reason from dates', () => {
    const { rerender } = render(<ConsoleState loading={false} instance={sandbox({ lifecycleState: 'archived', stoppedAt: iso(-8 * day), archivedAt: iso(-day), autoArchiveAfterDays: 7 })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('warm-koi is archived')
    expect(text()).toContain('There is no confirmed copy of /workspace for this run.')
    rerender(<ConsoleState loading={false} instance={sandbox({ lifecycleState: 'archived', stoppedAt: iso(-2 * day), archivedAt: iso(-day), autoArchiveAfterDays: 7 })} />)
    expect(text()).not.toContain('auto-archive setting')
    expect(text()).toContain('Stop reason · Not recorded')
    expect(screen.getByRole('contentinfo', { name: 'Sandbox status' }).textContent).toContain('No verified save recorded')
    fireEvent.click(screen.getByRole('button', { name: 'Restore' }))
    expect(revive).toHaveBeenCalledWith('sbx_1', expect.anything())
  })

  it('says a deleted sandbox is gone and points back to the list', () => {
    render(<ConsoleState loading={false} instance={sandbox({ lifecycleState: 'terminated' })} />)
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('warm-koi was deleted')
    expect(text()).toContain('Its files and shells are gone.')
    expect(screen.getByRole('link', { name: 'All sandboxes' })).toBeTruthy()
  })

  it('waits while loading, then says not found', () => {
    const { rerender } = render(<ConsoleState loading instance={undefined} />)
    expect(text()).toContain('Opening sandbox')
    rerender(<ConsoleState loading={false} instance={undefined} />)
    expect(text()).toContain('This sandbox was not found')
  })
})
