import { beforeEach, describe, expect, it } from 'vitest'
import { useStudioStore } from '@/stores/studio-store'
import { starters } from '../starters'
import { nodeHint } from '../canvas/node-appearance'
import { projectCanvas } from '../canvas/resource-visibility'
import { MAX_AGENT_ATTACHMENTS, resourceSummary } from '../utils/agent-bindings'
import { arrangeGraph } from '../utils/arrange'
import { designFor, nodeSize, STACK_ROW } from '../utils/node-geometry'
import { getDefaultConfig } from '../node-registry'
import { testDefinitionChanged } from './trace-history'
import type { NodeDesign, StudioEdge, StudioNode, StudioNodeData } from '../types'

const state = useStudioStore.getState
const designs: NodeDesign[] = ['flow', 'cards', 'compact']

function checkPositions(nodes: StudioNode[], edges: StudioEdge[], design: NodeDesign) {
    const boxes = nodes.map((node) => ({ id: node.id, ...node.position, ...nodeSize(node, design, edges) }))
    for (const [i, a] of boxes.entries()) {
        for (const b of boxes.slice(i + 1)) {
            const separate = a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y
            expect(separate, design + ' overlaps ' + a.id + ' and ' + b.id).toBe(true)
        }
    }
}

describe('Studio layout', () => {
    beforeEach(() => {
        state().reset()
        const { nodes, edges, name } = starters().find((s) => s.id === 'triage')!
        state().setWorkflowData({ id: 'id', version: 1, enabled: false, nodes, edges, name })
    })

    it.each(designs)('keeps each starter clear of its own branches in %s', (design) => {
        for (const { nodes, edges } of starters()) {
            const positioned = arrangeGraph(nodes, edges, design)!
            checkPositions(positioned, edges, design)
            expect(arrangeGraph(positioned, edges, design)).toEqual(positioned)
        }
    })

    it.each(designs)('preserves manual positions when a tool is attached in %s', (design) => {
        state().arrange(design)
        const position = { x: -300, y: -215 }
        state().onNodesChange([{ type: 'position', id: 'history', position }])
        state().connectResource('triage', 'ai:fallback')
        state().connectResource('triage', 'ai:tool')
        const { nodes, edges, selectedNodeId } = state()
        checkPositions(nodes, edges, design)
        expect(nodes.find((n) => n.id === 'history')!.position).toEqual(position)
        state().removeNode(selectedNodeId!)
        expect(state().nodes.find((n) => n.id === 'history')!.position).toEqual(position)
        checkPositions(state().nodes, state().edges, design)
    })

    it('keeps the main path aligned, with a full row for each tool', () => {
        state().arrange('flow')
        const get = (id: string) => state().nodes.find((n) => n.id === id)!.position
        const y = get('classification').y
        expect(get('triage').y).toBe(get('start').y)
        expect(get('triage').y).toBe(get('ticket').y)
        state().connectResource('triage', 'ai:tool')
        const second = state().selectedNodeId!
        expect(get('classification').y).toBe(y + STACK_ROW)
        expect(get(second).y).toBe(get('search_issues').y + STACK_ROW)
        expect(get('triage_skill').y).toBe(get(second).y + STACK_ROW)
        state().removeNode(second)
        expect(get('classification').y).toBe(y)
    })

    it('uses Compact for new canvases and keeps explicitly saved designs and positions', () => {
        const { nodes, edges, name } = state()
        state().reset()
        expect(state().viewport.nodeDesign).toBe('compact')
        expect(arrangeGraph(nodes, edges)).toEqual(arrangeGraph(nodes, edges, 'compact'))
        for (const layout of [...designs, '', undefined]) {
            state().setWorkflowData({ id: 'id', version: 1, enabled: false, nodes, edges, name, viewport: { x: 12, y: 13, zoom: .85, nodeDesign: layout } })
            expect(designFor(state().viewport.nodeDesign)).toBe(layout || 'compact')
            expect(state().nodes).toBe(nodes)
            expect(state().past).toHaveLength(0)
        }
    })

    it('restores the layout and positions as one undoable change without invalidating tests', () => {
        const legacy = state()
        expect(designFor(legacy.viewport.nodeDesign)).toBe('compact')
        expect(designFor('unknown')).toBe('compact')
        expect(state().arrange('flow')).toBe(true)
        const stack = state()
        expect(stack.viewport.nodeDesign).toBe('flow')
        state().setViewport({ x: 17, y: 25, zoom: .4 })
        expect(state().viewport.nodeDesign).toBe('flow')
        expect(testDefinitionChanged(legacy, state())).toBe(false)
        state().undo()
        expect(state().nodes).toEqual(legacy.nodes)
        expect(state().viewport.nodeDesign).toBe(legacy.viewport.nodeDesign)
        state().redo()
        expect(state().nodes).toEqual(stack.nodes)
        expect(state().viewport.nodeDesign).toBe('flow')
    })

    it.each(designs)('separates neighboring agents and duplicate groups in %s', (design) => {
        state().arrange(design)
        state().connectResource('triage', 'ai:tool')
        state().connectResource('triage', 'ai:skill')
        state().duplicateNode('triage')
        const copy = state().selectedNodeId!
        const { nodes, edges } = state()
        const chain = edges.map((e) => e.source === 'triage' && e.target === 'ticket' ? { ...e, target: copy } : e)
        chain.push({ id: 'continue', source: copy, sourceHandle: 'out', target: 'ticket', targetHandle: 'in' })
        const arranged = arrangeGraph(nodes, chain, design)!
        checkPositions(arranged, chain, design)
    })

    it('keeps visibility and canvas preferences out of the graph, history and other workflows', () => {
        const before = state()
        state().selectNode('triage')
        state().setCanvas({ collapsedAgents: ['triage'], isMinimapPinned: true, isLocked: true, isSnapToGrid: false })
        expect(state().selectedNodeId).toBeNull()
        expect(state().isConfigPanelOpen).toBe(false)
        expect(state().nodes).toBe(before.nodes)
        expect(state().edges).toBe(before.edges)
        expect(state().past).toBe(before.past)
        expect(state().viewport).toBe(before.viewport)
        expect(testDefinitionChanged(before, state())).toBe(false)
        const { nodes, edges, name, version, enabled } = before
        state().setWorkflowData({ id: 'id', nodes, edges, name, version, enabled })
        expect(state().canvas.collapsedAgents).toEqual(['triage'])
        state().setWorkflowData({ id: 'other', nodes, edges, name, version, enabled })
        expect(state().canvas).toEqual(before.canvas)
    })

    it('collapses only owned cards, preserving all connections, data and saved positions', () => {
        state().duplicateNode('triage')
        const { nodes, edges, selectedNodeId } = state()
        const agent = selectedNodeId!
        const attached = edges.filter((e) => e.source === agent && e.targetHandle === 'binding')
        expect(attached.length).toBeGreaterThan(0)
        const view = projectCanvas(nodes, edges, 'start', new Set([agent]))
        expect(view.nodes.filter((n) => n.hidden).map((n) => n.id).sort()).toEqual(attached.map((e) => e.target).sort())
        expect(view.edges.filter((e) => e.hidden).map((e) => e.id)).toEqual(attached.map((e) => e.id))
        expect(view.nodes.filter((n) => n.selected).map((n) => n.id)).toEqual(['start'])
        expect(edges.some((e) => e.hidden)).toBe(false)
        expect(nodes.some((n) => n.hidden)).toBe(false)
        const expanded = projectCanvas(nodes, edges, null, new Set())
        expect(expanded.nodes.map((n) => n.position)).toEqual(nodes.map((n) => n.position))
        expect(expanded.edges).toBe(edges)
    })

    it('keeps the Compact route readable at full tool and skill capacity', () => {
        for (const port of ['ai:tool', 'ai:skill'] as const) {
            for (let i = 1; i < MAX_AGENT_ATTACHMENTS; i++) state().connectResource('triage', port)
            const previous = state()
            expect(previous.edges.filter((e) => e.sourceHandle === port)).toHaveLength(32)
            state().connectResource('triage', port)
            expect(state().selectedNodeId).toBe('triage')
            expect(state().nodes).toBe(previous.nodes)
            expect(state().edges).toBe(previous.edges)
        }
        checkPositions(state().nodes, state().edges, 'compact')
        const arranged = arrangeGraph(state().nodes, state().edges, 'compact')!
        const y = (id: string) => arranged.find((n) => n.id === id)!.position.y
        expect(y('reply') - y('start')).toBeLessThan(600)
        checkPositions(arranged, state().edges, 'compact')
        state().duplicateNode('triage')
        const copy = state().selectedNodeId!
        const chain = state().edges.map((e) => e.source === 'triage' && e.target === 'ticket' ? { ...e, target: copy } : e)
        chain.push({ id: 'continue', source: copy, sourceHandle: 'out', target: 'ticket', targetHandle: 'in' })
        checkPositions(arrangeGraph(state().nodes, chain, 'compact')!, chain, 'compact')
    })

    it('keeps partially configured resource hints readable', () => {
        const config = { model: {}, name: [], collection: null, mode: 'vector' } as unknown as StudioNodeData['config']
        expect(resourceSummary('agentModel', config)).toBe('Select model')
        expect(resourceSummary('agentSkill', config)).toBe('Select skill')
        expect(resourceSummary('agentTool', config)).toBe('Configure tool')
        expect(resourceSummary('agentMemory', config)).toBe('Select collection')
    })

    it('uses only the host and method as the network request hint', () => {
        for (const url of ['https://account:secret@host.test/action?key=secret', 'https://{{secret}}/', 'bad secret']) {
            const data = { nodeType: 'httpRequest', label: 'Get tickets', isConfigured: true,
                config: { ...getDefaultConfig('httpRequest'), url } } as StudioNodeData
            expect(nodeHint(data)).not.toContain('secret')
        }
    })
})
