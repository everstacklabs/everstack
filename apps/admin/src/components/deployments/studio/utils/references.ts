import { owner } from './agent-bindings'
import type { JsonObject } from '@everstack/client'
import type { ExecutionEvent } from '@/stores/execution-store'
import type { StudioEdge, StudioNode, StudioNodeType } from '../types'
import { isObject, stepOutput, valueAt, caseVariables, type Pins } from '../testing/cases'
import { workflowResources, upstream } from './draft'

const outputs: Partial<Record<StudioNodeType, string[]>> = {
    provider: ['content', 'model'], agent: ['content'], function: ['result'],
    httpRequest: ['body', 'status_code', 'items', 'count', 'pages', 'limited'], webhook: ['body', 'status_code'],
    memory: ['results', 'results_text'], mcpTool: ['result', 'content'],
    items: ['items', 'count', 'value'], merge: ['items', 'count', 'value'],
    subWorkflow: ['result', 'items', 'content', 'count', 'executionIds', 'version'],
    switch: ['route'], stt: ['text'], state: ['value', 'previous', 'changed'],
    wait: ['seconds'], start: ['message_count', 'variable_count'],
}

export type Reference = { path: string; group: string; type: string; preview?: string }
export type ReferenceArgs = {
    nodeId: string
    nodes: StudioNode[]
    edges: StudioEdge[]
    input: string
    variables: JsonObject
    caseOverrides?: string
    metadata: Record<string, string>
    events: ExecutionEvent[]
    pins: Pins
    item?: boolean
}

