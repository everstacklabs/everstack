import { createContext, useCallback, useEffect, useMemo } from 'react'
import { useStudioStore } from '@/stores/studio-store'
import type { StudioEdge, StudioNode } from '../types'
import { agentPort, owner } from '../utils/agent-bindings'

interface ResourceVisibility {
    collapsed: ReadonlySet<string>
    toggle: (agentId: string) => void
}

export const ResourceVisibilityContext = createContext<ResourceVisibility | null>(null)

// Only the React Flow projection is collapsed. Keep actual connections in
// its lookup so port counts, model names and capacity checks stay accurate.
export function projectCanvas(nodes: StudioNode[], edges: StudioEdge[], selected: string | null, collapsed: ReadonlySet<string>): { nodes: StudioNode[]; edges: StudioEdge[] } {
    const hidden = new Set<string>()
    if (collapsed.size) {
        const types = new Map(nodes.map((n) => [n.id, n.data.nodeType]))
        for (const e of edges) {
            if (!collapsed.has(e.source) || types.get(e.source) !== 'agent') continue
            const port = agentPort(e.sourceHandle)
            if (port && types.get(e.target) === port.type) hidden.add(e.target)
        }
    }
    return {
        nodes: nodes.map((n) => ({
            ...n, selected: n.id === selected, ...(hidden.has(n.id) && { hidden: true }),
        })),
        edges: hidden.size ? edges.map((e) => hidden.has(e.target) ? { ...e, hidden: true } : e) : edges,
    }
}

export function useResourceVisibility(edges: StudioEdge[], selected: string | null, select: (id: string | null) => void) {
    const ids = useStudioStore((s) => s.canvas.collapsedAgents)
    const setCanvas = useStudioStore((s) => s.setCanvas)
    const collapsed = useMemo(() => new Set(ids), [ids])

    const expand = useCallback((id: string) => {
        if (collapsed.has(id)) setCanvas({ collapsedAgents: ids.filter((item) => item !== id) })
    }, [ids, collapsed, setCanvas])

    // A newly created tool, finder result or inspector link should always
    // lead to a visible card. A manual reconnection expands its source too.
    useEffect(() => {
        const parent = selected && owner(selected, edges)?.source
        if (parent) expand(parent)
    }, [selected, edges, expand])

    const toggle = useCallback((id: string) => {
        if (collapsed.has(id)) return expand(id)
        if (selected && owner(selected, edges)?.source === id) select(null)
        setCanvas({ collapsedAgents: [...ids, id] })
    }, [ids, collapsed, selected, edges, select, expand, setCanvas])

    const visibility = useMemo(() => ({ collapsed, toggle }), [collapsed, toggle])
    return { visibility, expand }
}
