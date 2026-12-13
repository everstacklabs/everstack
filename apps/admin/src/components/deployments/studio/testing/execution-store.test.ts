import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useExecutionStore, watchTestDefinition, type ExecutionEvent } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { streamWorkflowTest } from '@/server/workflow-execution'
import { starters } from '../starters'
import { newCase, newCheck } from './cases'

vi.mock('@/server/workflow-execution', () => ({ streamWorkflowTest: vi.fn() }))
vi.mock('@/server/workflow-executions', () => ({ listWorkflowExecutions: vi.fn() }))

const stream = vi.mocked(streamWorkflowTest)
const state = useExecutionStore.getState
const studio = useStudioStore.getState
const event = (type: ExecutionEvent['type'], data: Record<string, string>): ExecutionEvent => ({
    nodeId: 'triage', nodeType: 'agent', nodeLabel: 'Triage', type, data,
})

describe('Studio streaming test session', () => {
    beforeEach(() => {
        stream.mockReset()
        state().reset()
        studio().reset()
        const { nodes, edges, name, pins } = starters().find((entry) => entry.id === 'triage')!
        studio().setWorkflowData({ name, id: 'workflow', tenantId: 'one', nodes, edges, enabled: true, version: 3 })
        studio().updateSessionVariables({ region: 'US', keep: true })
        state().openTestPanel()
        useExecutionStore.setState({ pinnedOutputs: pins, metadata: { Authorization: 'local' } })
        return watchTestDefinition()
    })

    it('copies a recorded input into an isolated case without submitting it or borrowing request credentials', () => {
        state().setLive(true)
        useExecutionStore.setState({ selectedExecutionId: 'previous-run', activeTab: 'runs' })
        const pins = state().pinnedOutputs
        state().caseFromRun('Recorded input')
        expect(state()).toMatchObject({
            live: false, metadata: {}, activeTab: 'tests', selectedCase: 0, selectedExecutionId: null,
            pinnedOutputs: pins, suite: [{ name: 'Case 1', input: 'Recorded input', assertions: [] }],
        })
        expect(Object.keys(state().metadata)).toHaveLength(0)
        state().editCase({ name: 'A case to keep' })
        state().caseFromRun('Another input')
        expect(state().suite.map((c) => c.input)).toEqual(['Recorded input', 'Another input'])
        expect(state().selectedCase).toBe(1)
        expect(stream).not.toHaveBeenCalled()
    })

    it('runs isolated cases serially with typed overrides and selects the first failure and its own trace', async () => {
        let active = 0
        stream.mockImplementation(async function* ({ messages }) {
            expect(++active).toBe(1)
            const content = messages[0].content
            yield event('node.completed', { execution_id: content })
            yield event('done', { response_content: content })
            active--
        })
        const suite = ['first', 'second', 'third'].map((value, i) => ({
            ...newCase(i, value), variables: '{"region":"CA","amount":0}', through: 'triage',
            assertions: [newCheck('equals', i === 1 ? 'wrong' : value)],
        }))
        useExecutionStore.setState({ suite })
        await state().run(suite)
        expect(stream).toHaveBeenCalledTimes(3)
        expect(stream.mock.calls[0][0]).toMatchObject({
            workflowId: 'workflow', allowExternalCalls: false, stopAfterNodeId: 'triage',
            variables: { region: 'CA', keep: true, amount: 0 }, metadata: { Authorization: 'local' },
            messages: [{ role: 'user', content: 'first' }], pinnedOutputs: { triage: { content: expect.any(String) } },
        })
        expect(state().selectedCase).toBe(1)
        expect(state().currentExecutionId).toBe('second')
        state().selectCase(0)
        expect(state().currentExecutionId).toBe('first')
        expect(state().messages).toEqual([])
        state().editCase({ input: 'fix' })
        expect(Object.keys(state().results)).toHaveLength(2)
        expect(state().events).toEqual([])
    })

    it('aborts old calls, removes stale pins, and clears live consent on graph changes', async () => {
        stream.mockImplementation(async function* (_, signal) {
            yield event('node.started', { execution_id: 'old' })
            await new Promise<void>((resolve) => {
                if (signal.aborted) resolve()
                else signal.addEventListener('abort', () => resolve(), { once: true })
            })
            yield event('done', { response_content: 'late' })
        })
        useExecutionStore.setState({ live: true })
        const run = state().run([newCase(1), newCase(2)])
        expect(state().isExecuting).toBe(true)
        studio().removeNode('triage')
        await run
        expect(stream.mock.calls[0][1].aborted).toBe(true)
        expect(stream).toHaveBeenCalledTimes(1)
        expect(state()).toMatchObject({ isExecuting: false, pinnedOutputs: {}, events: [], live: false, results: {} })
        expect(state().executionError).toMatch(/changed/)
    })

    it('creates and reselects a direct tool case without replacing an existing workflow case', async () => {
        const first = { ...newCase(1, 'order'), variables: '{"region":"EU"}' }
        useExecutionStore.setState({ suite: [first], live: true })
        state().testThrough('search_issues')
        expect(state().suite).toHaveLength(2)
        expect(state().suite[0]).toEqual(first)
        expect(state().live).toBe(false)
        state().editCase({ toolInputs: '{"query":"bill"}' })
        state().selectCase(0)
        state().testThrough('search_issues')
        expect(state().selectedCase).toBe(1)
        expect(state().suite).toHaveLength(2)
        stream.mockImplementation(async function* () { yield event('done', {}) })
        await state().run([state().suite[1]])
        expect(stream.mock.calls[0][0]).toMatchObject({
            stopAfterNodeId: 'search_issues', toolInputs: { query: 'bill' }, variables: { region: 'EU' },
        })
    })

    it('retains upstream mapping samples while editing downstream, invalidates agent output on connector edits', () => {
        const completed = event('node.completed', { output_json: '{"content":"example"}' })
        useExecutionStore.setState({ events: [completed, { ...completed, nodeId: 'ticket' }], live: true })
        studio().updateNodeLabel('ticket', 'Rename consumer')
        expect(state().events).toEqual([])
        expect(state().mappingSamples).toEqual([completed])
        studio().updateNodeLabel('reply', 'Send result')
        expect(state().mappingSamples).toEqual([completed])
        studio().updateNodeConfig('chat_model', { model: 'another' })
        expect(state().mappingSamples).toEqual([])
    })

    it('drops stale traces on import and turns off live calls when a substitute is removed', () => {
        const events = [event('node.completed', { output_json: '{}' })]
        useExecutionStore.setState({ events, live: true })
        state().setPin('triage')
        expect(state()).toMatchObject({ pinnedOutputs: {}, events: [], live: false })
        useExecutionStore.setState({ events, live: true, chatSample: 'old' })
        state().replaceSuite([newCase(1, 'next')], 0, {})
        expect(state()).toMatchObject({ events: [], live: false, selectedCase: 0, chatSample: null })
    })

    it('retains chat history only in the active tenant and never reuses live consent after closing', async () => {
        stream.mockImplementation(async function* () {
            yield event('done', { response_content: 'reply' })
        })
        useExecutionStore.setState({ live: true })
        await state().sendMessage('hello')
        state().closeTestPanel()
        state().openTestPanel()
        await state().sendMessage('again')
        expect(stream.mock.calls[1][0]).toMatchObject({ allowExternalCalls: false, messages: [
            { role: 'user', content: 'hello' }, { role: 'assistant', content: 'reply' }, { role: 'user', content: 'again' },
        ] })
        useStudioStore.setState({ tenantId: 'two' })
        expect(state()).toMatchObject({ messages: [], metadata: {}, sessionWorkflowId: null, pinnedOutputs: {} })
    })
    it('clears the last trace and result indicators when the call mode changes', () => {
        useExecutionStore.setState({
            events: [event('node.completed', {})], completedNodeIds: ['triage'], errorNodeId: 'triage',
            executionError: 'old failure', mappingSamples: [event('node.completed', {})],
        })
        state().setLive(true)
        expect(state()).toMatchObject({
            live: true, events: [], completedNodeIds: [], mappingSamples: [], executionError: null, errorNodeId: null,
        })
        useExecutionStore.setState({ isExecuting: true })
        state().setLive(false)
        expect(state().live).toBe(true)
        useExecutionStore.setState({ isExecuting: false })
    })

    it('does not overwrite the final tool case when the suite is full', () => {
        const suite = Array.from({ length: 100 }, (_, i) => newCase(i + 1, 'message ' + i))
        state().replaceSuite(suite, 99)
        state().editCase({ through: 'search_issues', toolInputs: '{}' })
        const before = state().suite
        state().testThrough('ticket')
        expect(state().suite).toBe(before)
        expect(state().executionError).toContain('Remove a case')
    })
})
