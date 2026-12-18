// @vitest-environment jsdom

// The Settings and Network groups rendered for real; only the data layer is
// mocked. Covers running and stopped, a read-only role, and lists with rows.

import { cleanup, render, screen, waitFor, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'

const state: {
    perms: string[]
    instance: Record<string, unknown>
    sshInfo?: Record<string, unknown>
    tokens: Record<string, unknown>[]
    settings?: Record<string, unknown>
    points: Record<string, unknown>[]
} = { perms: [], instance: {}, tokens: [], points: [] }

// Icons do not need background network requests in these layout checks.
vi.mock('@iconify/react', () => ({ Icon: () => <span aria-hidden="true" /> }))

vi.mock('@tanstack/react-router', () => ({
    Link: ({ children, className, ...rest }: { children: ReactNode; className?: string; 'aria-label'?: string }) => (
        <a className={className} aria-label={rest['aria-label']}>{children}</a>
    ),
}))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: (p: string) => state.perms.includes(p) }) }))
vi.mock('./sandbox-context', () => ({
    useSandboxContext: () => ({ activeSandboxId: 'sbx_1', activeSessionId: 'ses_1', instances: [state.instance] }),
    useActiveInstance: () => ({ instance: state.instance, loading: false }),
}))
vi.mock('./lifecycle', () => ({ isSandboxRunning: (i: { running?: boolean }) => !!i.running }))
vi.mock('@/hooks/deployments/use-sandbox-ssh', () => {
    const mutation = { mutate: vi.fn(), isPending: false }
    return {
        useSandboxSSHInfo: (id?: string) => ({ data: id ? state.sshInfo : undefined, isLoading: false }),
        useSandboxSSHTokens: (id?: string) => ({ data: id ? { tokens: state.tokens } : undefined, isLoading: false }),
        useCreateSandboxSSHToken: () => mutation,
        useRevokeSandboxSSHToken: () => mutation,
    }
})
vi.mock('@/server/sandbox', () => ({
    getSandboxPreviewUrl: vi.fn(),
    sandboxRecovery: {
        settings: () => Promise.resolve(state.settings),
        list: () => Promise.resolve(state.points),
        estimate: () => Promise.resolve({ shadow: true }),
        operation: vi.fn(),
        capture: vi.fn(),
        fork: vi.fn(),
        restore: vi.fn(),
        delete: vi.fn(),
        policy: vi.fn(),
    },
}))

import { SSHCard } from './ssh-access'
import { BackupsCard } from './recovery-tab'
import { PortsSection } from './ports-tab'

function wrap(node: ReactNode) {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>)
}

const future = new Date(Date.now() + 3600_000).toISOString()

beforeEach(() => {
    state.perms = ['resource:edit', 'resource:delete']
    state.instance = { id: 'sbx_1', running: true, tenantId: 't1' }
    state.sshInfo = { enabled: true, host: 'ssh.example', port: 22, user: 'soft-lynx', connectionString: 'ssh soft-lynx@ssh.example' }
    state.tokens = [{ id: 'tok_1', tokenPrefix: 'evs_ab', expiresAt: future }]
    state.settings = { captureEnabled: true, restoreEnabled: true, policy: { enabled: true, intervalSeconds: '86400', retentionSeconds: String(7 * 24 * 3600) }, maxRetentionSeconds: String(30 * 24 * 3600), minimumIntervalSeconds: '3600' }
    state.points = [{ id: 'cp_1', createdAt: '2026-12-06T02:00:00Z', expiresAt: future, logicalBytes: String(1024 ** 3), storedBytes: '0', sourceSandboxId: 'sbx_1' }]
})
afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
})

describe('SSHCard', () => {
    it('shows the token count, the command and Manage while running', () => {
        wrap(<SSHCard sandboxId="sbx_1" running />)
        expect(document.body.textContent).toContain('1 active token')
        expect(screen.getByRole('button', { name: 'Copy' })).toBeTruthy()
        expect(screen.getByRole('button', { name: 'New token' })).toBeTruthy()
        fireEvent.click(screen.getByRole('button', { name: 'Manage' }))
        expect(screen.getByRole('dialog').textContent).toContain('evs_ab…')
        expect(screen.getByRole('button', { name: 'Revoke' })).toBeTruthy()
    })

    it('says to start the sandbox while stopped', () => {
        wrap(<SSHCard sandboxId="sbx_1" running={false} />)
        expect(document.body.textContent).toContain('Available while running')
        expect(screen.queryByRole('button', { name: 'New token' })).toBeNull()
        expect(screen.queryByRole('button', { name: 'Manage' })).toBeNull()
    })

    it('gives a read-only role no token actions', () => {
        state.perms = []
        wrap(<SSHCard sandboxId="sbx_1" running />)
        expect(screen.queryByRole('button', { name: 'New token' })).toBeNull()
        fireEvent.click(screen.getByRole('button', { name: 'Manage' }))
        expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull()
    })
})

