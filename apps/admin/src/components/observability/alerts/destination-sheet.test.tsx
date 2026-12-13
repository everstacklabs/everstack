// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterAll, beforeAll, afterEach, describe, expect, it, vi } from 'vitest'
import { NotificationTargetSheet } from '@/components/observability/alerts/destination-sheet'
import { AlertRuleSheet } from '@/components/observability/alerts/alert-rule-sheet'
import { destinations } from './destinations'
import { NotificationTargetType as Type } from '@everstack/proto/everstack/alerts/v1/alerts_pb'
import type { NotificationTarget } from '@/server/alerts'

// Keep provider icons offline so their requests cannot outlive the test DOM.
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('./slack-connection', () => ({ SlackConnection: () => null }))
const api = vi.hoisted(() => ({ create: vi.fn(), update: vi.fn(), test: vi.fn(), createRule: vi.fn(), channels: vi.fn() }))
vi.mock('@/hooks/observability/use-alerts', () => ({
    useCreateAlertRule: () => ({ mutateAsync: api.createRule }),
    useUpdateAlertRule: () => ({}),
    useNotificationTargets: () => ({ data: [] }),
    useCreateNotificationTarget: () => ({ mutateAsync: api.create, reset: vi.fn() }),
    useUpdateNotificationTarget: () => ({ mutateAsync: api.update }),
    useTestNotificationTarget: () => ({ reset: vi.fn(), mutate: api.test }),
    useOrganizationId: () => 'org-a',
}))
vi.mock('@/hooks/deployments/use-channels', () => ({
    useChannels: (_: unknown, active: boolean) => { if (active) api.channels(); return {} },
    usePlatformChannels: () => ({}),
}))

beforeAll(() => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('matchMedia', () => ({matches: false, addEventListener() {}, removeEventListener() {}}))
})
afterAll(() => vi.unstubAllGlobals())
afterEach(() => { cleanup(); vi.clearAllMocks() })

describe('Alert destination sheet', () => {
    for (const provider of destinations.filter(p => p.type !== Type.EMAIL && p.type !== Type.WEBHOOK)) {
        it(`creates a ${provider.label} destination and returns it to the rule`, async () => {
            const onCreated = vi.fn()
            const onOpenChange = vi.fn()
            api.create.mockResolvedValue({ target: { id: 'created' } })
            render(<NotificationTargetSheet open mode="create" onOpenChange={onOpenChange} onCreated={onCreated} />)
            fireEvent.click(screen.getByRole('button', { name: provider.label }))
            fireEvent.change(screen.getByLabelText('Destination name'), { target: { value: 'On-call' } })
            fireEvent.change(screen.getByLabelText(provider.field), { target: { value: 'provider-credential' } })
            fireEvent.click(screen.getByRole('button', { name: 'Create destination' }))
            await waitFor(() => expect(onCreated).toHaveBeenCalledWith({ id: 'created' }))
            expect(api.create).toHaveBeenCalledWith(expect.objectContaining({ targetType: provider.type, name: 'On-call', destinationCredential: 'provider-credential', channelConfigId: undefined }))
            expect(api.channels).not.toHaveBeenCalled()
            expect(onOpenChange).toHaveBeenCalledWith(false)
        })
    }

    it('returns to an unsaved rule and submits both its name and the new target ID', async () => {
        api.create.mockResolvedValue({ target: { id: 'fresh-slack' } })
        render(<AlertRuleSheet open mode="create" onOpenChange={vi.fn()} />)
        fireEvent.mouseDown(screen.getByRole('tab', { name: 'Settings' }), { button: 0 })
        fireEvent.change(screen.getByPlaceholderText('High Error Rate on GPT-4'), { target: { value: 'Production failures' } })
        fireEvent.mouseDown(screen.getByRole('tab', { name: 'Notify' }), { button: 0 })
        fireEvent.click(screen.getByRole('button', { name: 'New destination' }))
        fireEvent.click(screen.getByRole('button', { name: 'Slack' }))
        fireEvent.change(screen.getByLabelText('Destination name'), { target: { value: 'Operations' } })
        fireEvent.change(screen.getByLabelText('Incoming webhook URL'), { target: { value: 'webhook' } })
        fireEvent.click(screen.getByRole('button', { name: 'Create destination' }))
        await waitFor(() => expect(screen.queryByLabelText('Destination name')).toBeNull())
        expect(api.createRule).not.toHaveBeenCalled()
        fireEvent.click(screen.getByRole('button', { name: 'Create Rule' }))
        await waitFor(() => expect(api.createRule).toHaveBeenCalledWith(expect.objectContaining({ name: 'Production failures', targetIds: ['fresh-slack'] })))
    })

    it('sends a draft test without creating the destination', () => {
        render(<NotificationTargetSheet open mode="create" initialType={Type.PAGERDUTY} onOpenChange={vi.fn()} />)
        fireEvent.change(screen.getByLabelText('Routing key'), { target: { value: 'draft-routing-key' } })
        fireEvent.click(screen.getByRole('button', { name: 'Send test' }))
        expect(api.test).toHaveBeenCalledWith({ draftType: Type.PAGERDUTY, destinationCredential: 'draft-routing-key' })
        expect(api.create).not.toHaveBeenCalled()
    })

    it('opens directly on the provider from Integrations and clears its credential when closed', () => {
        const props = { mode: 'create' as const, onOpenChange: vi.fn(), initialType: Type.SLACK }
        const view = render(<NotificationTargetSheet {...props} open />)
        fireEvent.change(screen.getByLabelText('Incoming webhook URL'), { target: { value: 'private' } })
        view.rerender(<NotificationTargetSheet {...props} open={false} />)
        view.rerender(<NotificationTargetSheet {...props} open />)
        expect((screen.getByLabelText('Incoming webhook URL') as HTMLInputElement).value).toBe('')
    })

    it('omits the credential when renaming a saved destination', async () => {
        const target = { id: 'id', name: 'On-call', targetType: Type.SLACK, minSeverity: 2, enabled: true } as NotificationTarget
        render(<NotificationTargetSheet open mode="edit" target={target} onOpenChange={vi.fn()} />)
        fireEvent.change(screen.getByLabelText('Destination name'), { target: { value: 'Ops' } })
        fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
        await waitFor(() => expect(api.update).toHaveBeenCalledWith(expect.objectContaining({ name: 'Ops', destinationCredential: undefined })))
    })
})
