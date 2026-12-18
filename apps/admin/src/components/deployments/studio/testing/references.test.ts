import { describe, expect, it } from 'vitest'
import { starters } from '../starters'
import { mappingPreview, referenceData, type ReferenceArgs } from '../utils/references'
import type { ExecutionEvent } from '@/stores/execution-store'

function sample(nodeId: string, output: unknown): ExecutionEvent {
    return { type: 'node.completed', nodeId, nodeType: '', nodeLabel: '', data: { output_json: JSON.stringify(output) } }
}

function options(id: string, nodeId = 'reply'): ReferenceArgs {
    const graph = starters().find((s) => s.id === id)!
    return {
        nodes: graph.nodes, edges: graph.edges, input: graph.cases[0].input, pins: graph.pins,
        variables: {}, events: [], metadata: {}, nodeId,
    }
}

describe('Mapping samples', () => {
    it('uses case, session and default precedence including falsy values, then the last executed write', () => {
        const opts = options('orders')
        const at = (key: string) => referenceData(opts).resolve('$var.' + key)
        expect(at('threshold')).toBe(100)
        opts.variables = { threshold: 7, assigned: 'session', nested: { num: 1 } }
        expect(at('threshold')).toBe(7)
        opts.caseOverrides = '{"threshold":0,"priority":false,"assigned":null,"note":"","status":"case"}'
        opts.events = [sample('total', { value: 130 }), sample('large', { status: 'Review' })]
        expect(at('threshold')).toBe(0)
        expect(at('priority')).toBe(false)
        expect(at('assigned')).toBeNull()
        expect(at('note')).toBe('')
        expect(at('nested.num')).toBe(1)
        expect(at('status')).toBe('Review')
        const data = referenceData(opts)
        expect(data.resolve('$label.Order total.value')).toBe(130)
        expect(data.resolve('$node.small.status')).toBeUndefined()
        expect(data.resolve('$prev.data.status')).toBe('Review')
        expect(mappingPreview('{{$prev.status}} · {{$node.total.value}}', data)).toEqual({ value: 'Review · 130', type: 'text' })
        expect(mappingPreview('$input.items[1].price', data, true)).toEqual({ value: '55', type: 'number' })
        expect(mappingPreview('{{$var.priority}}', data)).toEqual({ value: 'false', type: 'boolean' })
        expect(mappingPreview('{{$var.assigned}}', data)).toEqual({ value: 'null', type: 'null' })
        expect(mappingPreview('{{$var.missing}}', data)?.hint).toContain('No sample')
        opts.caseOverrides = '{'
        expect(mappingPreview('{{$var.threshold}}', referenceData(opts))?.hint).toContain('Fix')
    })

    it('keeps request metadata private and never re-evaluates substituted data', () => {
        const opts = options('orders')
        opts.variables = { nested: { apiKey: 'private', foo: '{{$var.threshold}}' }, password: 'hidden' }
        opts.metadata = { Authorization: 'private', Custom: 'private' }
        opts.input = '{"access_token":"private","profile":{"secret":"private"}}'
        const data = referenceData(opts)
        expect(JSON.stringify(data.paths)).not.toMatch(/private|hidden/)
        for (const path of ['$meta.Custom', '$meta.Authorization', '$var.nested.apiKey', '$input.access_token', '$input.profile.secret']) {
            expect(data.resolve(path)).toBeUndefined()
            expect(mappingPreview(path, data, true)?.hint).toContain('Private')
        }
        expect(mappingPreview('Literal {{$var.nested.foo}}', data)?.value).toBe('Literal {{$var.threshold}}')
        expect(data.resolve('$input.__proto__')).toBeUndefined()
    })

    it('shows the first mapped item and typed schema members, even before the agent runs', () => {
        const opts = options('inventory', 'shape')
        opts.item = true
        opts.events = [sample('low', { items: [{ sku: 'A1', count: 0 }] })]
        const data = referenceData(opts)
        expect(data.paths).toContainEqual(expect.objectContaining({ path: '$item.sku', preview: 'A1' }))
        expect(data.resolve('$index')).toBe(0)
        const agent = options('triage', 'ticket')
        agent.nodes.find((n) => n.id === 'classification')!.data.config = {
            schema: { type: 'object', properties: { matches: { type: 'array', items: { type: 'object', properties: { id: { type: 'integer' } } } } } },
        }
        expect(referenceData(agent).paths).toContainEqual(expect.objectContaining({ path: '$prev.structured.matches[0].id', type: 'integer' }))
        agent.events = [sample('triage', { structured: { matches: [{ id: 42 }] }, content: 'actual' })]
        expect(referenceData(agent).resolve('$node.triage.structured.matches[0].id')).toBe(42)
        expect(referenceData(agent).resolve('$prev.content')).toBe('actual')
    })
})