describe('BackupsCard', () => {
    it('summarises the points and lists them with their actions in a dialog', async () => {
        wrap(<BackupsCard />)
        await waitFor(() => expect(document.body.textContent).toContain('1 recovery point'))
        expect((screen.getByRole('button', { name: 'Back up now' }) as HTMLButtonElement).disabled).toBe(false)
        expect(document.body.textContent).toContain('Daily, kept 7 days')
        fireEvent.click(screen.getByRole('button', { name: 'View points' }))
        expect(screen.getByRole('button', { name: 'Restore' })).toBeTruthy()
        expect(screen.getByRole('button', { name: 'Delete' })).toBeTruthy()
    })

    it('edits the schedule in a dialog with Save once something changes', async () => {
        wrap(<BackupsCard />)
        fireEvent.click(await screen.findByRole('button', { name: 'Change' }))
        expect(screen.getByRole('combobox', { name: 'Backup schedule' }).textContent).toContain('Daily')
        expect(screen.queryByRole('button', { name: 'Save' })).toBeNull()
        const keep = screen.getByLabelText('Keep for') as HTMLInputElement
        expect(keep.value).toBe('168')
        fireEvent.change(keep, { target: { value: '24' } })
        expect(screen.getByRole('button', { name: 'Save' })).toBeTruthy()
    })

    it('disables Back up now while stopped and hides actions from a read-only role', async () => {
        state.instance = { id: 'sbx_1', running: false, tenantId: 't1' }
        wrap(<BackupsCard />)
        await waitFor(() => expect(screen.getByRole('button', { name: 'Back up now' })).toBeTruthy())
        expect((screen.getByRole('button', { name: 'Back up now' }) as HTMLButtonElement).disabled).toBe(true)
        cleanup()
        state.perms = []
        wrap(<BackupsCard />)
        await waitFor(() => expect(document.body.textContent).toContain('1 recovery point'))
        expect(screen.queryByRole('button', { name: 'Back up now' })).toBeNull()
        fireEvent.click(screen.getByRole('button', { name: 'View points' }))
        expect(screen.queryByRole('button', { name: 'Restore' })).toBeNull()
        expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
    })

    it('renders nothing when the server offers no recovery', async () => {
        state.settings = { captureEnabled: false, restoreEnabled: false }
        const { container } = wrap(<BackupsCard />)
        await new Promise((r) => setTimeout(r, 20))
        expect(container.textContent).toBe('')
    })
})

describe('PortsSection', () => {
    const stubFetch = (exposed: unknown[], detected: unknown[]) =>
        vi.stubGlobal('fetch', vi.fn((url: string) =>
            Promise.resolve({ ok: true, json: () => Promise.resolve({ ports: url.endsWith('/detect') ? detected : exposed }) }),
        ))

    it('lists exposed ports with their URL actions and listening ports with Expose', async () => {
        stubFetch(
            [{ port: 3000, protocol: 'tcp', url: 'https://p3000.example', status: 'active', createdAt: '' }],
            [{ port: 5173, protocol: 'tcp', address: '0.0.0.0', pid: 1, process: 'vite', isExposed: false }],
        )
        wrap(<PortsSection />)
        await waitFor(() => expect(screen.getByRole('listitem', { name: 'Port 3000' })).toBeTruthy())
        expect(screen.getByRole('button', { name: 'Copy URL for port 3000' })).toBeTruthy()
        expect(screen.getByRole('button', { name: 'Close port 3000' })).toBeTruthy()
        expect(screen.getByRole('listitem', { name: 'Port 5173, not exposed' }).textContent).toContain('vite')
        expect(screen.getByRole('button', { name: 'Expose' })).toBeTruthy()
        expect(screen.getByRole('button', { name: 'Expose a port' })).toBeTruthy()
    })

    it('asks to start the sandbox while stopped, without calling it', () => {
        const fetch = vi.fn()
        vi.stubGlobal('fetch', fetch)
        state.instance = { id: 'sbx_1', running: false }
        wrap(<PortsSection />)
        expect(document.body.textContent).toContain('Start the sandbox to see and expose its ports.')
        expect(fetch).not.toHaveBeenCalled()
    })

    it('gives a read-only role no port actions', async () => {
        stubFetch([{ port: 3000, protocol: 'tcp', url: 'https://p3000.example', status: 'active', createdAt: '' }], [])
        state.perms = []
        wrap(<PortsSection />)
        await waitFor(() => expect(screen.getByRole('listitem', { name: 'Port 3000' })).toBeTruthy())
        expect(screen.queryByRole('button', { name: 'Close port 3000' })).toBeNull()
        expect(screen.queryByRole('button', { name: 'Expose a port' })).toBeNull()
    })
})
