// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const now = Date.now()
const iso = (offsetMs: number) => new Date(now + offsetMs).toISOString()

const state: Record<string, any> = {}
const runNow = vi.fn()

vi.mock('@tanstack/react-router', () => ({
    Link: ({ children, params, search, to, ...rest }: any) => {
        let href = to.replace('$agentId', params?.agentId ?? '')
        if (search?.sessionId) href += `?sessionId=${search.sessionId}`
        return <a href={href} {...rest}>{children}</a>
    },
}))
vi.mock('@everstack/ui/components', async (importOriginal) => ({ ...(await importOriginal<object>()), toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('./create-cron-dialog', () => ({ CreateCronDialog: ({ open }: any) => (open ? <div>cron dialog open</div> : null) }))
vi.mock('./create-webhook-dialog', () => ({ CreateWebhookDialog: ({ open }: any) => (open ? <div>webhook dialog open</div> : null) }))
vi.mock('@/hooks/deployments/use-sandbox', () => {
    const mutation = () => ({ mutate: vi.fn(), isPending: false })
    return {
        useSandboxCrons: () => ({ data: { crons: state.crons }, isLoading: false, error: state.cronError ?? null }),
        useSandboxWebhooks: () => ({ data: { webhooks: state.webhooks }, isLoading: false, error: null }),
        useRunCronNow: () => ({ mutate: runNow, isPending: false }),
        useUpdateCron: mutation,
        useDeleteCron: mutation,
        useDeleteWebhook: mutation,
        useSandboxEvents: () => ({ data: { events: state.events, totalCount: state.total }, isLoading: false, error: null }),
    }
})
vi.mock('@/hooks/deployments/use-agents', () => ({
    useAgent: (id: string) => ({ data: id ? { name: 'code-reviewer' } : undefined, isError: false }),
    useAgentSessionLookup: (sessionId?: string) => ({ data: sessionId ? state.session : undefined }),
}))
vi.mock('./sandbox-context', () => ({
    useSandboxContext: () => ({ activeSandboxId: 'sbx_1', activeSessionId: 'ses_1', instances: [state.instance] }),
}))

import { ActivityView, at, relative } from './activity-view'

const cron = (over: Record<string, unknown> = {}) => ({
    id: 'c1', name: 'nightly-sync', schedule: '0 2 * * *', command: 'git pull && pnpm install', enabled: true,
    nextRunAt: iso(15 * 3_600_000), lastRunAt: iso(-60_000), runCount: 4, errorCount: 0, ...over,
})

beforeEach(() => {
    state.instance = { id: 'sbx_1', sessionId: 'ses_1', name: 'tidy-wren', agentId: 'agt_1' }
    state.session = null
    state.crons = [cron(), cron({ id: 'c2', name: 'prune-cache', schedule: '*/30 * * * *', nextRunAt: iso(12 * 60_000), lastError: 'exit 1' })]
    state.webhooks = [{ id: 'w1', name: 'review-pr', path: 'p3n8/review-pr', command: './run.sh review', enabled: true, triggerCount: 23, errorCount: 0, lastTriggeredAt: iso(-120_000) }]
    state.events = [
        { id: '2', eventType: 'exec.done', message: 'Execution completed', durationMs: 6800, createdAt: iso(-5_000) },
        { id: '1', eventType: 'git.clone', message: 'Git clone completed', durationMs: 3400, createdAt: iso(-50_000) },
    ]
    state.total = 142
    state.cronError = null
    runNow.mockClear()
})
afterEach(cleanup)

const text = () => document.body.textContent ?? ''

describe('ActivityView', () => {
    it('names the owning agent and links to it', () => {
        render(<ActivityView />)
        expect(text()).toContain('code-reviewer')
        expect(screen.getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe('/deployments/agents/agt_1/settings')
    })

    it('links an agent-run sandbox to its traces, and shows no owner for a manual one', () => {
        state.instance = { ...state.instance, agentId: undefined }
        state.session = { agentId: 'agt_9' }
        render(<ActivityView />)
        expect(screen.getByRole('link', { name: 'View the run’s traces' }).getAttribute('href')).toBe('/observability/traces?sessionId=ses_1')
        cleanup()
        state.session = null
        render(<ActivityView />)
        expect(text()).not.toContain('owns this sandbox')
        expect(text()).not.toContain('View the run')
    })

    it('reads crons in words beside the expression, with next, last and Run now', () => {
        render(<ActivityView />)
        expect(text()).toContain('Daily at 02:00')
        expect(text()).toContain('0 2 * * *')
        expect(text()).toContain('Every 30 min')
        expect(text()).toContain('in 15 h')
        expect(text()).toContain('failed today')
        fireEvent.click(screen.getAllByRole('button', { name: 'Run now' })[0])
        expect(runNow).toHaveBeenCalledWith('c1', expect.anything())
    })

    it('shows the webhook path and copies it', async () => {
        const writeText = vi.fn().mockResolvedValue(undefined)
        Object.assign(navigator, { clipboard: { writeText } })
        render(<ActivityView />)
        expect(text()).toContain('/wh/p3n8/review-pr')
        expect(text()).toContain('23, none failed')
        await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copy path of review-pr' })) })
        expect(writeText).toHaveBeenCalledWith('/wh/p3n8/review-pr')
    })

    it('lists events newest first with durations, and counts in the footer', () => {
        render(<ActivityView />)
        const rows = Array.from(document.querySelectorAll('ol li')).map((li) => li.textContent ?? '')
        expect(rows[0]).toContain('Execution completed')
        expect(rows[0]).toContain('6.8 s')
        expect(rows[1]).toContain('Git clone completed')
        expect(text()).toContain('2 crons')
        expect(text()).toContain('1 webhook')
        expect(text()).toContain('next run prune-cache in 12 min')
        expect(text()).toContain('142 events')
    })

    it('marks a failed cron run as failed and shows why', () => {
        state.events = [{ id: '5', eventType: 'cron.trigger', message: "Cron 'prune-cache' executed", error: 'exit status 1', metadata: { status: 'failed' }, createdAt: iso(-1_000) }]
        render(<ActivityView />)
        const row = document.querySelector('ol li')!
        expect(row.textContent).toContain('exit status 1')
        expect(row.querySelector('span.block.text-danger')?.textContent).toBe("Cron 'prune-cache' executed")
    })

    it('does not claim nothing is scheduled when crons fail to load', () => {
        state.crons = []
        state.webhooks = []
        state.cronError = new Error('boom')
        render(<ActivityView />)
        expect(text()).not.toContain('Nothing runs on this sandbox')
        expect(text()).toContain('Couldn’t load this sandbox’s crons')
    })

    it('offers to add a cron or webhook when nothing is scheduled', () => {
        state.crons = []
        state.webhooks = []
        render(<ActivityView />)
        expect(text()).toContain('Nothing runs on this sandbox on a schedule or when called.')
        fireEvent.click(screen.getByRole('button', { name: 'New webhook' }))
        expect(text()).toContain('webhook dialog open')
    })
})

describe('time words', () => {
    it('says relative times plainly', () => {
        expect(relative(new Date(now + 12 * 60_000).toISOString(), now)).toBe('in 12 min')
        expect(relative(new Date(now - 3 * 3_600_000).toISOString(), now)).toBe('3 h ago')
        expect(relative(new Date(now + 20_000).toISOString(), now)).toBe('in under a minute')
    })
    it('says today and yesterday', () => {
        const base = new Date('2026-12-05T12:00:00')
        expect(at(new Date('2026-12-05T02:00:00').toISOString(), base)).toBe('today 02:00')
        expect(at(new Date('2026-12-04T14:10:00').toISOString(), base)).toBe('yesterday 14:10')
    })
})
