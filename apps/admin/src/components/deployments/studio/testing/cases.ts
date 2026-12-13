import type { TestTrace } from './trace-history'
import type { JsonObject } from '@everstack/client'
import type { ExecutionEvent } from '@/stores/execution-store'
import type { StudioEdge, StudioNode, AutomationConfigs } from '../types'
import { isResource, owner } from '../utils/agent-bindings'
import { getNodeHandles, pinnable } from '../node-registry'

export const checks = {
    equals: 'Response equals',
    contains: 'Response contains',
    json: 'Response JSON equals',
    field: 'Output field equals',
    present: 'Output field exists',
    ran: 'Step ran',
    skipped: 'Step skipped',
    branch: 'Branch taken',
    tool: 'Tool succeeded',
    noTool: 'Tool never called',
    skill: 'Skill loaded',
    fallback: 'Fallback succeeded',
    duration: 'Duration below (ms)',
    error: 'Run fails with',
} as const
export type Assertion = { kind: keyof typeof checks; nodeId: string; path: string; expected: string }
export type TestCase = {
    id: string
    name: string
    input: string
    variables: string
    toolInputs?: string
    through: string
    assertions: Assertion[]
}
export type Pins = Record<string, JsonObject>
export type RunResult = {
    trace?: TestTrace
    success: boolean
    response: string
    duration: number
    checks: { pass: boolean; label: string; actual: string }[]
    error?: string
    steps: number
    discarded: number
    live: boolean
    recovered: boolean
}

export const MAX_CASES = 100
export const newCase = (index: number, input = ''): TestCase => ({
    id: crypto.randomUUID(), name: 'Case ' + index, input, variables: '{}', through: '', assertions: [],
})
export const newCheck = (kind: Assertion['kind'] = 'contains', expected = ''): Assertion => ({
    kind, nodeId: '', path: '', expected,
})
export function isObject(value: unknown): value is JsonObject {
    return !!value && typeof value === 'object' && !Array.isArray(value)
}
export function parseObject(text: string): JsonObject {
    const value: unknown = JSON.parse(text)
    if (!isObject(value)) throw new Error('Use a JSON object with named fields')
    return value
}
export function validKey(key: string) {
    return /^[A-Za-z][A-Za-z0-9_-]{0,63}$/.test(key) && !['constructor', 'prototype'].includes(key)
}
export function caseVariables(text: string): JsonObject {
    const vars = parseObject(text || '{}')
    const invalid = Object.keys(vars).find((name) => !validKey(name))
    if (invalid !== undefined) throw new Error('Invalid variable name "' + invalid + '"')
    return vars
}
export function stepOutput(event?: ExecutionEvent): JsonObject | undefined {
    if (!event?.data?.output_json) return
    try { return parseObject(event.data.output_json) } catch { return }
}
export function valueAt(value: unknown, path: string): unknown {
    let rest = path.trim()
    for (let i = 0; rest && i < 48; i++) {
        if (typeof value === 'string') {
            try { value = JSON.parse(value) } catch { return }
        }
        if (Array.isArray(value)) {
            const index = /^\[(\d+)\]/.exec(rest)
            if (!index) return
            value = value[Number(index[1])]
            rest = rest.slice(index[0].length)
        } else if (isObject(value)) {
            if (Object.hasOwn(value, rest)) return value[rest]
            const name = /^[^.[\]]+/.exec(rest)?.[0]
            if (!name || !Object.hasOwn(value, name)) return
            value = value[name]
            rest = rest.slice(name.length)
        } else return
        if (rest.startsWith('.') && rest.length > 1) rest = rest.slice(1)
        else if (rest && !rest.startsWith('[')) return
    }
    return rest ? undefined : value
}
function stableJSON(value: unknown): string {
    return JSON.stringify(value, (_, v: unknown) => isObject(v)
        ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, v[k]]))
        : v)
}
export const checksConnector = (kind: Assertion['kind']) => ['tool', 'noTool', 'skill', 'fallback'].includes(kind)
export function acceptsNode(node: StudioNode, edges: StudioEdge[], kind?: Assertion['kind'], through?: string) {
    const type = node.data.nodeType
    if (kind === 'branch') return getNodeHandles(type, node.data.config).some((h) => h.type === 'source')
    if (kind && checksConnector(kind)) {
        const handle = owner(node.id, edges)?.sourceHandle
        if (kind === 'fallback') return type === 'agentModel' && handle === 'ai:fallback'
        if (kind === 'skill') return type === 'agentSkill' && handle === 'ai:skill'
        return type === 'agentTool' && handle === 'ai:tool'
    }
    if (type === 'agentTool' && (!kind || through === node.id)) return owner(node.id, edges)?.sourceHandle === 'ai:tool'
    return !isResource(type)
}

