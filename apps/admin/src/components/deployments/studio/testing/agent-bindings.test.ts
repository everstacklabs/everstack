import { designFor, nodeSize } from '../utils/node-geometry'
import { credentialKeys, requestIssues } from '../utils/request-auth'
import { beforeEach, describe, expect, it } from 'vitest'
import { useStudioStore } from '@/stores/studio-store'
import { starters } from '../starters'
import { isResource, owner, ports } from '../utils/agent-bindings'
import { validConnection, workflowGraph } from '../utils/draft'
import { fieldType, schemaFromExample, toolFromPalette, toolIssues } from '../utils/agent-tools'
import { readPreset } from '../utils/action-presets'
import { readSkillMarkdown, skillConsumers, validateSkills, writeSkillMarkdown } from '../utils/skills'
import { references } from '../utils/references'
import { testDefinitionChanged } from './trace-history'
import { inspectGraph } from './diagnostics'

const state = useStudioStore.getState
const action = '/everstack.evaluations.v1.DatasetService/ListDatasetItems'
const preset = { type: 'workspace' as const, action }

describe('Agent connector graph', () => {
    beforeEach(() => {
        state().reset()
        const { nodes, edges, name } = starters().find((item) => item.id === 'triage')!
        state().setWorkflowData({ id: 'workflow1', enabled: false, version: 1, nodes, edges, name })
    })

    it('enforces port type, cardinality, ownership and separation from the execution path', () => {
        const { edges, nodes } = state()
        const model = owner('chat_model', edges)!
        const others = edges.filter((e) => e !== model)
        expect(validConnection(model, others, nodes)).toBe(true)
        expect(validConnection({ ...model, sourceHandle: 'ai:tool' }, others, nodes)).toBe(false)
        expect(validConnection({ ...model, sourceHandle: 'ai:fallback' }, edges, nodes)).toBe(false)
        expect(validConnection({ ...model, source: 'start' }, others, nodes)).toBe(false)
        expect(validConnection({ ...model, targetHandle: 'in', sourceHandle: 'out' }, [], nodes)).toBe(false)
        expect(validConnection({ source: 'chat_model', target: 'reply' }, [], nodes)).toBe(false)
        expect(validConnection({ source: 'reply', target: 'start' }, edges, nodes)).toBe(false)
        state().connectResource('triage', 'ai:model')
        expect(state().nodes).toEqual(nodes)
        expect(state().selectedNodeId).toBe('chat_model')
        state().connectResource('triage', 'ai:fallback')
        const links = state().edges.filter((e) => e.source === 'triage' && e.targetHandle === 'binding')
        expect(new Set(links.map((e) => e.sourceHandle))).toEqual(new Set(ports.map((p) => p.id)))
        expect(validConnection({ ...links.at(-1)!, sourceHandle: 'ai:model' }, edges, state().nodes)).toBe(false)
    })

    it('translates each resource once and preserves all manual offsets across a drag and undo', () => {
        const before = state()
        const origin = before.nodes.find((n) => n.id === 'triage')!.position
        state().onNodesChange([{ type: 'position', id: 'triage', dragging: true, position: { x: origin.x + 121, y: origin.y - 66 } }])
        state().onNodesChange([{ type: 'position', id: 'triage', dragging: false, position: { x: origin.x + 121, y: origin.y - 66 } }])
        expect(testDefinitionChanged(before, state())).toBe(false)
        for (const { id, data, position } of before.nodes) {
            const moved = id === 'triage' || isResource(data.nodeType)
            expect(state().nodes.find((n) => n.id === id)!.position).toEqual(moved ? { x: position.x + 121, y: position.y - 66 } : position)
        }
        state().undo()
        expect(state().nodes.map((n) => n.position)).toEqual(before.nodes.map((n) => n.position))
    })

    it('arranges many tools and preserves an undoable graph without invalidating reports', () => {
        for (let i = 0; i < 6; i++) state().connectResource('triage', 'ai:tool', { kind: 'workspace', preset })
        state().duplicateNode('triage')
        const before = state()
        expect(state().arrange()).toBe(true)
        const after = state()
        expect(testDefinitionChanged(before, after)).toBe(false)
        const bounds = (n: typeof after.nodes[number]) => {
            const { width, height } = nodeSize(n, designFor(after.viewport.nodeDesign), after.edges)
            return { ...n.position, w: width, h: height }
        }
        for (const node of after.nodes) {
            const a = bounds(node)
            for (const other of after.nodes) {
                if (node === other) continue
                const b = bounds(other)
                expect(a.x + a.w <= b.x || b.x + b.w <= a.x || a.y + a.h <= b.y || b.y + b.h <= a.y).toBe(true)
            }
        }
        state().arrange()
        expect(state().past.length).toBe(after.past.length)
        state().undo()
        expect(state().nodes).toEqual(before.nodes)
        expect(testDefinitionChanged(before, state())).toBe(false)
    })

    it('realigns Stack rows as tools disconnect and reconnect without losing their settings', () => {
        state().arrange('flow')
        const at = (id: string) => state().nodes.find((n) => n.id === id)!.position
        const original = at('triage_skill')
        const first = at('search_issues')
        state().connectResource('triage', 'ai:tool', { kind: 'workspace', preset })
        const second = state().selectedNodeId!
        const shifted = at('triage_skill')
        expect(shifted.y).toBeGreaterThan(original.y)
        const edge = owner('search_issues', state().edges)!
        state().removeEdge(edge.id)
        expect(at(second)).toEqual(first)
        expect(at('triage_skill')).toEqual(original)
        expect(at('search_issues').y).toBeGreaterThan(at('classification').y)
        state().onConnect({ source: 'triage', sourceHandle: 'ai:tool', target: 'search_issues', targetHandle: 'binding' })
        expect(at('triage_skill')).toEqual(shifted)
        expect(at('search_issues').y).toBeGreaterThan(at(second).y)
        state().undo()
        expect(owner('search_issues', state().edges)).toBeUndefined()
        state().undo()
        expect(at('search_issues')).toEqual(first)
    })

    it('rejects nonexistent handles and reflows an automatic layout when an error port appears', () => {
        state().arrange('flow')
        const before = state()
        const link = { source: 'triage', target: 'ticket', targetHandle: 'in', sourceHandle: 'error' }
        expect(validConnection(link, before.edges, before.nodes)).toBe(false)
        expect(validConnection({ ...link, source: 'reply', sourceHandle: 'out' }, [], before.nodes)).toBe(false)
        expect(validConnection({ ...link, target: 'start', sourceHandle: 'out' }, [], before.nodes)).toBe(false)
        expect(validConnection({ source: 'start', target: 'triage' }, [], before.nodes)).toBe(true)
        const agent = before.nodes.find((n) => n.id === 'triage')!
        state().updateNodeConfig(agent.id, { ...agent.data.config, onError: 'branch' })
        const { nodes, edges } = state()
        expect(validConnection(link, edges, nodes)).toBe(true)
        const model = nodes.find((n) => n.id === 'chat_model')!
        const main = nodes.find((n) => n.id === 'ticket')!
        expect(model.position.x).toBe(main.position.x)
        expect(main.position.x).toBeGreaterThan(before.nodes.find((n) => n.id === 'ticket')!.position.x)
        state().undo()
        expect(state().nodes).toEqual(before.nodes)
    })

    it('leaves a cyclic graph intact when arranging', () => {
        const { nodes, edges } = state()
        useStudioStore.setState({ edges: [...edges, { id: 'loop', source: 'reply', target: 'start' }] })
        expect(state().arrange()).toBe(false)
        expect(state().nodes).toBe(nodes)
    })

    it('duplicates independent configuration and removes exactly one group', () => {
        const before = state()
        state().duplicateNode('triage')
        const copy = state().selectedNodeId!
        const newLinks = state().edges.filter((e) => e.source === copy)
        expect(newLinks).toHaveLength(5)
        for (const edge of newLinks) {
            const original = before.edges.find((e) => e.sourceHandle === edge.sourceHandle)!
            const config = before.nodes.find((n) => n.id === original.target)!.data.config
            const clone = state().nodes.find((n) => n.id === edge.target)!
            expect(clone.data.config).toEqual(config)
            expect(clone.data.config).not.toBe(config)
            expect(edge.target).not.toBe(original.target)
        }
        state().removeNode(copy)
        expect(state().edges).toEqual(before.edges)
        expect(state().nodes).toEqual(before.nodes)
        state().undo()
        expect(state().edges).toHaveLength(before.edges.length + 5)
        expect(workflowGraph(state().nodes, state().edges).edges).toContainEqual(expect.objectContaining({ source: copy, targetHandle: 'binding' }))
    })

    it('offers upstream data to a tool and structured agent output only to subsequent steps', () => {
        const { nodes, edges } = state()
        const paths = (nodeId: string) => references({
            nodeId, nodes, edges, events: [], pins: {}, input: '{"tickets":[{"id":5}]}',
            variables: { config: { queue: 'billing' } }, metadata: { Authorization: 'secret' },
        }).map((r) => r.path)
        expect(paths('search_issues')).toEqual(expect.arrayContaining(['$input.tickets[0].id', '$var.config.queue', '$meta.Authorization']))
        expect(paths('search_issues').some((p) => p.startsWith('$node.triage.'))).toBe(false)
        expect(paths('reply')).toContain('$node.triage.structured.queue')
        expect(paths('reply').some((p) => p.includes('secret'))).toBe(false)
    })

    it('assigns once, renames connected and legacy skills atomically and preserves custom labels', () => {
        const skill = { name: 'triage', description: 'Choose a queue', content: 'Send invoices to billing.' }
        const other = { ...skill, name: 'refund' }
        state().updateSkills([skill, other])
        const count = state().nodes.length
        state().connectResource('triage', 'ai:skill', { skill: skill.name })
        expect(state().nodes).toHaveLength(count)
        state().connectResource('triage', 'ai:skill', { skill: other.name })
        const assigned = state().selectedNodeId!
        expect(state().nodes).toHaveLength(count + 1)
        expect(skillConsumers('refund', state().nodes, state().edges).map((n) => n.id)).toEqual(['triage'])
        state().addNode('agent', { x: 0, y: 0 })
        const legacy = state().nodes.at(-1)!
        state().updateNodeConfig(legacy.id, { ...legacy.data.config, skillNames: ['refund'] })
        const before = state().nodes
        const get = (id: string) => state().nodes.find((n) => n.id === id)!.data
        state().updateSkills([skill, { ...other, name: 'rebate' }], { from: 'refund', to: 'rebate' })
        expect(get(assigned)).toMatchObject({ label: 'rebate', config: { name: 'rebate' } })
        expect(get(legacy.id).config).toMatchObject({ skillNames: ['rebate'] })
        expect(skillConsumers('refund', state().nodes, state().edges)).toHaveLength(0)
        state().undo()
        expect(state().nodes).toEqual(before)
        state().updateSkills([{ ...skill, name: 'route' }, other], { from: 'triage', to: 'route' })
        expect(get('triage_skill')).toMatchObject({ label: 'Support rules', config: { name: 'route' } })
    })

    it('allows pinned triage in isolation and identifies the missing gateway model when unpinned', () => {
        const { nodes, edges } = state()
        expect(inspectGraph(nodes, edges, '', { triage: { content: '{}' } }, false)).toEqual([])
        expect(inspectGraph(nodes, edges, '', {}, true)).toContainEqual(expect.objectContaining({ nodeId: 'chat_model', kind: 'graph' }))
        expect(inspectGraph(nodes, edges, 'start', {}, false)).toEqual([])
    })
})

