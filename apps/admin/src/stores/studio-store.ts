import { publicationState, type WorkflowSnapshot } from '@/components/deployments/studio/utils/publication'
import { availablePosition, DEFAULT_NODE_DESIGN, designFor, nodeExtent, nodeSize, STACK_GAP } from '@/components/deployments/studio/utils/node-geometry'
import { arrangeGraph, placeResources } from '@/components/deployments/studio/utils/arrange'
import { toolFromPalette, type AgentTool } from '@/components/deployments/studio/utils/agent-tools'
import { initialNodeData, type ActionPreset } from '@/components/deployments/studio/utils/action-presets'
import { agentPort, isResource, MAX_AGENT_ATTACHMENTS, newResource, type PortId } from '@/components/deployments/studio/utils/agent-bindings'
import { agentUsesSkill, renameSkillReferences } from '@/components/deployments/studio/utils/skills'
import type { AgentConfig, NodeDesign, StudioViewport, ToolKind, StartConfig, WorkflowSkill } from '@/components/deployments/studio/types'
import { validConnection, workflowStart } from '@/components/deployments/studio/utils/draft'
import type { JsonObject } from '@everstack/client'
import { create } from 'zustand'
import { devtools } from 'zustand/middleware'
import {
  applyNodeChanges,
  applyEdgeChanges,
  addEdge,
  type NodeChange,
  type EdgeChange,
  type Connection,
} from '@xyflow/react'
import type { StudioNode, StudioEdge, StudioNodeType, StudioNodeData, NodeConfig } from '@/components/deployments/studio/types'
import { getNodeHandles, NODE_REGISTRY, pruneEdgesForNodeHandles } from '@/components/deployments/studio/node-registry'

interface HistorySnapshot {
  metadata?: { name: string; description: string }
  nodeDesign?: string
  nodes: StudioNode[]
  edges: StudioEdge[]
}

function snapshot({ nodes, edges, name, description, viewport, enabled, version }: WorkflowSnapshot): WorkflowSnapshot {
  return { nodes, edges, name, description, viewport, enabled, version }
}

function beginDraft(state: StudioState) {
  return state.enabled && !state.publishedSnapshot ? { publishedSnapshot: snapshot(state), enabled: false } : {}
}

function historyEntry(state: StudioState, includeMetadata = false): HistorySnapshot {
  return {
    nodeDesign: state.viewport.nodeDesign,
    nodes: JSON.parse(JSON.stringify(state.nodes)),
    edges: JSON.parse(JSON.stringify(state.edges)),
    ...(includeMetadata && { metadata: { name: state.name, description: state.description } }),
  }
}

function applyHistory(state: StudioState, entry: HistorySnapshot) {
  const published = state.publishedSnapshot ?? (state.enabled ? snapshot(state) : null)
  const restored = {
    ...entry.metadata,
    viewport: { ...state.viewport, nodeDesign: entry.nodeDesign },
    nodes: entry.nodes,
    edges: entry.edges,
  }
  return {
    ...restored,
    ...(published && publicationState({ ...state, ...restored }, published)),
  }
}

interface HandlePickerState {
  nodeId: string
  handleId: string
  screenPosition: { x: number; y: number }
}

interface CanvasOptions {
  collapsedAgents: string[]
  isLocked: boolean
  isSnapToGrid: boolean
  isMinimapPinned: boolean
}

function defaultCanvasOptions(): CanvasOptions {
  return { collapsedAgents: [], isLocked: false, isSnapToGrid: true, isMinimapPinned: false }
}

interface StudioState {
  // Workflow data
  workflowId: string | null
  starterId: string | null
  tenantId: string
  name: string
  description: string
  nodes: StudioNode[]
  edges: StudioEdge[]
  viewport: StudioViewport
  enabled: boolean
  version: number

  // UI state. Canvas preferences never enter undo, autosave or tests.
  canvas: CanvasOptions
  setCanvas: (options: Partial<CanvasOptions>) => void
  selectedNodeId: string | null
  hoveredEdgeId: string | null
  pendingEdgeInsertId: string | null
  isConfigPanelOpen: boolean
  isPaletteCollapsed: boolean
  isVariablesPanelOpen: boolean
  handlePickerState: HandlePickerState | null

  // Variables
  sessionVariables: JsonObject
  resourceTab: 'variables' | 'skills'
  openResources: (tab: 'variables' | 'skills') => void
  updateSessionVariables: (values: JsonObject) => void

