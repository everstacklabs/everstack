// @vitest-environment jsdom

import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useStudioStore } from '@/stores/studio-store'
import { useExecutionStore } from '@/stores/execution-store'
import { streamWorkflowTest } from '@/server/workflow-execution'
import { starters } from '../starters'
import { WorkflowTriggers } from './workflow-triggers'

const { mutate, activity, target } = vi.hoisted(() => ({
    mutate: vi.fn(),
    activity: vi.fn(() => ({ data: { executions: [{ id: 'run', status: 'completed', durationMs: 7, inputRendered: '{"ticket":42}' }] } })),
    target: vi.fn(),
}))

vi.mock('@/server/workflow-execution', () => ({ streamWorkflowTest: vi.fn() }))
vi.mock('@/server/workflow-executions', () => ({ listWorkflowExecutions: vi.fn() }))
vi.mock('@tanstack/react-router', async (load) => ({
    ...await load<typeof import('@tanstack/react-router')>(),
    Link: ({ children }: { children: ReactNode }) => <span>{children}</span>,
}))
vi.mock('@/hooks/deployments/use-agent-triggers', () => ({
    useWorkflowTriggers: () => ({ data: [{
        id: 'trigger', agentId: 'ops', name: 'Weekdays', enabled: false, triggerType: 'cron', cronExpression: '0 9 * * 1-5',
    }] }),
    useUpdateTrigger: () => ({ mutate }),
    useTriggerExecutions: activity,
}))
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgents: () => ({ data: [{ id: 'ops', name: 'Operations' }] }) }))
vi.mock('@/components/deployments/agents/create-trigger-dialog', () => ({
    CreateTriggerDialog: ({ workflow }: { workflow: unknown }) => { target(workflow); return null },
}))

const studio = useStudioStore.getState
const session = useExecutionStore.getState
const button = (name: string | RegExp) => screen.getByRole('button', { name })

describe('Workflow triggers', () => {
    beforeEach(() => {
        vi.clearAllMocks()
        studio().reset()
        session().reset()
        const { nodes, edges } = starters().find((item) => item.id === 'triage')!
        studio().setWorkflowData({ id: 'wf', enabled: true, version: 4, name: 'Live tickets', nodes, edges })
    })
    afterEach(cleanup)

    it('disables creation and resume for unpublished drafts, while retaining access to past runs', () => {
        useStudioStore.setState({ enabled: false })
        render(<WorkflowTriggers />)
        expect(button('Add trigger').hasAttribute('disabled')).toBe(true)
        expect(activity).not.toHaveBeenCalled()
        fireEvent.click(button(/Weekdays/))
        expect(screen.queryByText('Resume trigger')).toBeNull()
        expect(activity).toHaveBeenCalledWith('trigger', 5)
        expect(screen.getByText('Operations automations')).toBeTruthy()
    })

    it('uses the published target and shows caller requirements after the draft changes', () => {
        studio().setName('Draft title')
        studio().removeNode('triage')
        render(<WorkflowTriggers />)
        expect(screen.getByText('Published v4')).toBeTruthy()
        expect(screen.getByText(/without a signed-in caller/)).toBeTruthy()
        fireEvent.click(button('Add trigger'))
        expect(target).toHaveBeenCalledWith({ id: 'wf', name: 'Live tickets', version: 4 })
    })

    it('requires a second action to resume and only copies recorded input into an isolated case', () => {
        useExecutionStore.setState({ metadata: { Authorization: 'temporary' }, live: true })
        render(<WorkflowTriggers />)
        fireEvent.click(button(/Weekdays/))
        fireEvent.click(button('Resume trigger'))
        expect(mutate).not.toHaveBeenCalled()
        fireEvent.click(button('Cancel'))
        expect(mutate).not.toHaveBeenCalled()
        fireEvent.click(button('Resume trigger'))
        fireEvent.click(button('Confirm resume'))
        expect(mutate).toHaveBeenCalledTimes(1)
        expect(mutate.mock.calls[0][0]).toEqual({ id: 'trigger', enabled: true })
        fireEvent.click(button('Copy input to isolated test'))
        expect(session().metadata).toEqual({})
        expect(session().live).toBe(false)
        expect(session().suite[0].input).toBe('{"ticket":42}')
        expect(streamWorkflowTest).not.toHaveBeenCalled()
    })
})
