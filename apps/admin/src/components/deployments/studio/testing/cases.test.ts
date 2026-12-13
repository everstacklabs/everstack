import { describe, expect, it } from 'vitest'
import type { ExecutionEvent } from '@/stores/execution-store'
import { starters } from '../starters'
import { agentCalls, connectorStatus } from './agent-trace'
import { evaluate, exportSuite, importSuite, newCase, newCheck, toolCase, validateCase, valueAt } from './cases'
import { recordResult, traceState } from './trace-history'

function event(type: ExecutionEvent['type'], data: Record<string, string> = {}): ExecutionEvent {
    return { type, nodeId: 'triage', nodeType: 'agent', nodeLabel: 'Classify', data }
}

describe('Portable workflow suites', () => {
    it('round trips every starter and never transfers headers, consent, results or session IDs', () => {
        for (const { cases, pins, nodes, edges } of starters()) {
            const rich = cases.map((c) => ({ ...c, live: true, metadata: { Authorization: 'secret' }, results: { value: 9 } }))
            const text = exportSuite(rich, pins)
            const imported = importSuite(text, nodes, edges)
            expect(text).not.toMatch(/secret|"live"|"results"/)
            expect(imported.cases[0].id).not.toBe(cases[0].id)
            expect(exportSuite(imported.cases, imported.pins)).toEqual(text)
        }
    })

    it('rejects a deleted switch branch before any case can run', () => {
        const { cases, pins, nodes, edges } = starters().find((s) => s.id === 'orders')!
        const branch = cases[0].assertions.find((a) => a.kind === 'branch')!
        branch.expected = 'deleted'
        expect(() => validateCase(cases[0], nodes, edges)).toThrow('existing output branch')
        expect(() => importSuite(exportSuite(cases, pins), nodes, edges)).toThrow('existing output branch')
    })

    it('runs one tool as a typed step and round trips only its test arguments', () => {
        const { nodes, edges } = starters().find((entry) => entry.id === 'triage')!
        const tool = nodes.find((n) => n.id === 'search_issues')!
        const test = { ...newCase(1, 'input'), through: tool.id, toolInputs: toolCase(tool),
            assertions: [{ ...newCheck('tool'), nodeId: tool.id }, { ...newCheck('field', '5'), nodeId: tool.id, path: 'total' }] }
        expect(JSON.parse(test.toolInputs!)).toEqual({ query: '' })
        const text = exportSuite([test], { search_issues: { total: 5 } })
        expect(text).not.toMatch(/limit|ListIssues/)
        const results = importSuite(text, nodes, edges)
        expect(validateCase(results.cases[0], nodes, edges)).toEqual({})
        expect(() => validateCase({ ...test, through: 'triage' }, nodes, edges)).toThrow()
        expect(() => validateCase({ ...test, toolInputs: '[]' }, nodes, edges)).toThrow()
        const events: ExecutionEvent[] = [
            { ...event('node.completed', { tool_success: 'true', output_json: '{"total":5}', pinned: 'true' }), nodeType: 'agentTool', nodeId: tool.id },
            event('done'),
        ]
        expect(evaluate(test, events, false).success).toBe(true)
        expect(evaluate({ ...test, assertions: [{ ...newCheck('noTool'), nodeId: tool.id }] }, events, false).success).toBe(false)
    })

    it('rejects stale connector IDs, primary models used as fallbacks, bad variables and broken stop targets', () => {
        const { cases, nodes, edges } = starters().find((entry) => entry.id === 'triage')!
        const test = { ...cases[0], assertions: [{ ...newCheck('noTool'), nodeId: 'search_issues' }] }
        expect(validateCase(test, nodes, edges)).toEqual({})
        expect(() => importSuite(exportSuite([test], {}), nodes, edges.filter((e) => e.target !== 'search_issues'))).toThrow()
        expect(() => validateCase({ ...test, assertions: [{ ...newCheck('fallback'), nodeId: 'chat_model' }] }, nodes, edges)).toThrow()
        expect(() => validateCase({ ...test, variables: '{"__proto__":true}' }, nodes, edges)).toThrow()
        expect(() => importSuite(exportSuite([{ ...test, through: 'removed' }], {}), nodes, edges)).toThrow()
        expect(() => importSuite(exportSuite([test], { reply: {} }), nodes, edges)).toThrow()
        const suite = JSON.parse(exportSuite([test], {}))
        suite.cases[0].assertions[0].kind = 'toString'
        expect(() => importSuite(JSON.stringify(suite), nodes, edges)).toThrow()
        expect(() => importSuite(' '.repeat((4 << 20) + 1), nodes, edges)).toThrow(/4 MiB/)
    })

    it('compares typed output values, branch, time and canonical response JSON', () => {
        const test = newCase(1)
        test.assertions = [
            { ...newCheck('field', 'false'), nodeId: 'triage', path: 'structured.results[0].active' },
            { ...newCheck('present'), nodeId: 'triage', path: 'structured.results[0].total' },
            { ...newCheck('branch', 'ok'), nodeId: 'triage' },
            { ...newCheck('skipped'), nodeId: 'manual' },
            newCheck('json', '{"nested":{"a":5,"b":[null]}}'), newCheck('duration', '20'),
        ]
        const events = [
            event('node.completed', { output_json: '{"structured":{"results":[{"active":false,"total":null}]}}', handle: 'ok' }),
            event('done', { response_content: '{"nested":{"b":[null],"a":5}}', total_duration_ms: '19' }),
        ]
        expect(evaluate(test, events, false).success).toBe(true)
        test.assertions[0].expected = '"false"'
        expect(evaluate(test, events, false).success).toBe(false)
        expect(valueAt({ body: '[{"count":0}]' }, 'body[0].count')).toBe(0)
        expect(valueAt({}, 'constructor')).toBeUndefined()
    })

    it('distinguishes transport failures, recovered errors, and expected failures', () => {
        const test = { ...newCase(1), assertions: [newCheck('error', 'failed')] }
        expect(evaluate(test, [], false, 'failed fetch').success).toBe(false)
        const failure = { ...event('node.error'), error: 'request failed' }
        expect(evaluate(test, [failure], false).success).toBe(true)
        const handled = [{ ...failure, data: { recovered: 'true', handle: 'error' } }, event('done', { recovered: 'true' })]
        expect(evaluate(test, handled, false).success).toBe(false)
        expect(evaluate(newCase(1), handled, false)).toMatchObject({ success: true, recovered: true })
        expect(traceState(handled).errorNodeId).toBeNull()
    })

    it('pairs simultaneous tool calls, obscures skill bodies, records pins, and checks fallback use', () => {
        const tool = { tool_name: 'wf_lookup', tool_call_id: 'tool', connector_id: 'lookup' }
        const skill = { tool_name: 'use_skill', tool_call_id: 'skill', connector_id: 'rules' }
        const fallback = { from_model: 'a', to_model: 'b', connector_id: 'backup', attempt: '1' }
        const events = [
            event('agent.fallback.triggered', fallback), event('agent.fallback.succeeded', fallback),
            event('agent.tool_call.start', { ...tool, tool_args: '{"query":"invoice"}' }),
            event('agent.tool_call.start', { ...skill, tool_args: '{"skill_name":"invoice"}' }),
            event('agent.tool_call.end', { ...skill, tool_success: 'true', tool_result: 'instructions' }),
            event('agent.tool_call.end', { ...tool, tool_success: 'true', tool_result: '{"id":2}', pinned: 'true' }),
            event('node.completed'), event('done'),
        ]
        const calls = agentCalls(events, 'triage')
        expect(calls).toHaveLength(3)
        expect(calls[0]).toMatchObject({ kind: 'fallback', status: 'succeeded', name: 'a → b' })
        expect(calls[1]).toMatchObject({ pinned: true, output: '{"id":2}' })
        expect(calls[2]).toMatchObject({ name: 'invoice', kind: 'skill', status: 'succeeded', output: undefined })
        expect(connectorStatus(events, 'rules')).toBe('succeeded')
        expect(connectorStatus([events[0], event('node.error')], 'backup')).toBe('failed')
        const test = { ...newCase(1), assertions: [
            { ...newCheck('fallback'), nodeId: 'backup' }, { ...newCheck('skill'), nodeId: 'rules' },
            { ...newCheck('tool'), nodeId: 'lookup' }, { ...newCheck('noTool'), nodeId: 'write' },
        ] }
        expect(evaluate(test, events, true).success).toBe(true)
        const attempted = event('agent.tool_call.start', { ...tool, connector_id: 'write' })
        expect(evaluate(test, [attempted, ...events], true).success).toBe(false)
    })

    it('retains bounded, distinct step traces and drops old traces without losing reports', () => {
        const result = evaluate(newCase(1), [event('done')], false)
        const events = [event('node.started', { execution_id: 'B' }), event('chunk'), event('node.completed'), event('done')]
        const results = recordResult({ a: { ...result, trace: { events: [], bytes: 8 << 20 } } }, 'b', result, events)
        expect(results.a.success).toBe(true)
        expect(results.a.trace).toBeUndefined()
        expect(results.b.trace?.events).toEqual([events[0], events[2]])
        expect(traceState(results.b.trace!.events)).toMatchObject({ currentExecutionId: 'B', completedNodeIds: ['triage'] })
    })
})
