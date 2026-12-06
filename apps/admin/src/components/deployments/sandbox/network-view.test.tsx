// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { EgressPolicy, NetworkBucket, SandboxTrafficRow } from '@/server/sandbox'

const state: {
    policy: { data?: EgressPolicy; isLoading: boolean; error: (Error & { status?: number }) | null }
    instance: Record<string, unknown>
    agent: { data?: { name: string }; isError: boolean }
    stats?: { networkRxBytes: number; networkTxBytes: number }
    series?: NetworkBucket[]
    traffic?: SandboxTrafficRow[]
} = { policy: { isLoading: false, error: null }, instance: {}, agent: { isError: false } }
const start = vi.fn()
const requests = vi.fn()

vi.mock('@tanstack/react-router', () => ({
    Link: ({ children, params, to, ...rest }: { children: React.ReactNode; params: { agentId: string }; to: string }) => (
        <a href={to.replace('$agentId', params.agentId)} {...rest}>{children}</a>
    ),
}))
vi.mock('@/hooks/deployments/use-sandbox', () => ({
    useEgressPolicy: () => state.policy,
    useLifetimeIngress: () => ({ data: [], isLoading: false, error: null }),
    useSandboxTraffic: (...args: unknown[]) => {
        requests(...args)
        return { data: { traffic: state.traffic, series: state.series ?? [], end: '2026-12-07T01:00:00Z' }, isLoading: false, error: null }
    },
    useSandboxStatsStream: () => ({ latestStats: state.stats, isStreaming: !!state.stats, start, stop: vi.fn() }),
}))
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgent: () => state.agent }))
vi.mock('./sandbox-context', () => ({
    useSandboxContext: () => ({ activeSandboxId: 'sbx_1', activeSessionId: 'ses_1', instances: [state.instance] }),
}))
vi.mock('./activity-view', () => ({ relative: () => '2 min ago' }))
// The ports list is tested in settings-groups.test.tsx; here it only has to be on the page.
vi.mock('./ports-tab', () => ({ PortsSection: () => <section aria-label="Ports" /> }))
vi.mock('./lifecycle', () => ({ isSandboxRunning: (i: { running?: boolean }) => !!i.running }))

import { NetworkView } from './network-view'

beforeEach(() => {
    state.policy = { isLoading: false, error: null }
    state.instance = { id: 'sbx_1', name: 'tidy-wren', running: true }
    state.agent = { isError: false }
    state.stats = undefined
    state.traffic = []
    state.series = []
    start.mockClear()
})
afterEach(cleanup)

const text = () => document.body.textContent ?? ''

