import { createFileRoute, Link } from '@tanstack/react-router'
import { useEffect, type ReactNode } from 'react'
import { z } from 'zod'
import { StudioLayout } from '@/components/deployments/studio'
import { useStudioStore } from '@/stores/studio-store'
import { useWorkflow } from '@/hooks/deployments/use-workflows'
import { convertProtoNodesToStudio, convertProtoEdgesToStudio } from '@/components/deployments/studio/utils/convert-workflow'
import { ArrowLeft, TriangleAlert } from 'lucide-react'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QUIET_BUTTON, ToolbarDivider } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

const workflowSearchSchema = z.object({
    version: z.coerce.number().int().positive().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/studio/$workflowId')({
    component: EditWorkflowPage,
    validateSearch: workflowSearchSchema,
})

function EditWorkflowPage() {
    const { workflowId } = Route.useParams()
    const { version: previewVersion } = Route.useSearch()
    const { data: workflow, isLoading, error } = useWorkflow(workflowId)
    const setWorkflowData = useStudioStore((s) => s.setWorkflowData)
    const storeWorkflowId = useStudioStore((s) => s.workflowId)

    // The store is already populated when navigating from a fresh save (toolbar sets it
    // before navigating). Use it directly to avoid a race condition where the backend
    // projection hasn't written the row to the DB yet.
    const storeHasWorkflow = storeWorkflowId === workflowId

    useEffect(() => {
        if (workflow && workflow.id !== storeWorkflowId) {
            const rawNodes = workflow.nodes ?? []
            const nodes = convertProtoNodesToStudio(rawNodes)
            const edges = convertProtoEdgesToStudio(workflow.edges ?? [], rawNodes)
            setWorkflowData({
                id: workflow.id,
                tenantId: workflow.tenantId,
                name: workflow.name,
                description: workflow.description,
                nodes,
                edges,
                viewport: workflow.viewport
                    ? { x: workflow.viewport.x, y: workflow.viewport.y, zoom: workflow.viewport.zoom }
                    : undefined,
                enabled: workflow.enabled ?? true,
                version: workflow.version ?? 1,
            })
        }
    }, [workflow, storeWorkflowId, setWorkflowData])

    if (storeHasWorkflow) {
        return <StudioLayout previewVersion={previewVersion ?? null} />
    }

    if (isLoading) {
        return <EditorFrameSkeleton />
    }

    if (error) {
        return (
            <div className="flex h-full min-h-0 flex-col">
                <EditorRow />
                <ListEmpty
                    icon={TriangleAlert}
                    title="Could not load this workflow"
                    action={
                        <Link to="/deployments/studio" className="text-sm text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
                            Back to workflows
                        </Link>
                    }
                >
                    {error.message}
                </ListEmpty>
            </div>
        )
    }

    return <StudioLayout previewVersion={previewVersion ?? null} />
}

/** The start of the editor's row: the way back to the list renders for real. */
function EditorRow({ children }: { children?: ReactNode }) {
    return (
        <div className="flex w-full shrink-0 items-center gap-1.5 px-3 py-1.5 es-rule-b">
            <Link to="/deployments/studio" className={cn(QUIET_BUTTON, 'focus-visible:ring-inset')}>
                <ArrowLeft />
                Workflows
            </Link>
            <ToolbarDivider />
            {children}
        </div>
    )
}

/**
 * The editor's frame while the workflow loads: its row, the node palette
 * and an empty canvas, so nothing moves when it arrives. Still, no shimmer.
 */
function EditorFrameSkeleton() {
    return (
        <div role="status" aria-label="Loading workflow" className="flex h-full min-h-0 flex-col">
            <EditorRow>
                <SkelBlock className="h-7 w-56" />
                <div className="flex-1" />
                <SkelBlock className="h-7 w-16" />
                <SkelBlock className="h-7 w-20" />
            </EditorRow>
            <div className="flex min-h-0 flex-1 overflow-hidden">
                <div className="flex w-[340px] shrink-0 flex-col gap-5 border-r border-[var(--es-edge)] px-4 py-4 max-md:hidden">
                    <SkelBlock className="h-8 w-full" />
                    {[0, 1, 2].map((group) => (
                        <div key={group} className="space-y-3">
                            <SkelLine className="h-2 w-20 opacity-70" />
                            <SkelLine className="w-40" />
                            <SkelLine className="w-32" />
                            <SkelLine className="w-36" />
                        </div>
                    ))}
                </div>
                <div className="relative flex-1 es-canvas-dots" />
            </div>
        </div>
    )
}
