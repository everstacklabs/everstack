import { useMemo, useCallback, useState } from 'react'
import { ReactFlow, Background, BackgroundVariant, MarkerType, type NodeTypes, type EdgeTypes, ReactFlowProvider } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { Route } from '@/routes/deployments/studio/$workflowId'
import { useStudioStore } from '@/stores/studio-store'
import { useWorkflowAtVersion, useWorkflowVersionHistory } from '@/hooks/deployments/use-workflows'
import { convertProtoNodesToStudio, convertProtoEdgesToStudio } from '../utils/convert-workflow'
import StudioNodeComponent from '../canvas/studio-node'
import { StudioEdgeComponent } from '../canvas/studio-edge'
import { VersionDiffContext } from '../canvas/version-diff-context'
import type { StudioNode, StudioEdge } from '../types'
import type { WorkflowVersionEntry, WorkflowChangeDetail } from '@/server/workflows'
import { ArrowLeft, TriangleAlert, LayoutGrid, Clock } from 'lucide-react'
import { SkelLine, SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON, QuietIconButton, ToolbarDivider } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

const { Badge, Button, Collapsible, CollapsibleTrigger, CollapsibleContent } = ui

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

function formatTimestampFull(timestamp: { seconds: bigint; nanos: number } | undefined): string {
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

function formatTimestampRelative(timestamp: { seconds: bigint; nanos: number } | undefined): string {
    if (!timestamp) return ''
    const date = new Date(Number(timestamp.seconds) * 1000)
    const now = new Date()
    const diffMs = now.getTime() - date.getTime()
    const diffMins = Math.floor(diffMs / 60000)
    const diffHours = Math.floor(diffMs / 3600000)
    const diffDays = Math.floor(diffMs / 86400000)

    if (diffMins < 1) return 'Just now'
    if (diffMins < 60) return `${diffMins}m ago`
    if (diffHours < 24) return `${diffHours}h ago`
    if (diffDays < 7) return `${diffDays}d ago`
    return date.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })
}

function getCollapsedSummary(entry: WorkflowVersionEntry): string {
    if (entry.details && entry.details.length > 0) {
        return entry.details
            .map((d) => {
                const label = CATEGORY_LABELS[d.category] || d.category
                if (d.category === 'status') return d.summary
                return `${label} updated`
            })
            .join(', ')
    }
    return entry.changes.join(', ')
}

function ChangeDetailSection({ detail }: { detail: WorkflowChangeDetail }) {
    const icon = CATEGORY_ICONS[detail.category] || 'lucide:circle'
    const label = CATEGORY_LABELS[detail.category] || detail.category

    return (
        <div className="py-1">
            <div className="flex items-center gap-1.5 text-xs text-brand-main-200">
                <Icon icon={icon} className="h-3.5 w-3.5 text-brand-main-400 flex-shrink-0" />
                <span className="font-medium">{label}</span>
                <span className="text-brand-main-400">({detail.summary})</span>
            </div>
            {detail.items && detail.items.length > 0 && (
                <ul className="ml-5 mt-1 space-y-0.5">
                    {detail.items.map((item, idx) => (
                        <li key={idx} className="text-[11px] text-brand-main-300 flex items-center gap-1.5">
                            <span className="text-brand-main-400">-</span>
                            {item}
                        </li>
                    ))}
                </ul>
            )}
        </div>
    )
}