describe('NetworkView', () => {
    it('says open internet for allow, and for the unset mode the client normalizes to allow', () => {
        state.policy.data = { mode: 'allow', allowedHosts: [] }
        render(<NetworkView />)
        expect(text()).toContain('Open internet')
        expect(text()).toContain('Set when the sandbox was created.')
        expect(text()).toContain('No SSH connections or exposed-port requests')
        expect(text()).toContain('No DNS decisions recorded')
    })

    it('lists each exposed port with its requests and failures', () => {
        state.policy.data = { mode: 'allow', allowedHosts: [] }
        const seen = (ago: number) => new Date(Date.now() - ago).toISOString()
        state.traffic = [
            { direction: 'in', target: '3000', outcome: '2xx', count: 409, firstSeen: seen(600_000), lastSeen: seen(120_000) },
            { direction: 'in', target: '3000', outcome: '5xx', count: 3, firstSeen: seen(500_000), lastSeen: seen(130_000) },
            { direction: 'in', target: '3000', outcome: '4xx', count: 12, firstSeen: seen(500_000), lastSeen: seen(140_000) },
            { direction: 'in', target: '8080', outcome: '2xx', count: 1, firstSeen: seen(900_000), lastSeen: seen(900_000) },
        ]
        render(<NetworkView />)
        const rows = Array.from(document.querySelectorAll('li[aria-label^="Port"]')).map((li) => li.textContent ?? '')
        expect(rows).toHaveLength(2)
        expect(rows[0]).toContain(':3000')
        expect(rows[0]).toContain('424')
        expect(rows[0]).toContain('3 failed, 12 refused')
        expect(rows[1]).toContain(':8080')
        expect(rows[1]).toContain('none')
        expect(text()).not.toContain('Nothing yet')
    })

    it('lists SSH connections as their own inbound row', () => {
        state.policy.data = { mode: 'allow', allowedHosts: [] }
        const seen = new Date(Date.now() - 60_000).toISOString()
        state.traffic = [
            { direction: 'in', target: 'ssh', outcome: '2xx', count: 4, firstSeen: seen, lastSeen: seen },
            { direction: 'in', target: '3000', outcome: '2xx', count: 2, firstSeen: seen, lastSeen: seen },
        ]
        render(<NetworkView />)
        const ssh = document.querySelector('li[aria-label="SSH"]')?.textContent ?? ''
        expect(ssh).toContain('SSH')
        expect(ssh).not.toContain(':ssh')
        expect(ssh).toContain('4')
        expect(document.querySelectorAll('li[aria-label^="Port"]')).toHaveLength(1)
    })

    it('filters the history query by chart interval and clears it on range change', () => {
        state.instance = { id: 'sbx_1', running: false }
        const bucket = '2026-12-07T00:00:00Z'
        state.series = [{ start: bucket, rx: 0, tx: 30720, seconds: 30 },
            { start: '2026-12-07T00:01:00Z', rx: null, tx: null, seconds: 0 }]
        state.traffic = [{ direction: 'out', target: 'example.org', outcome: 'blocked', count: 2, firstSeen: bucket, lastSeen: bucket }]
        render(<NetworkView />)
        expect(screen.getByLabelText('Host example.org').textContent).toContain('blocked')
        expect(screen.getByRole('button', { name: /No sample/ })).toBeTruthy()
        fireEvent.click(screen.getByRole('button', { name: /Received 0 B.s, sent 1 KiB.s/ }))
        expect(requests).toHaveBeenLastCalledWith('sbx_1', 1, { bucket, end: '2026-12-07T01:00:00Z' })
        fireEvent.click(screen.getByRole('button', { name: '6h' }))
        expect(requests).toHaveBeenLastCalledWith('sbx_1', 6, undefined)
    })

    it('says no internet for deny', () => {
        state.policy.data = { mode: 'deny', allowedHosts: [] }
        render(<NetworkView />)
        expect(text()).toContain('No internet')
        expect(text()).toContain('No DNS decisions recorded in this interval.')
    })

    it('collapses an allowlist to a count that opens a searchable, wildcard-first list', async () => {
        const hosts = ['github.com', 'api.openai.com', '*.npmjs.org', 'ghcr.io', 'a.io', 'b.io', 'c.io', 'd.io', '*.github.com']
        state.policy.data = { mode: 'whitelist', allowedHosts: hosts }
        state.instance = { ...state.instance, agentId: 'agt_1' }
        state.agent = { data: { name: 'code-reviewer' }, isError: false }
        render(<NetworkView />)
        expect(text()).toContain('Only 9 hosts')
        expect(text()).toContain('Everything else is blocked.')
        expect(screen.getByRole('link', { name: 'code-reviewer' }).getAttribute('href')).toBe('/deployments/agents/agt_1/settings')
        expect(text()).not.toContain('api.openai.com')

        await act(async () => { fireEvent.click(screen.getByRole('button', { name: '9 hosts' })) })
        const rows = Array.from(document.querySelectorAll('li')).map((li) => li.textContent)
        expect(rows[0]).toBe('*.github.comany subdomain')
        expect(rows[1]).toBe('*.npmjs.organy subdomain')
        expect(text()).toContain('9 hosts, 2 by subdomain')
        expect(text()).toContain('Edit in agent settings')

        fireEvent.change(screen.getByLabelText('Find a host'), { target: { value: 'openai' } })
        expect(Array.from(document.querySelectorAll('li')).map((li) => li.textContent)).toEqual(['api.openai.com'])
    })

    it('keeps a loaded rule on screen when a background refresh fails', () => {
        state.policy = { data: { mode: 'deny', allowedHosts: [] }, isLoading: false, error: new Error('blip') }
        render(<NetworkView />)
        expect(text()).toContain('No internet')
        expect(text()).not.toContain('unavailable')
    })

    it('explains a 403 as data retention', () => {
        state.policy = { isLoading: false, error: Object.assign(new Error('x'), { status: 403 }) }
        render(<NetworkView />)
        expect(text()).toContain('data retention is on')
    })

    it('streams traffic only while the sandbox runs', () => {
        state.policy.data = { mode: 'allow', allowedHosts: [] }
        state.stats = { networkRxBytes: 50_540_000, networkTxBytes: 3_250_000 }
        render(<NetworkView />)
        expect(start).toHaveBeenCalled()
        expect(text()).toContain('48.2 MB in')
        cleanup(); start.mockClear()
        state.instance = { ...state.instance, running: false }
        state.stats = undefined
        render(<NetworkView />)
        expect(start).not.toHaveBeenCalled()
        expect(text()).toContain('Shown while the sandbox runs')
    })
})
