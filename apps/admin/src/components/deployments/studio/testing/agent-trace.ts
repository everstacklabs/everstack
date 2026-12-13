import type { ExecutionEvent } from '@/stores/execution-store'

export type CallStatus = 'running' | 'succeeded' | 'failed'
export interface AgentCall {
    nodeId: string
    connectorId?: string
    kind: 'skill' | 'tool' | 'fallback'
    status: CallStatus
    name: string
    input?: string
    output?: string
    duration?: number
    pinned: boolean
}

export function connectorStatus(events: ExecutionEvent[], id: string): CallStatus | undefined {
    const finished = new Set<string>()
    for (let i = events.length - 1; i >= 0; i--) {
        const { type, data, nodeId } = events[i]
        if (type === 'node.completed' || type === 'node.error') finished.add(nodeId)
        if (!data) continue
        if (data.connector_id === id) {
            if (type === 'agent.fallback.triggered' || type === 'agent.tool_call.start') return finished.has(nodeId) ? 'failed' : 'running'
            if (type === 'agent.fallback.succeeded' || data.tool_success === 'true') return 'succeeded'
            return 'failed'
        }
        if (data.model_node === id || data.memory_node === id || data.output_node === id) return type === 'node.error' ? 'failed' : 'succeeded'
    }
}

// Pair lifecycle events by call ID. Nested calls may complete in a different
// order, and an interrupted run may never deliver an end event.
export function agentCalls(events: ExecutionEvent[], nodeId: string): AgentCall[] {
    const calls: AgentCall[] = []
    const pending = new Map<string, AgentCall>()
    for (const event of events) {
        if (event.nodeId !== nodeId) continue
        const data = event.data ?? {}
        const fallback = event.type.startsWith('agent.fallback.')
        if (!fallback && !event.type.startsWith('agent.tool_call.')) continue
        const id = fallback ? 'fallback:' + data.to_model + ':' + data.attempt : 'tool:' + data.tool_call_id
        const start = event.type === 'agent.tool_call.start' || event.type === 'agent.fallback.triggered'
        const skill = data.tool_name === 'use_skill'
        let call = pending.get(id)
        if (!call || start) {
            let name = data.tool_name || 'Tool'
            if (skill && data.tool_args) {
                try { name = JSON.parse(data.tool_args)?.skill_name || 'Skill' } catch { name = 'Skill' }
            }
            call = {
                nodeId, name: fallback ? (data.from_model || 'Primary model') + ' → ' + (data.to_model || 'Fallback') : String(name),
                connectorId: data.connector_id, kind: fallback ? 'fallback' : skill ? 'skill' : 'tool',
                status: 'running', pinned: data.pinned === 'true', input: skill ? undefined : data.tool_args,
            }
            calls.push(call)
        }
        if (start) pending.set(id, call)
        else {
            call.pinned ||= data.pinned === 'true'
            call.connectorId ||= data.connector_id
            call.status = event.type === 'agent.fallback.succeeded' || data.tool_success === 'true' ? 'succeeded' : 'failed'
            call.output = skill ? undefined : data.tool_result || event.error
            call.duration = event.durationMs
            pending.delete(id)
        }
    }
    if (events.some((e) => e.nodeId === nodeId && (e.type === 'node.error' || e.type === 'node.completed'))) {
        for (const call of pending.values()) call.status = 'failed'
    }
    return calls
}
