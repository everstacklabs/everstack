import { useMemo, useCallback } from 'react'
import { createPortal } from 'react-dom'
import { ReactFlow, Background, BackgroundVariant, type NodeTypes, type EdgeTypes } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { useStudioStore } from '@/stores/studio-store'
import { useWorkflowAtVersion } from '@/hooks/deployments/use-workflows'
import { convertProtoNodesToStudio, convertProtoEdgesToStudio } from '../utils/convert-workflow'
import StudioNodeComponent from '../canvas/studio-node'
import { StudioEdgeComponent } from '../canvas/studio-edge'
import { VersionDiffContext } from '../canvas/version-diff-context'
import { ReactFlowProvider } from '@xyflow/react'
import type { StudioNode, StudioEdge } from '../types'

const { Badge } = ui

const CATEGORY_ICONS: Record<string, string> = {
    nodes: 'lucide:box',
    edges: 'lucide:git-branch',
    name: 'lucide:type',
    description: 'lucide:file-text',
    status: 'lucide:zap',
}

const CATEGORY_LABELS: Record<string, string> = {
    nodes: 'Nodes',
    edges: 'Connections',
    name: 'Name',
    description: 'Description',
    status: 'Status',
}

interface VersionPreviewDialogProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    version: number | null
    onRestore?: () => void
}

function formatTimestamp(timestamp: { seconds: bigint; nanos: number } | undefined): string {
    if (!timestamp) return ''
    const date = new Date(Number(timestamp.seconds) * 1000)
    return date.toLocaleString('en-US', {
        month: 'short',
        day: 'numeric',
        year: 'numeric',
        hour: 'numeric',
        minute: '2-digit',
    })
}

const previewNodeTypes: NodeTypes = { studioNode: StudioNodeComponent }
const previewEdgeTypes: EdgeTypes = { studioEdge: StudioEdgeComponent }

export function VersionPreviewDialog({ open, onOpenChange, version, onRestore }: VersionPreviewDialogProps) {
    const workflowId = useStudioStore((s) => s.workflowId)
    const { data, isLoading, error } = useWorkflowAtVersion(
        open ? workflowId : null,
        open ? version : null,
    )

    const workflow = data?.workflow
    const details = data?.details ?? []
    const changes = data?.changes ?? []

    const handleRestore = useCallback(() => {
        if (!workflow) return

        const rawNodes = workflow.nodes || []
        const studioNodes = convertProtoNodesToStudio(rawNodes)
        const studioEdges = convertProtoEdgesToStudio(workflow.edges || [], rawNodes)

        useStudioStore.getState().setWorkflowData({
            id: useStudioStore.getState().workflowId!,
            name: workflow.name || '',
            description: workflow.description || '',
            nodes: studioNodes,
            edges: studioEdges,
            viewport: workflow.viewport
                ? { x: workflow.viewport.x, y: workflow.viewport.y, zoom: workflow.viewport.zoom }
                : undefined,
            enabled: workflow.enabled ?? false,
            version: useStudioStore.getState().version,
        })

        toast.success(`Restored to version ${version}`)
        onOpenChange(false)
        onRestore?.()
    }, [workflow, version, onOpenChange, onRestore])

    // Build node/edge ID sets for highlighting changes
    const changedNodeIds = useMemo(() => {
        const ids = new Set<string>()
        for (const d of details) {
            if (d.category === 'nodes' && d.itemIds) {
                for (const id of d.itemIds) ids.add(id)
            }
        }
        return ids
    }, [details])

    const changedEdgeIds = useMemo(() => {
        const ids = new Set<string>()
        for (const d of details) {
            if (d.category === 'edges' && d.itemIds) {
                for (const id of d.itemIds) ids.add(id)
            }
        }
        return ids
    }, [details])

    // Convert proto nodes/edges to React Flow format
    const nodes: StudioNode[] = useMemo(() => {
        if (!workflow?.nodes) return []
        return convertProtoNodesToStudio(workflow.nodes)
    }, [workflow?.nodes])

    const edges: StudioEdge[] = useMemo(() => {
        if (!workflow?.edges) return []
        return convertProtoEdgesToStudio(workflow.edges, workflow.nodes)
    }, [workflow?.edges, workflow?.nodes])

    const hasCanvasChanges = changedNodeIds.size > 0 || changedEdgeIds.size > 0

    const diffContextValue = useMemo(() => ({
        activeVersion: version,
        nodeIds: changedNodeIds,
        edgeIds: changedEdgeIds,
    }), [version, changedNodeIds, changedEdgeIds])

    if (!open) return null

    return createPortal(
        document.body,
    )
}
