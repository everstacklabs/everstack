import { ExternalLink } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { WorkflowSketch } from '../studio/canvas/workflow-sketch'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface WorkflowPreviewData {
    workflow_id: string
    name: string
    description?: string
    nodes: Array<{ id: string; type: string; label: string; status: string }>
    edges: Array<{
        id: string
        source: string
        target: string
        sourceHandle?: string
        targetHandle?: string
    }>
}

// ---------------------------------------------------------------------------
// WorkflowPreviewPanel
// ---------------------------------------------------------------------------

export function WorkflowPreviewPanel({ data }: { data: WorkflowPreviewData }) {
    const needsConfig = data.nodes.some((n) => n.status === 'needs_config')

    return (
        <div className="flex flex-col h-full">
            {/* Workflow info */}
            <div className="px-3 py-2 border-b border-brand-main-700/30 space-y-1.5 shrink-0">
                <h4 className="text-xs font-medium text-white/80 light:text-black/80">{data.name}</h4>
                {data.description && (
                    <p className="text-[10px] text-white/35 light:text-black/35 leading-tight">{data.description}</p>
                )}
                <div className="flex items-center gap-2">
                    <span
                        className={`px-1.5 py-0.5 rounded-full text-[9px] font-medium ${
                            needsConfig
                                ? 'bg-warning-surface-strong text-warning'
                                : 'bg-success-surface-strong text-success'
                        }`}
                    >
                        {needsConfig ? 'Needs Config' : 'Ready'}
                    </span>
                    <span className="text-[10px] text-white/25 light:text-black/25">
                        {data.nodes.length} node{data.nodes.length !== 1 ? 's' : ''}
                    </span>
                </div>
            </div>

            {/* React Flow canvas — uses the same node component as Studio */}
            <div className="flex-1 min-h-0">
                <WorkflowSketch graph={data} interactive />
            </div>

            {/* Actions */}
            <div className="px-3 py-2 border-t border-brand-main-700/30 shrink-0">
                <ui.Button asChild size="sm" className="h-7 w-full text-[11px]">
                    <Link
                        to="/deployments/studio/$workflowId"
                        params={{ workflowId: data.workflow_id }}
                    >
                        <ExternalLink className="w-3 h-3" />
                        Open in Studio
                    </Link>
                </ui.Button>
            </div>
        </div>
    )
}
