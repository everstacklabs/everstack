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
vi.mock('./sandbox-context', () => ({
    useSandboxContext: () => ({ activeSandboxId: 'sbx_1', activeSessionId: 'ses_1', instances: [state.instance] }),
}))

import { AutomationsView } from './automations-view'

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

describe('AutomationsView', () => {
    it('reads crons in words beside the expression, with next, last and Run now', () => {
        render(<AutomationsView />)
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
        render(<AutomationsView />)
        expect(text()).toContain('/wh/p3n8/review-pr')
        expect(text()).toContain('23, none failed')
        await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Copy path' })) })
        expect(writeText).toHaveBeenCalledWith('/wh/p3n8/review-pr')
    })
    it('counts cron jobs and webhooks and names the next run in the footer', () => {
        render(<AutomationsView />)
        expect(text()).toContain('2 cron jobs')
        expect(text()).toContain('1 webhook')
        expect(text()).toContain('next run prune-cache in 12 min')
    })

    it('marks each kind with its own section and icon', () => {
        render(<AutomationsView />)
        expect(screen.getByRole('region', { name: 'Cron jobs' })).toBeTruthy()
        expect(screen.getByRole('region', { name: 'Webhooks' })).toBeTruthy()
        expect(document.querySelectorAll('section svg').length).toBeGreaterThanOrEqual(2)
    })

    it('does not claim nothing is set up when cron jobs fail to load', () => {
        state.crons = []
        state.webhooks = []
        state.cronError = new Error('boom')
        render(<AutomationsView />)
        expect(text()).not.toContain('No automations')
        expect(text()).toContain('Couldn’t load this sandbox’s cron jobs')
    })

    it('offers both kinds, explained, when nothing is set up', () => {
        state.crons = []
        state.webhooks = []
        render(<AutomationsView />)
        expect(text()).toContain('No automations')
        expect(text()).toContain('Run commands on a schedule')
        expect(screen.getByRole('button', { name: 'New cron job' })).toBeTruthy()
        fireEvent.click(screen.getByRole('button', { name: 'New webhook' }))
        expect(text()).toContain('webhook dialog open')
    })

    it('keeps an empty kind visible with a way to add one', () => {
        state.webhooks = []
        render(<AutomationsView />)
        expect(screen.getByRole('region', { name: 'Webhooks' }).textContent).toContain('No webhooks')
        fireEvent.click(screen.getByRole('button', { name: 'New webhook' }))
        expect(text()).toContain('webhook dialog open')
    })
})
