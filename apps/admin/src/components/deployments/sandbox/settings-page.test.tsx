// @vitest-environment jsdom

import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const state: {
    instance?: Record<string, unknown>
    loading: boolean
    recovery?: { captureEnabled?: boolean; restoreEnabled?: boolean }
    perms: string[]
} = { loading: false, perms: [] }
const updateIntervals = vi.fn()

vi.mock('@tanstack/react-router', () => ({
    Link: ({ children, to, className }: { children: React.ReactNode; to: string; className?: string }) => <a href={to} className={className}>{children}</a>,
    useNavigate: () => vi.fn(),
    useLocation: () => '',
}))
vi.mock('@/hooks/deployments/use-sandbox', () => {
    const mutation = { mutate: vi.fn(), isPending: false }
    return {
        useRecoverSandbox: () => mutation,
        useRecreateSandbox: () => mutation,
        useReviveSandbox: () => mutation,
        useSandboxMachines: () => ({ data: { sizes: [{ id: 'small', cpu: 1, memoryMb: 1024, diskMb: 20480 }] } }),
        useUpdateSandboxAutoIntervals: () => ({ mutate: updateIntervals, isPending: false }),
    }
})
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgent: () => ({ data: { name: 'code-reviewer' } }) }))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: (p: string) => state.perms.includes(p) }) }))
vi.mock('./sandbox-context', () => ({ useActiveInstance: () => ({ instance: state.instance, loading: state.loading }) }))
vi.mock('./ssh-access', () => ({ SSHCard: () => <section id="ssh"><h2>SSH access</h2></section> }))
vi.mock('./recovery-tab', () => ({
    BackupsCard: () => <section id="backups"><h2>Backups</h2></section>,
    useRecoverySettings: () => ({ data: state.recovery }),
    recoveryAvailable: (s?: { captureEnabled?: boolean; restoreEnabled?: boolean }) => !!s && (!!s.captureEnabled || !!s.restoreEnabled),
}))
vi.mock('./sandbox-row-menu', () => ({
    SandboxQuestions: () => null,
    useSandboxQuestion: () => ({ question: null, ask: vi.fn(), close: vi.fn() }),
}))

vi.mock('./use-sandbox-billed', () => ({ useSandboxBilled: () => true }))
import { SandboxSettingsPage } from './settings-page'

const running = {
    id: 'sbx_1', name: 'soft-lynx', image: 'node:22', status: 'running', lifecycleState: 'running',
    createdAt: '2026-12-05T10:42:00Z', config: { cpu_limit: 1, memory_mb: 1024, disk_mb: 20480 },
    autoStopInterval: 15, autoArchiveInterval: 0, autoDeleteInterval: -1, sessionId: 'ses_1',
}

beforeEach(() => {
    state.instance = { ...running }
    state.loading = false
    state.recovery = undefined
    state.perms = ['resource:edit', 'resource:create', 'resource:delete']
    updateIntervals.mockClear()
})
afterEach(cleanup)

const headings = () => screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)

describe('SandboxSettingsPage', () => {
    it('shows the cards in order, with Backups only when the server offers recovery', () => {
        render(<SandboxSettingsPage />)
        expect(headings()).toEqual(['When idle', 'SSH access', 'Danger zone'])
        expect(screen.getByRole('button', { name: 'Copy IDs for support' })).toBeTruthy()
        cleanup()
        state.recovery = { captureEnabled: true }
        render(<SandboxSettingsPage />)
        expect(headings()).toEqual(['When idle', 'SSH access', 'Backups', 'Danger zone'])
    })

    it('shows the size by name and the lifecycle presets', () => {
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('Small, 1 vCPU, 1 GB memory, 20 GB disk')
        expect(document.body.textContent).toContain('Stops after 15 min idle')
        expect(screen.getByRole('combobox', { name: 'Stop when idle' }).textContent).toContain('After 15 min idle')
        expect(screen.getByRole('combobox', { name: 'Delete when unused' }).textContent).toContain('Never')
    })

    it('keeps the original recovery panel when Hosting is off', () => {
        render(<HostingRedesign value={false}><SandboxSettingsPage /></HostingRedesign>)
        expect(screen.getByLabelText('Recovery and compute')).toBeTruthy()
        expect(screen.queryByRole('link', { name: 'Instance volumes' })).toBeNull()
        expect(document.getElementById('storage')).toBeNull()
    })

    it('provides a storage destination for a blocked production placement', () => {
        render(<HostingRedesign value={true}><SandboxSettingsPage /></HostingRedesign>)
        const storage = screen.getByRole('region', { name: 'Storage and recovery' })
        expect(storage.id).toBe('storage')
        expect(storage.textContent).toContain('You can’t detach a volume in the console.')
        expect(screen.getByRole('link', { name: 'Instance volumes' })).toBeTruthy()
    })

    it('keeps a non-preset interval as Custom instead of changing it', () => {
        state.instance = { ...running, autoStopInterval: 45 }
        render(<SandboxSettingsPage />)
        expect(screen.getByRole('combobox', { name: 'Stop when idle' }).textContent).toContain('Custom: after 45 min idle')
        expect(updateIntervals).not.toHaveBeenCalled()
    })

    it('shows the problem band only when something went wrong', () => {
        render(<SandboxSettingsPage />)
        expect(screen.queryByRole('alert')).toBeNull()
        cleanup()
        state.instance = { ...running, status: 'error', lifecycleState: 'error', errorReason: 'out_of_capacity' }
        render(<SandboxSettingsPage />)
        const band = screen.getByRole('alert')
        expect(band.textContent).toContain('There was no room to start it.')
        expect(band.textContent).toContain('See what happened')
    })

    it('gives a read-only role no controls that change the sandbox', () => {
        state.perms = []
        render(<SandboxSettingsPage />)
        expect((screen.getByRole('combobox', { name: 'Stop when idle' }) as HTMLButtonElement).disabled).toBe(true)
        expect(screen.queryByRole('button', { name: 'Delete sandbox' })).toBeNull()
        expect(screen.queryByRole('button', { name: 'Recreate' })).toBeNull()
        expect(headings()).not.toContain('Danger zone')
    })

    it('says the agent decides when an agent-kept sandbox has no auto-stop of its own', () => {
        state.instance = { ...running, persistent: true, autoStopInterval: undefined }
        render(<SandboxSettingsPage />)
        expect(screen.getByRole('combobox', { name: 'Stop when idle' }).textContent).toContain('Set by its agent')
        expect(document.body.textContent).toContain('Uses its agent’s idle policy')
        expect(document.body.textContent).toContain('Its agent decides when it stops.')
        cleanup()
        state.instance = { ...running, persistent: true, autoStopInterval: 30 }
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('It never stops while its agent is working.')
        expect(document.body.textContent).toContain('Stops after 30')
        cleanup()
        state.instance = { ...running, persistent: true, autoStopInterval: 0, autoStopConfigured: true }
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('Never stops on its own')
        expect(document.body.textContent).not.toContain('Set by its agent')
    })

    it('names the owning agent', () => {
        state.instance = { ...running, agentId: 'agt_1' }
        render(<SandboxSettingsPage />)
        expect(screen.getByRole('link', { name: 'code-reviewer' })).toBeTruthy()
    })
})