describe('Connected agent configuration', () => {
    it('only accepts action identifiers on drop and avoids alias collisions', () => {
        const parsed = readPreset(JSON.stringify({ ...preset, arguments: { tenantId: 'other' }, allowExternalCalls: true }))
        expect(parsed).toEqual(preset)
        expect(readPreset(JSON.stringify({ ...preset, action: 'https://example.com/action' }))).toBeUndefined()
        const tool = toolFromPalette('workspace', parsed, ['list_dataset_items', 'list_dataset_items_2'])
        expect(tool).toMatchObject({ name: 'list_dataset_items_3', settings: { action } })
        expect(toolIssues(tool)).toEqual([])
        tool.settings.arguments = { limit: 3 }
        tool.inputs = [{ name: 'limit', type: 'integer', description: '', required: true }]
        expect(toolIssues(tool).join(' ')).toMatch(/fixed value/)
        expect(['int32', 'bool', 'double', 'string[]', 'message'].map(fieldType)).toEqual(['integer', 'boolean', 'number', 'array', 'object'])
    })

    it('prevents model fields from overwriting fixed query, header and pagination settings', () => {
        const tool = toolFromPalette('httpRequest', undefined, [])
        tool.settings.url = 'https://example.com/search?account=fixed'
        tool.settings.authentication = { type: 'header', header: 'X-Service', metadataKey: 'partner' }
        tool.settings.pagination = { mode: 'page', parameter: 'page' }
        tool.inputs = ['page', 'account'].map((name) => ({ name, required: true, type: 'string', description: '' }))
        expect(toolIssues(tool).filter((s) => s.includes('already set'))).toHaveLength(2)
        expect(requestIssues(tool.settings)).toEqual([])
        expect(requestIssues({ ...tool.settings, url: 'https://{{$input.host}}/search' })[0]).toMatch(/fixed/)
        expect(requestIssues({ ...tool.settings, headers: { 'x-service': 'value' } })[0]).toMatch(/duplicate/)
        expect(requestIssues({ ...tool.settings, url: 'http://example.com' })[0]).toMatch(/HTTPS/)
        const graph = starters().find((s) => s.id === 'triage')!
        graph.nodes.find((n) => n.id === 'search_issues')!.data.config = tool
        expect(credentialKeys(graph.nodes)).toEqual(['partner'])
    })

    it('generates required field and array schemas from a sample', () => {
        expect(schemaFromExample({ result: [{ ok: false, score: 0 }], empty: [] })).toEqual({
            type: 'object', required: ['result', 'empty'], additionalProperties: false,
            properties: {
                result: { type: 'array', items: { type: 'object', required: ['ok', 'score'], additionalProperties: false,
                    properties: { ok: { type: 'boolean' }, score: { type: 'number' } } } },
                empty: { type: 'array', items: {} },
            },
        })
    })

    it('imports Markdown front matter and enforces skill identity and UTF-8 limits', () => {
        const skill = readSkillMarkdown('\uFEFF---\r\nname: route\r\ndescription: "Routing: payments"\r\n---\r\nRead the order.')
        expect(skill).toEqual({ name: 'route', description: 'Routing: payments', content: 'Read the order.' })
        const exported = writeSkillMarkdown({ ...skill, description: 'Billing: "route"\\orders\n---', source: 'private' })
        expect(exported).not.toContain('private')
        expect(readSkillMarkdown(exported)).toEqual({ ...skill, description: 'Billing: "route"\\orders\n---' })
        expect(validateSkills([skill])).toBeUndefined()
        expect(validateSkills([skill, skill])).toMatch(/already exists/)
        expect(validateSkills([{ ...skill, content: '💡'.repeat(8193) }])).toMatch(/32 KiB/)
        expect(() => readSkillMarkdown('---\n- one\n---\nBody')).toThrow()
    })
})