// Only author-declared parameters appear in the sample. Fixed mappings,
// endpoint, headers and credentials never become model inputs.
export function toolCase(node?: StudioNode) {
    if (node?.data.nodeType !== 'agentTool') return
    const config = node.data.config as AutomationConfigs['agentTool']
    const defaults = { string: '', integer: 0, number: 0, boolean: false, array: [], object: {} }
    return JSON.stringify(Object.fromEntries((config.inputs ?? []).map((f) => [f.name, defaults[f.type]])), null, 2)
}

export function toolInputObject(text: string) {
    const value = parseObject(text)
    if (new TextEncoder().encode(JSON.stringify(value)).length > 256 * 1024) throw new Error('Tool inputs must fit within 256 KiB')
    return value
}
export const needsNode = (kind: Assertion['kind']) => checksConnector(kind) || ['ran', 'skipped', 'field', 'present', 'branch'].includes(kind)
export const needsPath = (kind: Assertion['kind']) => kind === 'field' || kind === 'present'
export const needsExpected = (kind: Assertion['kind']) => !checksConnector(kind) && !['ran', 'skipped', 'present'].includes(kind)

export function validateCase(test: TestCase, nodes: StudioNode[], edges: StudioEdge[]) {
    if (test.through && !nodes.some((n) => n.id === test.through && acceptsNode(n, edges))) throw new Error('Choose an existing stop step')
    const tool = nodes.find((n) => n.id === test.through && n.data.nodeType === 'agentTool')
    if (!!tool !== (test.toolInputs !== undefined)) throw new Error('Use tool inputs only with a connected tool target')
    if (test.toolInputs !== undefined) toolInputObject(test.toolInputs)
    for (const a of test.assertions) {
        if (needsNode(a.kind) && !nodes.some((n) => n.id === a.nodeId && acceptsNode(n, edges, a.kind, test.through))) throw new Error('Choose an existing step for each check')
        if (needsPath(a.kind) && !a.path.trim()) throw new Error('Specify a field path')
        if (['error', 'branch', 'contains'].includes(a.kind) && !a.expected.trim()) throw new Error('Specify the expected text')
        if (a.kind === 'branch') {
            const node = nodes.find((n) => n.id === a.nodeId)
            if (!node || !getNodeHandles(node.data.nodeType, node.data.config).some((h) => h.type === 'source' && h.id === a.expected)) {
                throw new Error('Choose an existing output branch')
            }
        }
        if (a.kind === 'duration' && (!Number.isFinite(Number(a.expected)) || Number(a.expected) <= 0)) throw new Error('Enter a positive duration in ms')
        if (a.kind === 'json' || a.kind === 'field') JSON.parse(a.expected)
    }
    return caseVariables(test.variables)
}

export function evaluate(test: TestCase, events: ExecutionEvent[], live: boolean, failure?: string): RunResult {
    const done = events.find((e) => e.type === 'done')
    const response = done?.data?.response_content ?? events.filter((e) => e.type === 'chunk').map((e) => e.chunkContent).join('')
    const duration = Number(done?.data?.total_duration_ms ?? done?.durationMs ?? 0)
    const steps = events.filter((e) => e.type === 'node.completed' || e.type === 'node.error')
    const terminal = events.find((e) => e.type === 'error' || (e.type === 'node.error' && e.data?.recovered !== 'true'))
    const error = terminal?.error || failure || (!done ? 'The gateway closed the stream without a result' : undefined)
    const expectsError = test.assertions.some((a) => a.kind === 'error')
    const results = test.assertions.map(({ kind, nodeId, path, expected }) => {
        const step = steps.find((e) => e.nodeId === nodeId)
        let label = step?.nodeLabel
        let pass = false
        let actual = response
        switch (kind) {
            case 'contains': pass = response.includes(expected); break
            case 'equals': pass = response === expected; break
            case 'json':
                try { pass = stableJSON(JSON.parse(response)) === stableJSON(JSON.parse(expected)) } catch { pass = false }
                break
            case 'tool':
            case 'noTool':
            case 'skill':
            case 'fallback': {
                const matching = events.filter((e) => e.data?.connector_id === nodeId || (e.nodeType === 'agentTool' && e.nodeId === nodeId))
                const called = matching.some((e) => e.nodeType === 'agentTool' || e.type.startsWith('agent.tool_call.'))
                const hit = matching.find((e) => kind === 'fallback' ? e.type === 'agent.fallback.succeeded'
                    : (e.type === 'agent.tool_call.end' || (e.nodeType === 'agentTool' && e.type === 'node.completed')) && e.data?.tool_success === 'true')
                pass = kind === 'noTool' ? !called : !!hit
                label = matching[0]?.data?.tool_name ?? matching[0]?.data?.to_model ?? nodeId
                actual = hit ? hit.data?.pinned === 'true' ? 'Succeeded with pin' : 'Succeeded' : matching.length ? 'Attempted' : 'Unused'
                break
            }
            case 'ran':
            case 'skipped':
                pass = Boolean(step) === (kind === 'ran')
                actual = step ? 'Ran' : 'Skipped'
                break
            case 'present':
            case 'field': {
                const field = valueAt(stepOutput(step), path)
                actual = field === undefined ? 'Missing' : JSON.stringify(field)
                pass = field !== undefined && (kind === 'present' || stableJSON(field) === stableJSON(JSON.parse(expected)))
                break
            }
            case 'branch':
                actual = step?.data?.handle ?? 'Skipped'
                pass = step?.data?.handle === expected
                break
            case 'duration':
                actual = duration + ' ms'
                pass = !!done && duration < Number(expected)
                break
            case 'error':
                actual = error ?? 'No error'
                // A transport failure must never satisfy a workflow assertion.
                pass = !!terminal?.error && terminal.error.includes(expected)
                break
        }
        return { pass, label: [label, checks[kind], needsPath(kind) && path, needsExpected(kind) && expected].filter(Boolean).join(' '), actual: actual.slice(0, 500) }
    })
    return {
        success: !!error === expectsError && results.every((r) => r.pass),
        error, response: response.slice(0, 32 * 1024), duration, steps: steps.length, checks: results,
        live, discarded: Number(done?.data?.state_writes_discarded ?? 0), recovered: done?.data?.recovered === 'true',
    }
}

