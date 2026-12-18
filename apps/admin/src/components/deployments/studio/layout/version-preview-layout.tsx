import { replayBlock } from '@/lib/replay-privacy'
import { useMemo, useCallback } from 'react'
import { ReactFlow, Background, BackgroundVariant, MarkerType, type NodeTypes, type EdgeTypes, ReactFlowProvider } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { VersionChange, VersionList } from './version-list'
import { PreviewControls } from '../canvas/node-layout'
import { Button, toast } from '@everstack/ui/components'
import { Route } from '@/routes/deployments/studio/$workflowId'
import { useStudioStore } from '@/stores/studio-store'
import { useWorkflowAtVersion } from '@/hooks/deployments/use-workflows'
import { fromWorkflow } from '../utils/publication'
import { convertProtoNodesToStudio, convertProtoEdgesToStudio } from '../utils/convert-workflow'
import StudioNodeComponent from '../canvas/read-only-studio-node'
import { InitialView } from '../canvas/initial-view'
import { DesignContext } from '../canvas/node-appearance'
import { designFor } from '../utils/node-geometry'
import { ReadOnlyStudioEdge } from '../canvas/read-only-studio-edge'
import { VersionDiffContext } from '../canvas/version-diff-context'
import type { StudioNode, StudioEdge } from '../types'
import { ArrowLeft, TriangleAlert, LayoutGrid, Clock, RotateCcw, Info, X } from 'lucide-react'
import { SkelLine } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON, QuietIconButton, ToolbarDivider } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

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

const previewNodeTypes: NodeTypes = { studioNode: StudioNodeComponent }
const previewEdgeTypes: EdgeTypes = { studioEdge: ReadOnlyStudioEdge }

interface VersionPreviewLayoutProps {
    previewVersion: number
}