const hiddenKey = /(?:authorization|cookie|apikey|accesskey|privatekey|licensekey|secret|secretkey|password|passwd|token|signature)$|^(?:auth|pwd|bearer|credentials?|claims|jwt|xauth|xkey)$/i
const sensitive = (path: string) => path.startsWith('$meta.') || path.split('.').some((k) => hiddenKey.test(k.replace(/[-_\s]/g, '')))
const truncate = (value: string) => value.length > 128 ? value.slice(0, 127) + '…' : value
const typeOf = (v: unknown) => v === undefined ? '' : Array.isArray(v) ? 'list' : v === null ? 'null' : typeof v
const validSegment = (key: string) => key && !/[.[\]{}]/.test(key)
function decoded(value: unknown): unknown {
    if (typeof value === 'string' && /^\s*[{[]/.test(value)) {
        try { return JSON.parse(value) } catch { /* incomplete or non-JSON test data */ }
    }
    return value
}

// Show the size of objects and arrays. Never serialize all their fields into a
// preview, since a different property could contain an unrelated credential.
function summarize(value: unknown): string | undefined {
    if (value === undefined) return
    if (Array.isArray(value)) return value.length + (value.length === 1 ? ' item' : ' items')
    if (isObject(value)) {
        const count = Object.keys(value).length
        return count + (count === 1 ? ' field' : ' fields')
    }
    if (typeof value === 'string') {
        if (/^\s*(?:\{(?!\{)|\[)/.test(value) || /(?:bearer|basic)\s+\S+|[\w.-]+:\/\/[^\s/]+@/i.test(value)) return
        return value ? truncate(value) : '""'
    }
    return String(value)
}

function unwrapped(text: string) {
    return text.trim().replace(/^\{\{\s*(\$[^{}]+?)\s*\}\}$/, '$1')
}

// Build samples once per open picker or focused expression. No templates are
// evaluated in the browser. Only paths within these explicit inputs are read.
export function referenceData(args: ReferenceArgs) {
    const refs = new Map<string, Reference>()
    const values = new Map<string, unknown>()
    const add = (path: string, group: string, value?: unknown, depth = 0, declaredType = '') => {
        if (refs.size >= 500 || depth > 5) return
        const type = typeOf(value) || declaredType
        value = decoded(value)
        if (!refs.has(path) || value !== undefined) {
            refs.set(path, { path, group, type, preview: sensitive(path) ? undefined : summarize(value) })
        }
        if (value === undefined) return
        if (Array.isArray(value)) {
            if (value.length) add(path + '[0]', group, value[0], depth + 1)
        } else if (isObject(value)) {
            for (const [key, item] of Object.entries(value).slice(0, 40)) {
                if (validSegment(key)) add(path + '.' + key, group, item, depth + 1)
            }
        }
    }
    function schema(path: string, group: string, shape: unknown, depth = 0) {
        if (!isObject(shape) || refs.size >= 500 || depth > 5) return
        const type = typeof shape.type === 'string' ? shape.type : ''
        add(path, group, undefined, depth, type === 'array' ? 'list' : type)
        if (isObject(shape.items)) schema(path + '[0]', group, shape.items, depth + 1)
        if (isObject(shape.properties)) {
            for (const [key, field] of Object.entries(shape.properties).slice(0, 40)) {
                if (validSegment(key)) schema(path + '.' + key, group, field, depth + 1)
            }
        }
    }
    const scope = owner(args.nodeId, args.edges)?.source ?? args.nodeId
    const ancestors = upstream(scope, args.edges)
    const previous = args.edges.filter((e) => e.target === scope && ancestors.has(e.source)).map((e) => e.source)
    const outputsById = new Map<string, JsonObject>()
    const nodes = new Map(args.nodes.map((node) => [node.id, node]))
    const variables = { ...workflowResources(args.nodes)?.variables, ...args.variables }
    let invalidOverrides = false
    try { Object.assign(variables, caseVariables(args.caseOverrides ?? '{}')) }
    catch { invalidOverrides = true }
    const runOrder = new Set<string>()
    for (const event of args.events) {
        if (event.type !== 'node.completed' || !ancestors.has(event.nodeId)) continue
        runOrder.add(event.nodeId)
        const output = stepOutput(event)
        if (!output) continue
        outputsById.set(event.nodeId, output)
        if (nodes.get(event.nodeId)?.data.nodeType === 'setFields') {
            for (const key of Object.keys(output)) {
                if (key !== '__proto__') variables[key] = output[key]
            }
        }
    }
    const prevId = [...runOrder].reverse().find((id) => previous.includes(id)) ?? (previous.length === 1 ? previous[0] : undefined)
    values.set('$input', args.input)
    if (!invalidOverrides) values.set('$var', variables)
    values.set('$run', { test: true })
    for (const id of ancestors) {
        const node = nodes.get(id)
        if (!node) continue
        const output = outputsById.get(id) ?? args.pins[id]
        values.set('$node.' + id, output)
        if (node.data.label && !node.data.label.includes('.')) {
            const path = '$label.' + node.data.label
            if (output) values.set(path, output)
        }
        if (id === prevId) values.set('$prev', output)
    }
    function resolve(path: string): unknown {
        if (sensitive(path)) return
        path = path.replace(/^\$prev\.data\./, '$prev.')
        const root = /^(?:\$(?:label|node)\.[^.[\]]+|\$\w+)(?=\.|\[|$)/.exec(path)?.[0]
        if (!root || !values.has(root) || root === '$var' && path === root) return
        return valueAt(values.get(root), path.slice(root.length).replace(/^\./, ''))
    }
    if (args.item) {
        const config = nodes.get(scope)?.data.config
        const source = config && 'source' in config && typeof config.source === 'string' ? config.source : ''
        const items = decoded(resolve(unwrapped(source)))
        if (Array.isArray(items) && items.length) {
            values.set('$item', items[0])
            values.set('$index', 0)
        }
        add('$item', 'First item', values.get('$item'))
        add('$index', 'Item index', values.get('$index'))
    }
    add('$input', 'Original input', args.input)
    if (nodes.get(scope)?.data.nodeType !== 'start') add('$prev', 'Previous step', values.get('$prev'))
    for (const [key, value] of Object.entries(variables)) add('$var.' + key, 'Variables', invalidOverrides ? undefined : value)
    for (const key of ['id', 'workflowId', 'startedAt', 'test']) add('$run.' + key, 'Run', key === 'test' ? true : undefined)
    for (const key of Object.keys(args.metadata)) if (key) add('$meta.' + key, 'Request metadata')
    for (const id of ancestors) {
        const node = nodes.get(id)
        if (!node) continue
        const { label, nodeType, config } = node.data
        const path = '$node.' + node.id
        add(path, label, values.get(path))
        const adjacent = previous.includes(id)
        const keys = nodeType === 'setFields' && 'fields' in config ? Object.keys(config.fields ?? {}) : outputs[nodeType] ?? []
        for (const key of keys) {
            add(path + '.' + key, label)
            if (adjacent) add('$prev.' + key, 'Previous step')
            if (nodeType === 'setFields') add('$var.' + key, label)
        }
        if (nodeType === 'agent') {
            const outputId = args.edges.find((e) => e.source === node.id && e.sourceHandle === 'ai:output')?.target
            const parser = outputId && nodes.get(outputId)?.data.config
            if (parser && 'schema' in parser) {
                schema(path + '.structured', label, parser.schema)
                if (adjacent) schema('$prev.structured', 'Previous step', parser.schema)
            }
        }
    }
    return { paths: [...refs.values()], resolve, invalidOverrides }
}

export function references(args: ReferenceArgs) {
    return referenceData(args).paths
}

export function mappingPreview(text: string, data: ReturnType<typeof referenceData>, pathOnly = false, json = false) {
    const template = pathOnly ? '{{' + unwrapped(text) + '}}' : text
    const matches = [...template.matchAll(/\{\{\s*(\$[^{}]+?)\s*\}\}/g)]
    if (!matches.length) return
    if (matches.length > 64) return { hint: 'Run a test to inspect this template.' }
    const samples: string[] = []
    for (const [, path] of matches) {
        if (sensitive(path)) return { hint: 'Private value. Hidden in previews.' }
        if (data.invalidOverrides && path.startsWith('$var.')) return { hint: 'Fix the selected case variables to preview this field.' }
        const value = data.resolve(path)
        if (value === undefined) return { hint: 'No sample for ' + truncate(path) + '. Run a test or check the path.' }
        const sample = summarize(decoded(value))
        if (sample === undefined) return { hint: 'Value hidden in previews.' }
        if (!json && matches.length === 1 && template.trim() === matches[0][0]) {
            return { value: sample, type: typeOf(value) }
        }
        samples.push(sample)
    }
    let i = 0
    return { value: truncate(json ? samples.join(' · ') : template.replace(/\{\{\s*\$[^{}]+?\s*\}\}/g, () => samples[i++])), type: json ? 'fields' : 'text' }
}