  // Published snapshot (for auto-draft)
  publishedSnapshot: WorkflowSnapshot | null

  // History
  past: HistorySnapshot[]
  future: HistorySnapshot[]

  // Actions
  setWorkflowData: (data: {
    id: string
    tenantId?: string
    name: string
    description?: string
    nodes: StudioNode[]
    edges: StudioEdge[]
    viewport?: StudioViewport
    enabled: boolean
    version: number
    publishedSnapshot?: WorkflowSnapshot | null
  }) => void
  restoreVersion: (version: WorkflowSnapshot) => void
  addNode: (type: StudioNodeType, position: { x: number; y: number }, preset?: ActionPreset) => void
  connectResource: (id: string, port: PortId, initial?: { kind: ToolKind; preset?: ActionPreset } | { skill: string }) => void
  removeNode: (id: string) => void
  duplicateNode: (id: string) => void
  arrange: (design?: NodeDesign) => boolean
  updateSkills: (skills: WorkflowSkill[], rename?: { from: string; to: string }) => void
  updateNodeConfig: (id: string, config: NodeConfig) => void
  updateNodeLabel: (id: string, label: string) => void
  selectNode: (id: string | null) => void
  setHoveredEdgeId: (id: string | null) => void
  setPendingEdgeInsert: (edgeId: string | null) => void
  onNodesChange: (changes: NodeChange<StudioNode>[]) => void
  onEdgesChange: (changes: EdgeChange<StudioEdge>[]) => void
  onConnect: (connection: Connection) => void
  setName: (name: string) => void
  setDescription: (description: string) => void
  setViewport: (viewport: StudioViewport) => void
  togglePalette: () => void
  removeEdge: (edgeId: string) => void
  insertNodeOnEdge: (edgeId: string, nodeType: StudioNodeType, preset?: ActionPreset) => void
  openHandlePicker: (nodeId: string, handleId: string, screenPosition: { x: number; y: number }) => void
  closeHandlePicker: () => void
  addNodeFromHandle: (nodeType: StudioNodeType, preset?: ActionPreset) => void
  undo: () => void
  redo: () => void
  pushHistory: (includeMetadata?: boolean) => void
  clearSessionVariables: () => void
  setVariablesPanelOpen: (open: boolean) => void
  cancelDraftChanges: () => void
  clearPublishedSnapshot: () => void
  reset: () => void
}

let isDragging = false
let nodeIdCounter = 0
function generateNodeId(): string {
  nodeIdCounter += 1
  return `node_${Date.now()}_${nodeIdCounter}`
}

function generateEdgeId(): string {
  return `edge_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`
}

