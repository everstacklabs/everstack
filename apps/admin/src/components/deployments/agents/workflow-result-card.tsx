import { useMemo, useState, useCallback } from 'react'
import { Link } from '@tanstack/react-router'
import {
    ExternalLink,
    Play,
} from 'lucide-react'
import { WorkflowSketch } from '../studio/canvas/workflow-sketch'

import { executeWorkflow } from '@/server/workflow-execution'
import { useSession } from '@/hooks/auth/use-auth'
import { ui } from '@everstack/ui'

const { Button } = ui

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface WorkflowNodeStatus {
    id: string
    type: string
    label: string
    status: 'ready' | 'needs_config'
}

interface WorkflowEdge {
    id: string
    source: string
    target: string
    sourceHandle?: string
    targetHandle?: string
    source_handle?: string
    target_handle?: string
}

interface WorkflowResultData {
    workflow_id: string
    name: string
    description?: string
    nodes: WorkflowNodeStatus[]
    edges: WorkflowEdge[]
    studio_url: string
}

// ---------------------------------------------------------------------------
// WorkflowResultCard
// ---------------------------------------------------------------------------

export function WorkflowResultCard({ resultJson }: { resultJson: string }) {
    const parsed = useMemo<WorkflowResultData | null>(() => {
        try {
            return JSON.parse(resultJson)
        } catch {
            return null
        }
    }, [resultJson])

    const { data: session } = useSession()
    const tenantId = session?.user?.organizations?.[0]?.id ?? ''
    const [running, setRunning] = useState(false)
    const [runResult, setRunResult] = useState<string | null>(null)
    const [runError, setRunError] = useState<string | null>(null)

    const handleRun = useCallback(() => {
        if (!parsed || !tenantId || running) return
        setRunning(true)
        setRunResult(null)
        setRunError(null)

        executeWorkflow(
            parsed.workflow_id,
            tenantId,
            [{ role: 'user', content: 'Hello' }],
            () => {},
            (error) => {
                setRunError(error.message)
                setRunning(false)
            },
            (content) => {
                setRunResult(content || 'Workflow completed successfully.')
                setRunning(false)
            },
        )
    }, [parsed, tenantId, running])

    if (!parsed) {
        return (
            <pre className="text-[11px] font-mono text-brand-main-300 whitespace-pre-wrap break-all">
                {resultJson}
            </pre>
        )
    }

    const needsConfig = parsed.nodes.some((n) => n.status === 'needs_config')

    return (
        <div className="space-y-3">
            {/* Header */}
            <div className="flex items-center justify-between">
                <div>
                    <h4 className="text-sm font-medium text-brand-main-50">{parsed.name}</h4>
                    {parsed.description && (
                        <p className="text-[11px] text-brand-main-400 mt-0.5">{parsed.description}</p>
                    )}
                </div>
                <span
                    className={`px-2 py-0.5 rounded-full text-[10px] font-medium ${
                        needsConfig
                            ? 'bg-warning-surface-strong text-warning'
                            : 'bg-success-surface-strong text-success'
                    }`}
                >
                    {needsConfig ? 'Needs Config' : 'Ready'}
                </span>
            </div>

            {/* React Flow canvas — same nodes as Studio */}
            <div className="rounded-lg border border-brand-main-700/30 bg-brand-main-950/50 overflow-hidden" style={{ height: 300 }}>
                <WorkflowSketch graph={parsed} />
            </div>

            {/* Action buttons */}
            <div className="flex items-center gap-2">
                <Button asChild variant="outline" size="sm" className="h-7 text-[11px]">
                    <Link
                        to="/deployments/studio/$workflowId"
                        params={{ workflowId: parsed.workflow_id }}
                    >
                        <ExternalLink className="w-3 h-3" />
                        Open in Studio
                    </Link>
                </Button>
                <button
                    type="button"
                    onClick={handleRun}
                    disabled={running}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-[11px] font-medium bg-success-surface-strong text-success hover:bg-success-solid/25 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                >
                    <Play className="w-3 h-3" />
                    {running ? 'Running...' : 'Run'}
                </button>
            </div>

            {/* Run result */}
            {runResult && (
                <div className="rounded bg-success-surface border border-success-border px-3 py-2">
                    <div className="text-[10px] uppercase tracking-wider text-success/60 mb-1">Result</div>
                    <pre className="text-[11px] font-mono text-success/80 whitespace-pre-wrap break-all max-h-48 overflow-y-auto">
                        {runResult}
                    </pre>
                </div>
            )}
            {runError && (
                <div className="rounded bg-danger-surface border border-danger-border px-3 py-2">
                    <div className="text-[10px] uppercase tracking-wider text-danger/60 mb-1">Error</div>
                    <pre className="text-[11px] font-mono text-danger/80 whitespace-pre-wrap break-all">
                        {runError}
                    </pre>
                </div>
            )}
        </div>
    )
}
