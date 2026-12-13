import { requestIssues } from '../utils/request-auth'
import { agentPort, isResource, owner } from '../utils/agent-bindings'
import { agentUsesSkill } from '../utils/skills'
import { toolIssues } from '../utils/agent-tools'
import type { AutomationConfigs, AgentConfig, StudioEdge, StudioNode, StudioNodeType } from '../types'
import { getNodeHandles, pinnable } from '../node-registry'
import { validConnection, workflowResources, workflowStart, upstream } from '../utils/draft'
import type { Pins } from './cases'

export type Finding = { nodeId?: string; message: string; kind: 'graph' | 'pin' | 'live' }

const local = new Set<StudioNodeType>(['start', 'ifElse', 'switch', 'setFields', 'items', 'merge', 'state', 'response', 'stop', 'wait', 'subWorkflow'])

// Advisory only. The gateway independently validates the actual path and
// enforces isolation even when no browser checks have run.
export function inspectGraph(nodes: StudioNode[], edges: StudioEdge[], through: string, pins: Pins, live: boolean): Finding[] {
    const issues: Finding[] = []
    const ids = new Set(nodes.map((n) => n.id))
    const start = workflowStart(nodes)
    const toolParent = edges.find((e) => e.target === through && e.sourceHandle === 'ai:tool')?.source
    const relevant = through ? upstream(through, edges) : ids
    if (through) relevant.add(through)
    const defined = workflowResources(nodes)
    if (!start) issues.push({ kind: 'graph', message: 'Add a Start step.' })
    if (!through && !nodes.some((n) => n.data.nodeType === 'response')) issues.push({ kind: 'graph', message: 'Add Response or choose a step to stop at.' })
    if (nodes.filter((n) => n.data.nodeType === 'start').length > 1) issues.push({ kind: 'graph', message: 'Keep only one Start step.' })
    if (ids.size !== nodes.length) issues.push({ kind: 'graph', message: 'Step IDs must be unique.' })
    if (edges.some((e) => !ids.has(e.source) || !ids.has(e.target))) issues.push({ kind: 'graph', message: 'A connection points to a missing step.' })
    if (through && !ids.has(through)) issues.push({ kind: 'graph', message: 'The selected stop step no longer exists.' })
    const outgoing = new Map<string, StudioEdge[]>()
    for (const { id } of nodes) {
        outgoing.set(id, [])
    }
    for (const edge of edges) {
        if (edge.sourceHandle?.startsWith('ai:') || edge.targetHandle === 'binding') {
            if (!validConnection(edge, edges.filter((e) => e !== edge), nodes)) {
                issues.push({ kind: 'graph', nodeId: edge.target, message: 'Reconnect this node to a compatible, available agent port.' })
            }
        } else outgoing.get(edge.source)?.push(edge)
    }
    const reachable = new Set<string>()
    const active = new Set<string>()
    function visit(id: string) {
        if (active.has(id)) issues.push({ nodeId: id, kind: 'graph', message: 'This connection creates a cycle. Use Run workflow for a bounded loop.' })
        if (reachable.has(id)) return
        reachable.add(id)
        active.add(id)
        for (const edge of outgoing.get(id) ?? []) visit(edge.target)
        active.delete(id)
    }
    if (start) visit(start.id)
    for (const { id, data: { nodeType: type, config } } of nodes) {
        const link = owner(id, edges)
        if (toolParent && (id === toolParent || link?.source === toolParent && id !== through)) continue
        if (!relevant.has(link?.source ?? id)) continue
        const warn = (message: string) => issues.push({ kind: 'graph', nodeId: id, message })
        if (isResource(type)) {
            if (!link) { warn('Connect this node to an agent or remove it.'); continue }
            if (toolParent && id === through) {
                if (!live && !Object.hasOwn(pins, id)) issues.push({ kind: 'pin', nodeId: id, message: 'Pin this tool’s result or enable live calls to run the tool.' })
            } else if (Object.hasOwn(pins, link.source) && type !== 'agentOutput') continue
            const parent = nodes.find((n) => n.id === link.source)?.data.config as AgentConfig | undefined
            switch (type) {
                case 'agentModel':
                    if (!(config as AutomationConfigs['agentModel']).model?.trim()) warn('Choose a gateway model.')
                    break
                case 'agentSkill': {
                    const name = (config as AutomationConfigs['agentSkill']).name
                    if (!defined?.skills?.some((s) => s.name === name)) warn('Select an existing workflow skill.')
                    const agent = nodes.find((n) => n.id === link.source)
                    if (agent && agentUsesSkill(agent, name, nodes, edges, id)) warn('This agent already has this skill. Choose another skill or remove this connection.')
                    break
                }
                case 'agentMemory': {
                    const memory = config as AutomationConfigs['agentMemory']
                    if (memory.mode === 'vector' && !memory.collection?.trim()) warn('Choose a memory collection.')
                    if (memory.mode === 'history' && parent?.contextMode && parent.contextMode !== 'inherit') warn('Conversation memory requires inherited agent context.')
                    break
                }
                case 'agentTool': {
                    const tool = config as AutomationConfigs['agentTool']
                    for (const problem of toolIssues(tool)) warn(problem)
                    if (tool.name && nodes.some((n) => n.id !== id && n.data.nodeType === type && owner(n.id, edges)?.source === link.source &&
                        (n.data.config as AutomationConfigs['agentTool']).name === tool.name)) warn('Choose a unique name for this agent tool.')
                    break
                }
                case 'agentOutput': {
                    const schema = (config as AutomationConfigs['agentOutput']).schema
                    if (!['object', 'array'].includes(String(schema?.type))) warn('Define an object or array JSON Schema.')
                    break
                }
            }
        } else {
            if (start && !reachable.has(id)) { warn('Connect this step to Start.'); continue }
            const handles = getNodeHandles(type, config).filter((h) => h.type === 'source')
            const used = new Set<string>()
            for (const edge of outgoing.get(id) ?? []) {
                const handle = edge.sourceHandle || 'out'
                if (used.has(handle)) warn('Only the first connection from ' + handle + ' will run.')
                if (!handles.some((h) => h.id === handle)) warn('Reconnect the missing ' + handle + ' output.')
                used.add(handle)
            }
            if (!through) for (const handle of handles) {
                if (!used.has(handle.id)) warn('Connect the ' + (handle.label || handle.id) + ' output.')
            }
            if (Object.hasOwn(pins, id) && pinnable.has(type)) continue
            if (!live && !local.has(type) && !(type === 'auth' && 'mode' in config && config.mode !== 'webhook')) {
                const canPin = pinnable.has(type)
                issues.push({ kind: canPin ? 'pin' : 'live', nodeId: id, message: canPin
                    ? 'Pin a sample output to test this path in isolation.' : 'This step requires live calls.' })
            }
            const cfg = config as Record<string, unknown>
            if (type === 'httpRequest' || type === 'webhook') for (const issue of requestIssues(cfg)) warn(issue)
            if (type === 'workspace' && !cfg.action) warn('Choose an Everstack action.')
            if (type === 'mcpTool' && (!cfg.toolName || !cfg.serverId)) warn('Choose a connected tool.')
            if (type === 'function' && !cfg.functionId) warn('Choose a function.')
            if (type === 'subWorkflow' && !cfg.workflowId) warn('Choose a published workflow.')
            if (type === 'state' && !cfg.key) warn('Enter a state key.')
            if (type === 'setFields' && !Object.keys(cfg.fields ?? {}).length) warn('Add a field.')
            if (type === 'wait' && !(Number(cfg.seconds) >= 0.01 && Number(cfg.seconds) <= 60)) warn('Choose a delay from 0.01 to 60 seconds.')
            if (type === 'agent') {
                if (cfg.useInline && !(config as AgentConfig).inlineAgent?.model && !edges.some((e) => e.source === id && agentPort(e.sourceHandle)?.id === 'ai:model')) warn('Choose an inline model or connect a chat model.')
                if (!cfg.useInline && !cfg.agentId) warn('Choose an agent or configure an inline agent.')
                if (Array.isArray(cfg.skillNames)) for (const name of cfg.skillNames) {
                    if (!defined?.skills?.some((s) => s.name === name)) warn('Missing skill ' + name + '.')
                }
            }
        }
        const cfg = config as Record<string, unknown>
        const { variables: _variables, skills: _skills, ...settings } = cfg
        const refs = new Set(Array.from(JSON.stringify(settings).matchAll(/\$node\.([a-zA-Z0-9_-]+)/g), (m) => m[1]))
        if (refs.size) {
            const ancestors = upstream(link?.source ?? id, edges)
            for (const ref of refs) if (!ancestors.has(ref)) warn('No upstream step with ID ' + ref + '.')
        }
    }
    return issues
}