function SidebarVersionEntry({
    entry,
    isLatest,
    isSelected,
    onSelect,
}: {
    entry: WorkflowVersionEntry
    isLatest: boolean
    isSelected: boolean
    onSelect: (version: number) => void
}) {
    const hasDetails = entry.details && entry.details.length > 0
    const isExpandable = hasDetails || entry.changes.length > 0

    return (
        <div className="relative flex gap-3">
            {/* Timeline dot */}
            <div className="relative z-10 mt-1.5 flex-shrink-0">
                <div
                    className={`h-[15px] w-[15px] rounded-full border-2 ${isSelected
                        ? 'border-brand-main-50 bg-brand-main-50'
                        : isLatest
                            ? 'border-brand-main-200 bg-[var(--es-press)]'
                            : 'border-[var(--es-edge-strong)] bg-[var(--es-raised-bg)]'
                        }`}
                />
            </div>

            {/* Content */}
            <div className="flex-1 min-w-0 pb-1">
                {isExpandable ? (
                    <Collapsible open={isOpen} onOpenChange={setIsOpen}>
                        <CollapsibleTrigger className="w-full text-left cursor-pointer">
                            <div className="flex items-start justify-between gap-2">
                                <div className="min-w-0 flex-1">
                                    <div className="flex items-center gap-2 mb-0.5">
                                        <Badge
                                            className={`text-[10px] px-1.5 py-0 h-4 font-mono font-normal ${isSelected
                                                ? 'bg-brand-main-50 text-brand-main-950 border border-brand-main-50'
                                                : isLatest
                                                    ? 'bg-[var(--es-press)] text-brand-main-50 border border-[var(--es-edge-strong)]'
                                                    : 'bg-transparent text-brand-main-300 border border-[var(--es-edge)]'
                                                }`}
                                        >
                                            v{entry.version}
                                        </Badge>
                                        <span className="text-[11px] text-brand-main-400">
                                            {formatTimestampRelative(entry.timestamp)}
                                        </span>
                                    </div>
                                    <p className="text-xs text-brand-main-300 truncate">
                                        {getCollapsedSummary(entry)}
                                    </p>
                                </div>
                                <Icon
                                    icon={isOpen ? 'lucide:chevron-down' : 'lucide:chevron-right'}
                                    className="h-3.5 w-3.5 text-brand-main-400 mt-1 flex-shrink-0"
                                />
                            </div>
                        </CollapsibleTrigger>
                        <CollapsibleContent>
                            <div className="mt-2 pl-1 border-l border-[var(--es-edge)] ml-1">
                                {hasDetails ? (
                                    entry.details.map((detail, idx) => (
                                        <ChangeDetailSection key={idx} detail={detail} />
                                    ))
                                ) : (
                                    <div className="space-y-0.5 py-1">
                                        {entry.changes.map((change, idx) => (
                                            <p key={idx} className="text-xs text-brand-main-200">
                                                {change}
                                            </p>
                                        ))}
                                    </div>
                                )}

                                {!isSelected && (
                                    <button
                                        type="button"
                                        onClick={() => onSelect(entry.version)}
                                        className={cn(QUIET_BUTTON, 'mt-2 text-xs')}
                                    >
                                        <Icon icon="lucide:eye" />
                                        View version
                                    </button>
                                )}
                            </div>
                        </CollapsibleContent>
                    </Collapsible>
                ) : (
                    <div>
                        <div className="flex items-center gap-2 mb-1">
                            <Badge
                                className={`text-[10px] px-1.5 py-0 h-4 font-mono font-normal ${isSelected
                                    ? 'bg-brand-main-50 text-brand-main-950 border border-brand-main-50'
                                    : isLatest
                                        ? 'bg-[var(--es-press)] text-brand-main-50 border border-[var(--es-edge-strong)]'
                                        : 'bg-transparent text-brand-main-300 border border-[var(--es-edge)]'
                                    }`}
                            >
                                v{entry.version}
                            </Badge>
                            <span className="text-[11px] text-brand-main-400">
                                {formatTimestampRelative(entry.timestamp)}
                            </span>
                        </div>
                        <p className="text-xs text-brand-main-300">
                            {getCollapsedSummary(entry)}
                        </p>
                    </div>
                )}
            </div>
        </div>
    )
}

const previewNodeTypes: NodeTypes = { studioNode: StudioNodeComponent }
const previewEdgeTypes: EdgeTypes = { studioEdge: StudioEdgeComponent }

interface VersionPreviewLayoutProps {
    previewVersion: number
}

export function VersionPreviewLayout({ previewVersion }: VersionPreviewLayoutProps) {
    const navigate = Route.useNavigate()
    const workflowId = useStudioStore((s) => s.workflowId)

    const { data, isLoading, error } = useWorkflowAtVersion(workflowId, previewVersion)
    const { data: versions, isLoading: versionsLoading } = useWorkflowVersionHistory(workflowId)

    const workflow = data?.workflow
    const details = data?.details ?? []
    const changes = data?.changes ?? []

    const handleBack = useCallback(() => {
        navigate({ search: (prev) => ({ ...prev, version: undefined }) })
    }, [navigate])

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

        toast.success(`Restored to version ${previewVersion}`)
        navigate({ search: (prev) => ({ ...prev, version: undefined }) })
    }, [workflow, previewVersion, navigate])

    const handleSelectVersion = useCallback((version: number) => {
        navigate({ search: (prev) => ({ ...prev, version }) })
    }, [navigate])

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
        activeVersion: previewVersion,
        nodeIds: changedNodeIds,
        edgeIds: changedEdgeIds,
    }), [previewVersion, changedNodeIds, changedEdgeIds])

    const sortedVersions = versions ? [...versions].reverse() : []

}
