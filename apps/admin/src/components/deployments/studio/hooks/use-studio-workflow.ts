import { useEffect } from 'react'
import { useWorkflow, useWorkflowAtVersion } from '@/hooks/deployments/use-workflows'
import { useSession } from '@/hooks/auth/use-auth'
import { useStudioStore } from '@/stores/studio-store'
import { openWorkflow } from '../utils/publication'

// A draft can coexist with an enabled published version. Reconstitute both
// on initial load. A refetch must never replace an active editing session.
export function useStudioWorkflow(workflowId: string) {
    const { data: session } = useSession()
    const tenant = session?.user?.organizations?.[0]?.id
    const ready = useStudioStore((s) => s.workflowId === workflowId && !!tenant && s.tenantId === tenant)
    const { data, error, isLoading, isFetching } = useWorkflow(workflowId)
    const workflow = data?.id === workflowId && data.tenantId === tenant ? data : undefined
    const version = !ready && workflow?.enabled && workflow.version > 0 ? workflow.version : null
    const published = useWorkflowAtVersion(workflowId, version)
    const waiting = !ready && (isLoading || isFetching || published.isLoading)

    useEffect(() => {
        if (ready || waiting || !workflow || error) return
        useStudioStore.getState().setWorkflowData(openWorkflow(workflow, published.data?.workflow))
    }, [ready, waiting, workflow, error, published.data])

    return { ready, isLoading: waiting, error }
}
