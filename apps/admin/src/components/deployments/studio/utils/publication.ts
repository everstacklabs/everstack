import { hashKey } from '@tanstack/react-query'
import type { Workflow } from '@/server/workflows'
import type { StudioEdge, StudioNode, StudioViewport } from '../types'
import { convertProtoEdgesToStudio, convertProtoNodesToStudio } from './convert-workflow'
import { workflowGraph } from './draft'
import { designFor } from './node-geometry'

export interface WorkflowSnapshot {
    nodes: StudioNode[]
    edges: StudioEdge[]
    name: string
    description: string
    viewport: StudioViewport
    enabled: boolean
    version: number
}

export function fromWorkflow(workflow: Workflow): WorkflowSnapshot {
    const { nodes, edges, viewport, name, description, enabled, version } = workflow
    return {
        nodes: convertProtoNodesToStudio(nodes),
        edges: convertProtoEdgesToStudio(edges, nodes),
        name, description, enabled, version,
        viewport: viewport
            ? { x: viewport.x, y: viewport.y, zoom: viewport.zoom, nodeDesign: viewport.nodeDesign }
            : { x: 0, y: 0, zoom: 1 },
    }
}

// Use stable keys (JSON object order can change in PostgreSQL) and ignore
// editor-only selection, measurements and camera movement.
function revision(snapshot: WorkflowSnapshot) {
    const { name, description, viewport, nodes, edges } = snapshot
    return hashKey([name, description, designFor(viewport.nodeDesign), workflowGraph(nodes, edges)])
}

export function publicationState(draft: WorkflowSnapshot, published: WorkflowSnapshot) {
    const pending = revision(draft) !== revision(published)
    return { enabled: !pending, version: published.version, publishedSnapshot: pending ? published : null }
}

export function openWorkflow(workflow: Workflow, published?: Workflow) {
    const draft = fromWorkflow(workflow)
    const sameVersion = workflow.enabled && published?.enabled && published.id === workflow.id &&
        published.tenantId === workflow.tenantId && published.version === workflow.version
    return {
        id: workflow.id, tenantId: workflow.tenantId, ...draft,
        ...(sameVersion && publicationState(draft, fromWorkflow(published))),
    }
}