// Suites are explicit, portable fixtures. Never export headers, session
// overrides, results or live-call permissions. Imported IDs are regenerated.
export function exportSuite(cases: TestCase[], pins: Pins) {
    return JSON.stringify({ version: 1, cases: cases.map(({ name, input, through, assertions, variables, toolInputs }) => ({
        name, input, through,
        assertions: assertions.map(({ kind, nodeId, path, expected }) => ({ kind, nodeId, path, expected })),
        variables: caseVariables(variables),
        ...(toolInputs !== undefined && { toolInputs: toolInputObject(toolInputs) }),
    })), pins }, null, 2)
}
export function importSuite(text: string, nodes: StudioNode[], edges: StudioEdge[]) {
    if (new TextEncoder().encode(text).length > 4 << 20) throw new Error('Suites must fit within 4 MiB')
    const obj = parseObject(text)
    if (obj.version !== 1 || !Array.isArray(obj.cases) || !obj.cases.length || obj.cases.length > MAX_CASES) throw new Error('Expected a Studio suite with 1 to 100 cases')
    const cases = obj.cases.map((raw, index) => {
        if (!isObject(raw) || typeof raw.input !== 'string' || typeof raw.name !== 'string' || !Array.isArray(raw.assertions) || raw.assertions.length > 50) throw new Error('Invalid case ' + (index + 1))
        const test = newCase(index + 1, raw.input)
        test.name = raw.name
        test.variables = JSON.stringify(raw.variables ?? {}, null, 2)
        if (raw.through !== undefined && typeof raw.through !== 'string') throw new Error('Invalid stop step in ' + test.name)
        test.through = raw.through ?? ''
        if (raw.toolInputs !== undefined) {
            if (!isObject(raw.toolInputs)) throw new Error('Invalid tool inputs in ' + test.name)
            test.toolInputs = JSON.stringify(raw.toolInputs, null, 2)
        }
        test.assertions = raw.assertions.map((a) => {
            if (!isObject(a) || typeof a.kind !== 'string' || !Object.hasOwn(checks, a.kind) ||
                typeof a.nodeId !== 'string' || typeof a.expected !== 'string' || typeof a.path !== 'string') throw new Error('Invalid check in ' + test.name)
            return { kind: a.kind as Assertion['kind'], nodeId: a.nodeId, expected: a.expected, path: a.path }
        })
        validateCase(test, nodes, edges)
        return test
    })
    if (!isObject(obj.pins ?? {})) throw new Error('Invalid pinned outputs')
    const pins: Pins = Object.create(null)
    for (const [id, value] of Object.entries(obj.pins ?? {})) {
        if (!nodes.some((n) => n.id === id && pinnable.has(n.data.nodeType) && (!isResource(n.data.nodeType) || owner(id, edges))) || !isObject(value) ||
            new TextEncoder().encode(JSON.stringify(value)).length > 256 << 10) throw new Error('Invalid pinned step ' + id)
        pins[id] = value
    }
    return { cases, pins }
}