export function VersionPreviewLayout({ previewVersion }: VersionPreviewLayoutProps) {
    const navigate = Route.useNavigate()
    const workflowId = useStudioStore((s) => s.workflowId)

    const { data, isLoading, error } = useWorkflowAtVersion(workflowId, previewVersion)

    const workflow = data?.workflow
    const details = data?.details ?? []
    const changes = data?.changes ?? []

    const handleBack = useCallback(() => {
        navigate({ search: (prev) => ({ ...prev, version: undefined }) })
    }, [navigate])

    const handleRestore = useCallback(() => {
        const editor = useStudioStore.getState()
        if (!workflow || workflow.id !== editor.workflowId || workflow.tenantId !== editor.tenantId) return
        editor.restoreVersion(fromWorkflow(workflow))
        toast.success('Version ' + previewVersion + ' loaded into the draft')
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

    return (
        <div className="flex h-full min-h-0 max-lg:flex-col">
            {/* Left: Preview area */}
            <div className="flex min-h-0 min-w-0 flex-1 flex-col">
                {/* Header bar */}
                <div className="flex shrink-0 items-center justify-between gap-3 px-3 py-1.5 es-rule-b">
                    <div className="flex min-w-0 items-center gap-1.5">
                        <button type="button" onClick={handleBack} className={cn(QUIET_BUTTON, 'focus-visible:ring-inset')}>
                            <ArrowLeft />
                            Editor
                        </button>
                        <ToolbarDivider />
                        <span className="rounded-sm bg-[var(--es-press)] px-1.5 font-mono text-xs leading-5 font-medium text-brand-main-200">
                            v{previewVersion}
                        </span>
                        {workflow ? (
                            <span className="truncate px-1 text-[13px] font-medium text-brand-main-50">{workflow.name}</span>
                        ) : (
                            <SkelLine className="mx-1 w-32" />
                        )}
                        {workflow?.createdAt && (
                            <>
                                <span className="hidden shrink-0 text-xs text-brand-main-400 xl:inline">
                                    {formatTimestampFull(workflow.updatedAt ?? workflow.createdAt)}
                                </span>
                            </>
                        )}
                    </div>

                    <div className="flex min-w-0 items-center gap-2 max-lg:shrink-0">
                        <div className="hidden max-w-64 items-center gap-3 overflow-hidden text-brand-main-300 lg:flex">
                            {details.map((detail, idx) => <VersionChange key={idx} detail={detail} />)}
                            {details.length === 0 && changes.length > 0 && (
                                <span className="truncate text-xs text-brand-main-400" {...replayBlock}>{changes.join(', ')}</span>
                            )}
                        </div>
                        <Button
                            size="sm"
                            className="h-7"
                            onClick={handleRestore}
                            disabled={isLoading || !!error || !workflow}
                        >
                            <RotateCcw aria-hidden className="size-3.5" />
                            Restore to draft
                        </Button>
                    </div>
                </div>

                {/* Canvas */}
                <div className="flex-1 relative">
                    {isLoading && (
                        <div role="status" aria-label="Loading version" className="absolute inset-0 es-canvas-dots" />
                    )}

                    {!isLoading && error && (
                        <div className="absolute inset-0 grid place-items-center">
                            <ListEmpty icon={TriangleAlert} title="Could not load this version">
                                {error.message}
                            </ListEmpty>
                        </div>
                    )}

                    {!isLoading && !error && nodes.length === 0 && (
                        <div className="absolute inset-0 grid place-items-center">
                            <ListEmpty icon={LayoutGrid} title="No nodes in this version" />
                        </div>
                    )}

                    {nodes.length > 0 && (
                        <VersionDiffContext.Provider value={diffContextValue}>
                            <DesignContext.Provider value={designFor(workflow?.viewport?.nodeDesign)}>
                            <ReactFlowProvider key={previewVersion}>
                                <ReactFlow {...replayBlock}
                                    defaultNodes={nodes}
                                    defaultEdges={edges}
                                    nodeTypes={previewNodeTypes}
                                    edgeTypes={previewEdgeTypes}
                                    minZoom={0.08}
                                    panOnDrag
                                    panOnScroll
                                    zoomOnScroll
                                    nodesDraggable={false}
                                    nodesConnectable={false}
                                    elementsSelectable={false}
                                    className="studio-flow"
                                    proOptions={{ hideAttribution: true }}
                                    defaultEdgeOptions={{
                                        type: 'studioEdge',
                                        style: { stroke: '#525252', strokeWidth: 1 },
                                        markerEnd: {
                                            type: MarkerType.ArrowClosed,
                                            width: 8,
                                            height: 8,
                                            color: '#525252',
                                        },
                                    }}
                                >
                                    <InitialView responsive minZoom={.08} />
                                    <PreviewControls />
                                    <Background
                                        variant={BackgroundVariant.Dots}
                                        gap={20}
                                        size={1}
                                        color="var(--es-edge-strong)"
                                    />
                                </ReactFlow>
                            </ReactFlowProvider>
                            </DesignContext.Provider>
                        </VersionDiffContext.Provider>
                    )}

                    {/* Changes legend */}
                    {hasCanvasChanges && !isLoading && (
                        <div className="pointer-events-none absolute bottom-4 right-4 hidden sm:block">
                            <div className="es-floating flex items-center gap-2 rounded-md px-3 py-1.5">
                                <Info aria-hidden className="size-3 text-brand-main-400" />
                                <span className="text-xs text-brand-main-300">
                                    Highlighted elements changed in this version
                                </span>
                            </div>
                        </div>
                    )}
                </div>
            </div>

            {/* Right: Version history sidebar */}
            <div className="flex min-h-0 shrink-0 flex-col border-[var(--es-edge)] max-lg:h-[32%] max-lg:border-t lg:w-80 lg:border-l xl:w-96">
                <div className="flex shrink-0 items-center justify-between gap-2 px-4 py-1.5 es-rule-b">
                    <div className="flex h-7 items-center gap-2">
                        <Clock aria-hidden className="size-4 text-brand-main-400" />
                        <span className="text-[13px] font-medium text-brand-main-50">Version history</span>
                    </div>
                    <QuietIconButton
                        label="Close version history"
                        icon={<X aria-hidden className="size-4" />}
                        onClick={handleBack}
                    />
                </div>

                <VersionList current={previewVersion} onSelect={handleSelectVersion} />
            </div>
        </div>
    )
}
