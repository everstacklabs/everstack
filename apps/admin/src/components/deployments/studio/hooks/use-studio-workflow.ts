import { useEffect } from 'react'
import { useWorkflow, useWorkflowAtVersion, useWorkflowScope } from '@/hooks/deployments/use-workflows'
import { useStudioStore } from '@/stores/studio-store'
import { openWorkflow } from '../utils/publication'

// A draft can coexist with an enabled published version. Reconstitute both
// on initial load. A refetch must never replace an active editing session.
export function useStudioWorkflow(workflowId: string) {
    const scope = useWorkflowScope()
    const { tenantId } = scope
    const ready = useStudioStore((s) => s.workflowId === workflowId && !!tenantId && s.tenantId === tenantId)
    const { data, error, isLoading, isFetching } = useWorkflow(workflowId)
    const workflow = tenantId && data?.id === workflowId && data.tenantId === tenantId ? data : undefined
    const version = !ready && workflow?.enabled && workflow.version > 0 ? workflow.version : null
    const published = useWorkflowAtVersion(workflowId, version)
    const waiting = !ready && (scope.isLoading || isLoading || isFetching || published.isLoading)

    useEffect(() => {
        if (ready || waiting || !workflow || error) return
        useStudioStore.getState().setWorkflowData(openWorkflow(workflow, published.data?.workflow))
    }, [ready, waiting, workflow, error, published.data])

    // A disabled query or a response for another workspace will never
    // populate the store. Give the user a way to recover once loading ends.
    const loadError = error ?? scope.error ?? (!ready && !waiting && !workflow
        ? new Error(tenantId ? 'This workflow does not match the current workspace.' : 'Could not identify the current workspace.')
        : null)
    return { ready, isLoading: waiting, error: loadError }
}