export const useStudioStore = create<StudioState>()(
  devtools(
    (set, get) => ({
      // Initial state
      canvas: defaultCanvasOptions(),
      setCanvas: (options) => set((state) => ({
        canvas: { ...state.canvas, ...options },
        ...(options.isLocked && {
          selectedNodeId: null, isConfigPanelOpen: false, pendingEdgeInsertId: null, handlePickerState: null, hoveredEdgeId: null,
        }),
      })),
      workflowId: null,
      starterId: null,
      tenantId: '',
      name: 'Untitled Workflow',
      description: '',
      nodes: [],
      edges: [],
      viewport: { x: 0, y: 0, zoom: 1, nodeDesign: DEFAULT_NODE_DESIGN },
      enabled: false,
      version: 1,
      selectedNodeId: null,
      hoveredEdgeId: null,
      pendingEdgeInsertId: null,
      isConfigPanelOpen: false,
      isPaletteCollapsed: false,
      isVariablesPanelOpen: false,
      handlePickerState: null,
      publishedSnapshot: null,
      sessionVariables: {},
      resourceTab: 'variables',
      past: [],
      future: [],

      setWorkflowData: (data) =>
        set((prev) => ({
          ...(data.id !== prev.workflowId || (data.tenantId && prev.tenantId !== data.tenantId) ? {
            canvas: defaultCanvasOptions(),
            sessionVariables: {},
            starterId: null,
            selectedNodeId: null,
            isConfigPanelOpen: false,
            isVariablesPanelOpen: false,
            pendingEdgeInsertId: null,
            handlePickerState: null,
          } : {}),
          workflowId: data.id,
          tenantId: data.tenantId ?? prev.tenantId,
          name: data.name,
          description: data.description ?? '',
          nodes: data.nodes,
          edges: data.edges,
          viewport: data.viewport ?? { x: 0, y: 0, zoom: 1 },
          enabled: data.enabled,
          version: data.version,
          publishedSnapshot: data.publishedSnapshot ?? null,
          past: [],
          future: [],
        })),

      restoreVersion: (version) => {
        const state = get()
        const published = state.publishedSnapshot ?? (state.enabled ? snapshot(state) : null)
        const { nodes, edges, name, description, viewport } = version
        state.pushHistory(true)
        set({
          nodes, edges, name, description, viewport, future: [],
          selectedNodeId: null, isConfigPanelOpen: false, pendingEdgeInsertId: null, handlePickerState: null,
          ...(published && publicationState(version, published)),
        })
      },

      addNode: (type, position, preset) => {
        const state = get()
        const meta = NODE_REGISTRY[type]

        // Check maxInstances
        if (isResource(type)) return
        if (meta.maxInstances) {
          const count = state.nodes.filter(
            (n) => (n.data as StudioNodeData).nodeType === type
          ).length
          if (count >= meta.maxInstances) return
        }

        const design = designFor(state.viewport.nodeDesign)
        position = availablePosition(state.nodes, design, type, position, 0, design === 'flow' ? 166 : 150, state.edges)
        const id = generateNodeId()
        const newNode: StudioNode = {
          id,
          type: 'studioNode',
          position,
          data: initialNodeData(type, preset),
        }

        state.pushHistory()
        set({
          nodes: [...state.nodes, newNode],
          future: [],
          selectedNodeId: id,
          isConfigPanelOpen: true,
        })
      },

      connectResource: (id, portId, initial) => {
        const state = get()
        const port = agentPort(portId)
        const agent = state.nodes.find((n) => n.id === id && n.data.nodeType === 'agent')
        if (!agent || !port) return
        if (portId === 'ai:skill' && initial && 'skill' in initial && agentUsesSkill(agent, initial.skill, state.nodes, state.edges)) return
        const existing = state.edges.filter((e) => e.source === id && e.sourceHandle === portId)
        if (existing.length && (!port.many || existing.length >= MAX_AGENT_ATTACHMENTS)) {
          state.selectNode(port.many ? id : existing[0].target)
          return
        }
        const child = newResource(agent, port, generateNodeId(), state.edges)
        if (portId === 'ai:tool' && initial && 'kind' in initial) {
          const aliases = state.nodes.filter((node) => existing.some((e) => e.target === node.id))
            .map((n) => (n.data.config as AgentTool).name)
          const tool = toolFromPalette(initial.kind, initial.preset, aliases)
          child.data.config = tool
          if (tool.description) child.data.label = tool.description
        } else if (portId === 'ai:skill' && initial && 'skill' in initial) {
          child.data.config = { name: initial.skill }
          child.data.label = initial.skill
        }
        const edge: StudioEdge = { id: generateEdgeId(), type: 'studioEdge', source: id, target: child.id, sourceHandle: portId, targetHandle: 'binding' }
        state.pushHistory()
        const config = agent.data.config as AgentConfig
        const nodes = portId === 'ai:model' && !config.agentId && !config.useInline
          ? state.nodes.map((n) => n !== agent ? n : { ...n, data: { ...n.data, config: { ...config, useInline: true } } })
          : state.nodes
        const edges = [...state.edges, edge]
        set({
          nodes: placeResources(agent, [...nodes, child], state.edges, edges, designFor(state.viewport.nodeDesign)),
          edges, future: [], selectedNodeId: child.id, isConfigPanelOpen: true, pendingEdgeInsertId: null,
        })
      },

      removeNode: (id) => {
        const state = get()
        if (!state.nodes.some((n) => n.id === id)) return
        const removed = new Set([id, ...state.edges.filter((e) => e.source === id && agentPort(e.sourceHandle)).map((e) => e.target)])
        const close = !!state.selectedNodeId && removed.has(state.selectedNodeId)
        state.pushHistory()
        const nodes = state.nodes.filter((n) => !removed.has(n.id))
        const edges = state.edges.filter((e) => !removed.has(e.source) && !removed.has(e.target))
        const ownerId = state.edges.find((e) => e.target === id && agentPort(e.sourceHandle))?.source
        const agent = nodes.find((n) => n.id === ownerId)
        set({
          nodes: agent ? placeResources(agent, nodes, state.edges, edges, designFor(state.viewport.nodeDesign)) : nodes,
          edges,
          selectedNodeId: close ? null : state.selectedNodeId,
          isConfigPanelOpen: close ? false : state.isConfigPanelOpen,
          future: [],
        })
      },

      arrange: (design) => {
        const state = get()
        const current = designFor(state.viewport.nodeDesign)
        const nodes = arrangeGraph(state.nodes, state.edges, design ?? current)
        if (!nodes) return false
        if (design && design !== current || nodes.some((node, i) => node !== state.nodes[i])) {
          state.pushHistory()
          set({ nodes, future: [], ...(design && { viewport: { ...state.viewport, nodeDesign: design } }) })
        }
        return true
      },

      duplicateNode: (id) => {
        const state = get()
        const sourceNode = state.nodes.find((n) => n.id === id)
        if (!sourceNode) return

        const sourceData = sourceNode.data as StudioNodeData
        if (isResource(sourceData.nodeType)) return
        const max = NODE_REGISTRY[sourceData.nodeType].maxInstances
        if (max && state.nodes.filter((n) => n.data.nodeType === sourceData.nodeType).length >= max) return
        const newId = generateNodeId()
        const attachments = state.edges.filter((e) => e.source === id && agentPort(e.sourceHandle))
        const group = [sourceNode, ...state.nodes.filter((n) => attachments.some((e) => e.target === n.id))]
        const design = designFor(state.viewport.nodeDesign)
        const right = Math.max(...state.nodes.map((n) => n.position.x + nodeSize(n, design, state.edges).width))
        const bottom = Math.max(...state.nodes.map((n) => n.position.y + nodeSize(n, design, state.edges).height))
        const dx = design === 'flow' ? 0 : right + 48 - Math.min(...group.map((n) => n.position.x))
        const dy = design === 'flow' ? bottom + 48 - Math.min(...group.map((n) => n.position.y)) : 0
        const children: StudioNode[] = []
        const edges: StudioEdge[] = []
        for (const link of attachments) {
          const target = state.nodes.find((n) => n.id === link.target)
          if (!target) continue
          const copy = { ...structuredClone(target), id: generateNodeId(), position: { x: target.position.x + dx, y: target.position.y + dy } }
          children.push(copy)
          edges.push({ ...link, id: generateEdgeId(), source: newId, target: copy.id })
        }
        const newNode: StudioNode = {
          id: newId,
          type: 'studioNode',
          position: {
            x: sourceNode.position.x + dx,
            y: sourceNode.position.y + dy,
          },
          data: {
            ...JSON.parse(JSON.stringify(sourceData)),
            label: `${sourceData.label} (copy)`,
          },
        }

        state.pushHistory()
        set({
          nodes: [...state.nodes, newNode, ...children],
          edges: [...state.edges, ...edges],
          future: [],
          selectedNodeId: newId,
          isConfigPanelOpen: true,
        })
      },

      updateSkills: (skills, rename) => {
        const state = get()
        const start = workflowStart(state.nodes)
        if (!start) return
        state.pushHistory()
        const nodes = state.nodes.map((n) => {
          if (n === start) {
            const config = { ...(start.data.config as StartConfig), skills }
            return { ...n, data: { ...n.data, config, isConfigured: true } }
          }
          return rename ? renameSkillReferences(n, rename.from, rename.to) : n
        })
        set({ nodes, future: [] })
      },

      updateNodeConfig: (id, config) => {
        const state = get()
        const node = state.nodes.find((n) => n.id === id)
        if (!node) return
        state.pushHistory()
        const updated = { ...node, data: { ...node.data, config, isConfigured: true } }
        let nodes = state.nodes.map((n) => n === node ? updated : n)
        const edges = pruneEdgesForNodeHandles(state.edges, id, node.data.nodeType, config)
        // Branch ports resize the step. Preserve custom positions, and keep
        // an automatically arranged canvas aligned when the step grows.
        const design = designFor(state.viewport.nodeDesign)
        const before = nodeSize(node, design, state.edges)
        const after = nodeSize(updated, design, edges)
        if (before.width !== after.width || before.height !== after.height) {
          const automatic = arrangeGraph(state.nodes, state.edges, design)
          if (automatic?.every((n, i) => n === state.nodes[i])) {
            nodes = arrangeGraph(nodes, edges, design) ?? nodes
          } else if (node.data.nodeType === 'agent') {
            nodes = placeResources(updated, nodes, state.edges, edges, design, node)
          }
        }
        set({ nodes, edges, future: [] })
      },

      updateNodeLabel: (id, label) => {
        const state = get()
        state.pushHistory()
        set({
          nodes: state.nodes.map((n) =>
            n.id === id ? { ...n, data: { ...n.data, label } } : n
          ),
          future: [],
        })
      },

      selectNode: (id) =>
        set({
          selectedNodeId: id,
          isConfigPanelOpen: id !== null,
        }),

      setHoveredEdgeId: (id) => set({ hoveredEdgeId: id }),

      setPendingEdgeInsert: (edgeId) =>
        set({
          pendingEdgeInsertId: edgeId,
          isPaletteCollapsed: edgeId !== null ? false : get().isPaletteCollapsed,
        }),

      onNodesChange: (changes) => {
        // Selection is managed via onNodeClick/onPaneClick/selectNode,
        // so we only apply non-select changes here to avoid race conditions
        const state = get()
        const nonSelectChanges: NodeChange<StudioNode>[] = changes.filter((c) => c.type !== 'select')
        // Move owned resources with the agent without losing manual offsets.
        for (const change of changes) {
          if (change.type !== 'position' || !change.position) continue
          const agent = state.nodes.find((n) => n.id === change.id && n.data.nodeType === 'agent')
          if (!agent) continue
          for (const edge of state.edges) {
            if (edge.source !== agent.id || !agentPort(edge.sourceHandle)) continue
            if (changes.some((c) => c.type === 'position' && c.id === edge.target)) continue
            const child = state.nodes.find((n) => n.id === edge.target)
            if (child) nonSelectChanges.push({ type: 'position', id: child.id, position: {
              x: child.position.x + change.position.x - agent.position.x,
              y: child.position.y + change.position.y - agent.position.y,
            } })
          }
        }
        if (nonSelectChanges.length === 0) return

        // Push history once at the start of a drag so the pre-drag
        // position can be restored with undo.
        const hasDragStart = nonSelectChanges.some(
          (c) => c.type === 'position' && c.dragging === true
        )
        const hasDragEnd = nonSelectChanges.some(
          (c) => c.type === 'position' && c.dragging === false
        )

        if (hasDragStart && !isDragging) {
          isDragging = true
          get().pushHistory()
        }
        if (hasDragEnd) {
          isDragging = false
        }

        set({
          nodes: applyNodeChanges(nonSelectChanges, get().nodes),
          ...(hasDragEnd ? { future: [] } : {}),
        })
      },

      onEdgesChange: (changes) => {
        set({ edges: applyEdgeChanges(changes, get().edges) })
      },

      onConnect: (connection) => {
        const state = get()
        if (!validConnection(connection, state.edges, state.nodes)) return
        state.pushHistory()
        const newEdge: StudioEdge = {
          ...connection,
          id: generateEdgeId(),
          source: connection.source,
          target: connection.target,
          type: 'studioEdge',
        }
        const edges = addEdge(newEdge, state.edges)
        const agent = agentPort(newEdge.sourceHandle) && state.nodes.find((n) => n.id === newEdge.source)
        const nodes = agent ? placeResources(agent, state.nodes, state.edges, edges, designFor(state.viewport.nodeDesign)) : state.nodes
        set({ nodes, edges, future: [] })
      },

      setName: (name) => set((state) => state.name === name ? state : { ...beginDraft(state), name }),
      setDescription: (description) => set((state) => state.description === description ? state : { ...beginDraft(state), description }),
      setViewport: (viewport) => set((s) => ({ viewport: { ...s.viewport, ...viewport } })),
      togglePalette: () => set((s) => ({ isPaletteCollapsed: !s.isPaletteCollapsed })),

      removeEdge: (edgeId) => {
        const state = get()
        const edge = state.edges.find((e) => e.id === edgeId)
        if (!edge) return
        state.pushHistory()
        const edges = state.edges.filter((e) => e !== edge)
        const agent = agentPort(edge.sourceHandle) && state.nodes.find((n) => n.id === edge.source)
        const nodes = agent ? placeResources(agent, state.nodes, state.edges, edges, designFor(state.viewport.nodeDesign)) : state.nodes
        set({ nodes, edges, future: [] })
      },

      insertNodeOnEdge: (edgeId, nodeType, preset) => {
        const state = get()
        const edge = state.edges.find((e) => e.id === edgeId)
        if (!edge || agentPort(edge.sourceHandle)) return

        const meta = NODE_REGISTRY[nodeType]
        if (!meta.handles.some((h) => h.type === 'source') || !meta.handles.some((h) => h.type === 'target')) return

        // Check maxInstances
        if (meta.maxInstances) {
          const count = state.nodes.filter(
            (n) => (n.data as StudioNodeData).nodeType === nodeType
          ).length
          if (count >= meta.maxInstances) return
        }

        const sourceNode = state.nodes.find((n) => n.id === edge.source)
        const targetNode = state.nodes.find((n) => n.id === edge.target)
        if (!sourceNode || !targetNode) return

        const design = designFor(state.viewport.nodeDesign)
        const flow = design === 'flow'
        const extent = nodeExtent(nodeType, getNodeHandles(nodeType).filter((h) => h.type === 'source').length, design)
        const target = nodeSize(targetNode, design, state.edges)
        // Keep the center of the old edge aligned after inserting a wider node.
        const newNodeX = targetNode.position.x + (flow ? 0 : (target.width - extent.width) / 2)
        const newNodeY = targetNode.position.y + (flow ? (target.mainHeight - extent.mainHeight) / 2 : 0)

        // Find all downstream descendants of target (BFS) to shift them together
        const downstreamIds = new Set<string>()
        const queue = [edge.target]
        while (queue.length > 0) {
          const current = queue.shift()!
          if (downstreamIds.has(current)) continue
          downstreamIds.add(current)
          for (const e of state.edges) {
            if (e.source === current && !downstreamIds.has(e.target)) {
              queue.push(e.target)
            }
          }
        }

        // Keep the target, its descendants and their bindings together.
        const updatedNodes = state.nodes.map((n) =>
          downstreamIds.has(n.id)
            ? { ...n, position: { x: n.position.x + (flow ? extent.width + STACK_GAP : 0), y: n.position.y + (flow ? 0 : extent.height + 58) } }
            : n
        )

        const newNodeId = generateNodeId()
        const newNode: StudioNode = {
          id: newNodeId,
          type: 'studioNode',
          position: { x: newNodeX, y: newNodeY },
          data: initialNodeData(nodeType, preset),
        }

        // Look up actual handle IDs from the new node's registry entry
        const newNodeTargetHandle = meta.handles.find((h) => h.type === 'target')?.id
        const newNodeSourceHandle = meta.handles.find((h) => h.type === 'source')?.id

        // Create two new edges: source→new and new→target
        const edgeToNew: StudioEdge = {
          id: generateEdgeId(),
          source: edge.source,
          target: newNodeId,
          sourceHandle: edge.sourceHandle ?? undefined,
          targetHandle: newNodeTargetHandle,
          type: 'studioEdge',
        }
        const edgeFromNew: StudioEdge = {
          id: generateEdgeId(),
          source: newNodeId,
          target: edge.target,
          sourceHandle: newNodeSourceHandle,
          targetHandle: edge.targetHandle ?? undefined,
          type: 'studioEdge',
        }

        state.pushHistory()
        set({
          nodes: [...updatedNodes, newNode],
          edges: [
            ...state.edges.filter((e) => e.id !== edgeId),
            edgeToNew,
            edgeFromNew,
          ],
          future: [],
          selectedNodeId: newNodeId,
          isConfigPanelOpen: true,
          pendingEdgeInsertId: null,
        })
      },

      openHandlePicker: (nodeId, handleId, screenPosition) =>
        set({ handlePickerState: { nodeId, handleId, screenPosition } }),

      closeHandlePicker: () => set({ handlePickerState: null }),

      addNodeFromHandle: (nodeType, preset) => {
        const state = get()
        const picker = state.handlePickerState
        if (!picker) return

        const meta = NODE_REGISTRY[nodeType]

        // Check maxInstances
        if (meta.maxInstances) {
          const count = state.nodes.filter(
            (n) => (n.data as StudioNodeData).nodeType === nodeType
          ).length
          if (count >= meta.maxInstances) return
        }

        // Check if the handle already has a connection
        const existingEdge = state.edges.find(
          (e) => e.source === picker.nodeId && (e.sourceHandle || 'out') === picker.handleId
        )

        if (existingEdge) {
          // Delegate to insertNodeOnEdge logic
          state.closeHandlePicker()
          state.insertNodeOnEdge(existingEdge.id, nodeType, preset)
          return
        }

        const sourceNode = state.nodes.find((n) => n.id === picker.nodeId)
        if (!sourceNode || agentPort(picker.handleId) || !meta.handles.some((h) => h.type === 'target')) return
        const design = designFor(state.viewport.nodeDesign)
        const flow = design === 'flow'
        const from = nodeSize(sourceNode, design, state.edges)
        const to = nodeExtent(nodeType, meta.handles.filter((h) => h.type === 'source').length, design)
        const position = availablePosition(state.nodes, design, nodeType, {
          x: sourceNode.position.x + (flow ? from.width + STACK_GAP : (from.width - to.width) / 2),
          y: sourceNode.position.y + (flow ? (from.mainHeight - to.mainHeight) / 2 : from.height + 58),
        }, flow ? 0 : to.width + 48, flow ? to.height + 40 : 0, state.edges)

        const newNodeId = generateNodeId()
        const newNode: StudioNode = {
          id: newNodeId,
          type: 'studioNode',
          position,
          data: initialNodeData(nodeType, preset),
        }

        const newNodeTargetHandle = meta.handles.find((h) => h.type === 'target')?.id

        const newEdge: StudioEdge = {
          id: generateEdgeId(),
          source: picker.nodeId,
          target: newNodeId,
          sourceHandle: picker.handleId,
          targetHandle: newNodeTargetHandle,
          type: 'studioEdge',
        }

        state.pushHistory()
        set({
          nodes: [...state.nodes, newNode],
          edges: [...state.edges, newEdge],
          future: [],
          selectedNodeId: newNodeId,
          isConfigPanelOpen: true,
          handlePickerState: null,
        })
      },

      pushHistory: (includeMetadata) => {
        const state = get()
        const past = [...state.past.slice(-49), historyEntry(state, includeMetadata)]
        set({ ...beginDraft(state), past })
      },

      undo: () => {
        const state = get()
        const prev = state.past.at(-1)
        if (!prev) return
        set({
          ...applyHistory(state, prev),
          past: state.past.slice(0, -1),
          future: [historyEntry(state, !!prev.metadata), ...state.future],
        })
      },

      redo: () => {
        const state = get()
        const next = state.future[0]
        if (!next) return
        set({
          ...applyHistory(state, next),
          future: state.future.slice(1),
          past: [...state.past, historyEntry(state, !!next.metadata)],
        })
      },

      openResources: (resourceTab) => set({ resourceTab, isVariablesPanelOpen: true }),
      updateSessionVariables: (sessionVariables) => set({ sessionVariables }),
      clearSessionVariables: () => set({ sessionVariables: {} }),

      setVariablesPanelOpen: (open) => set({ isVariablesPanelOpen: open }),

      cancelDraftChanges: () => {
        const { publishedSnapshot } = get()
        if (!publishedSnapshot) return
        set({
          nodes: publishedSnapshot.nodes,
          edges: publishedSnapshot.edges,
          name: publishedSnapshot.name,
          description: publishedSnapshot.description,
          viewport: publishedSnapshot.viewport,
          enabled: publishedSnapshot.enabled,
          version: publishedSnapshot.version,
          selectedNodeId: null, isConfigPanelOpen: false, pendingEdgeInsertId: null, handlePickerState: null,
          publishedSnapshot: null,
          past: [],
          future: [],
        })
      },

      clearPublishedSnapshot: () => set({ publishedSnapshot: null }),

      reset: () =>
        set({
          canvas: defaultCanvasOptions(),
          workflowId: null,
          starterId: null,
          tenantId: '',
          name: 'Untitled Workflow',
          description: '',
          nodes: [],
          edges: [],
          viewport: { x: 0, y: 0, zoom: 1, nodeDesign: DEFAULT_NODE_DESIGN },
          enabled: false,
          version: 1,
          selectedNodeId: null,
          hoveredEdgeId: null,
          pendingEdgeInsertId: null,
          isConfigPanelOpen: false,
          isPaletteCollapsed: false,
          isVariablesPanelOpen: false,
          handlePickerState: null,
          publishedSnapshot: null,
          sessionVariables: {},
          resourceTab: 'variables',
          past: [],
          future: [],
        }),
    }),
    { name: 'studio-store' }
  )
)
