// @vitest-environment jsdom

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
vi.mock('./ssh-access', () => ({ SSHGroup: () => <section id="ssh"><h2>SSH access</h2></section> }))
vi.mock('./recovery-tab', () => ({
    BackupsGroup: () => <section id="backups"><h2>Backups</h2></section>,
    useRecoverySettings: () => ({ data: state.recovery }),
    recoveryAvailable: (s?: { captureEnabled?: boolean; restoreEnabled?: boolean }) => !!s && (!!s.captureEnabled || !!s.restoreEnabled),
}))
vi.mock('./sandbox-row-menu', () => ({
    SandboxQuestions: () => null,
    useSandboxQuestion: () => ({ question: null, ask: vi.fn(), close: vi.fn() }),
}))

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
    it('is one page of groups in order, with Backups only when the server offers recovery', () => {
        render(<SandboxSettingsPage />)
        expect(headings()).toEqual(['General', 'Lifecycle', 'SSH access', 'Danger zone'])
        expect(screen.getByRole('button', { name: /Troubleshooting/ })).toBeTruthy()
        cleanup()
        state.recovery = { captureEnabled: true }
        render(<SandboxSettingsPage />)
        expect(headings()).toEqual(['General', 'Lifecycle', 'SSH access', 'Backups', 'Danger zone'])
        const jump = screen.getByRole('navigation', { name: 'Jump to' })
        expect(jump.textContent).toContain('Backups')
    })

    it('shows the size by name and the lifecycle presets', () => {
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('small')
        expect(document.body.textContent).toContain('1 vCPU, 1 GB memory, 20 GB disk')
        expect(screen.getByRole('combobox', { name: 'Auto-stop' }).textContent).toContain('After 15 min idle')
        expect(screen.getByRole('combobox', { name: 'Auto-delete' }).textContent).toContain('Never')
        expect(document.body.textContent).toContain('It stays until you delete it.')
    })

    it('keeps a non-preset interval as Custom instead of changing it', () => {
        state.instance = { ...running, autoStopInterval: 45 }
        render(<SandboxSettingsPage />)
        expect(screen.getByRole('combobox', { name: 'Auto-stop' }).textContent).toContain('Custom: after 45 min idle')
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
        expect((screen.getByRole('combobox', { name: 'Auto-stop' }) as HTMLButtonElement).disabled).toBe(true)
        expect(screen.queryByRole('button', { name: 'Delete sandbox' })).toBeNull()
        expect(screen.queryByRole('button', { name: 'Recreate' })).toBeNull()
        expect(headings()).not.toContain('Danger zone')
    })

    it('says the agent decides when an agent-kept sandbox has no auto-stop of its own', () => {
        state.instance = { ...running, persistent: true, autoStopInterval: undefined }
        render(<SandboxSettingsPage />)
        expect(screen.getByRole('combobox', { name: 'Auto-stop' }).textContent).toContain('Set by its agent')
        expect(document.body.textContent).toContain('Its agent decides when it stops.')
        cleanup()
        state.instance = { ...running, persistent: true, autoStopInterval: 30 }
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('It never stops while its agent is working.')
    })

    it('names the owning agent', () => {
        state.instance = { ...running, agentId: 'agt_1' }
        render(<SandboxSettingsPage />)
        expect(document.body.textContent).toContain('code-reviewer')
        expect(screen.getByRole('link', { name: 'Open agent' })).toBeTruthy()
    })
})
