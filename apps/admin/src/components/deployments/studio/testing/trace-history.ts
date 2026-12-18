import type { ExecutionEvent } from '@/stores/execution-store'
import type { StudioNode, StudioEdge } from '../types'
import type { RunResult } from './cases'

export type TestTrace = { events: ExecutionEvent[]; bytes: number }
const MAX_TRACE_BYTES = 8 << 20

// Keep recent case traces in memory. The response is already in the report.
// Never retain a second copy of every token, audio payload or final message.
export function recordResult(results: Record<string, RunResult>, id: string, result: RunResult, events: ExecutionEvent[]) {
    let remaining = MAX_TRACE_BYTES
    const retained: ExecutionEvent[] = []
    for (const event of events) {
        if (event.type === 'chunk' || event.type === 'done') continue
        remaining -= new TextEncoder().encode(JSON.stringify(event)).length
        if (remaining < 0) break
        retained.push(event)
    }
    const next = { ...results }
    delete next[id]
    if (remaining < 0) {
        next[id] = result
        return next
    }
    const trace = { events: retained, bytes: MAX_TRACE_BYTES - remaining }
    for (const oldId of Object.keys(next).reverse()) {
        const previous = next[oldId]
        if (!previous.trace) continue
        if (previous.trace.bytes <= remaining) remaining -= previous.trace.bytes
        else next[oldId] = { ...previous, trace: undefined }
    }
    next[id] = { ...result, trace }
    return next
}

export function traceState(events: ExecutionEvent[]) {
    return {
        events,
        currentExecutionId: events.find((e) => e.data?.execution_id)?.data?.execution_id ?? null,
        completedNodeIds: events.filter((e) => e.type === 'node.completed').map((e) => e.nodeId),
        errorNodeId: events.find((e) => e.type === 'node.error' && e.data?.recovered !== 'true')?.nodeId ?? null,
    }
}

type TestDefinition = { nodes: StudioNode[]; edges: StudioEdge[]; sessionVariables: unknown }
// Ignore selection, DOM measurement and dragging. Config objects are replaced
// immutably by the editor. Node labels matter for $label references.
export function testDefinitionChanged(a: TestDefinition, b: TestDefinition) {
    if (a.sessionVariables !== b.sessionVariables || a.nodes.length !== b.nodes.length || a.edges.length !== b.edges.length) return true
    if (a.nodes !== b.nodes && a.nodes.some((node, i) => {
        const other = b.nodes[i]
        return node.id !== other.id || (node.data.config !== other.data.config && JSON.stringify(node.data.config) !== JSON.stringify(other.data.config)) || node.data.nodeType !== other.data.nodeType || node.data.label !== other.data.label
    })) return true
    return a.edges !== b.edges && a.edges.some((e, i) => {
        const other = b.edges[i]
        return e.source !== other.source || e.target !== other.target || e.sourceHandle !== other.sourceHandle || e.targetHandle !== other.targetHandle
    })
}


// Editing a downstream step invalidates the report, but values from unchanged
// upstream steps are still useful samples for mapping. Drop any output that
// could have been affected, including when an agent resource was edited.
export function unaffectedSamples(previous: TestDefinition, current: TestDefinition, events: ExecutionEvent[]) {
    if (!events.length || previous.sessionVariables !== current.sessionVariables) return []
    const changed = new Set<string>()
    const before = new Map(previous.nodes.map((n) => [n.id, n.data]))
    for (const { id, data } of current.nodes) {
        const old = before.get(id)
        if (!old || old.config !== data.config || old.label !== data.label || old.nodeType !== data.nodeType) changed.add(id)
        before.delete(id)
    }
    for (const id of before.keys()) changed.add(id)
    const prior = new Map(previous.edges.map((e) => [e.id, e]))
    const consumers = new Map<string, string[]>()
    function dependency(e: StudioEdge) {
        const [from, to] = e.sourceHandle?.startsWith('ai:') ? [e.target, e.source] : [e.source, e.target]
        const next = consumers.get(from) ?? []
        next.push(to)
        consumers.set(from, next)
        return to
    }
    for (const edge of current.edges) {
        const old = prior.get(edge.id)
        const target = dependency(edge)
        if (!old || old.source !== edge.source || old.target !== edge.target ||
            old.sourceHandle !== edge.sourceHandle || old.targetHandle !== edge.targetHandle) {
            changed.add(target)
            if (old) changed.add(dependency(old))
        }
        prior.delete(edge.id)
    }
    for (const edge of prior.values()) changed.add(dependency(edge))
    for (const id of changed) for (const dep of consumers.get(id) ?? []) changed.add(dep)
    return events.filter((e) => e.type === 'node.completed' && e.data?.output_json && !changed.has(e.nodeId))
}
