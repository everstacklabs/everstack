import { Code, ConnectError } from '@everstack/client'
import { useQuery, useMutation, useQueryClient, type UseMutationResult, type UseQueryResult } from '@tanstack/react-query'
import {
    listWorkflows,
    listWorkflowActions,
    getWorkflow,
    createWorkflow,
    updateWorkflow,
    deleteWorkflow,
    getWorkflowVersionHistory,
    getWorkflowAtVersion,
    saveWorkflowDraft,
    publishWorkflow,
    unpublishWorkflow,
    type CreateWorkflowParams,
    type UpdateWorkflowParams,
    type SaveWorkflowDraftParams,
    type ListWorkflowsParams,
    type Workflow,
    type WorkflowVersionEntry,
    type GetWorkflowAtVersionResponse,
    type SaveWorkflowDraftResponse,
    type PublishWorkflowResponse,
    type UnpublishWorkflowResponse,
} from '@/server/workflows'
import type {
    CreateWorkflowResponse,
    UpdateWorkflowResponse,
    DeleteWorkflowResponse,
} from '@everstack/proto/everstack/workflows/v1/workflows_pb'
import { useSession } from '@/hooks/auth/use-auth'

const WORKFLOWS_QUERY_KEY = ['workflows']

// Managed gateway workflows belong to the instance selected by the host.
// The authenticated shell supplies its ID. The session's organizations can
// own multiple instances, and the first one need not own the current host.
export function useWorkflowScope() {
    const { data: session, isLoading, error } = useSession()
    const instanceId = typeof window === 'undefined'
        ? undefined
        : (window as { __env?: { INSTANCE_ID?: string } }).__env?.INSTANCE_ID
    const tenantId = session?.authenticated ? instanceId?.trim() || session.user?.organizations?.[0]?.id || '' : ''
    return { tenantId, isLoading, error }
}

export function useWorkflows(params: Omit<ListWorkflowsParams, 'tenantId'> = {}, enabled = true): UseQueryResult<Workflow[], Error> {
    const { tenantId } = useWorkflowScope()

    return useQuery({
        queryKey: [...WORKFLOWS_QUERY_KEY, tenantId, params],
        queryFn: async () => {
            const response = await listWorkflows({ ...params, tenantId })
            return response.workflows ?? []
        },
        enabled: enabled && !!tenantId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useWorkflow(id: string): UseQueryResult<Workflow, Error> {
    const { tenantId } = useWorkflowScope()

    return useQuery({
        queryKey: [...WORKFLOWS_QUERY_KEY, tenantId, id],
        queryFn: async () => {
            const { workflow } = await getWorkflow(id, tenantId)
            if (!workflow) throw new Error('The gateway did not return a workflow.')
            return workflow
        },
        enabled: !!id && !!tenantId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
        retry: 5,
        retryDelay: (attempt) => Math.min(300 * 2 ** attempt, 3000),
    })
}

export function useCreateWorkflow(): UseMutationResult<CreateWorkflowResponse, Error, Omit<CreateWorkflowParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (params) => createWorkflow({ ...params, tenantId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: WORKFLOWS_QUERY_KEY })
        },
    })
}

export function useUpdateWorkflow(): UseMutationResult<UpdateWorkflowResponse, Error, Omit<UpdateWorkflowParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (params) => updateWorkflow({ ...params, tenantId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: WORKFLOWS_QUERY_KEY })
        },
    })
}

export function useDeleteWorkflow(): UseMutationResult<DeleteWorkflowResponse, Error, string> {
    const queryClient = useQueryClient()
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (id) => deleteWorkflow(id, tenantId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: WORKFLOWS_QUERY_KEY })
        },
    })
}

export function useWorkflowVersionHistory(workflowId: string | null): UseQueryResult<WorkflowVersionEntry[], Error> {
    const { tenantId } = useWorkflowScope()

    return useQuery({
        queryKey: [...WORKFLOWS_QUERY_KEY, tenantId, workflowId, 'versions'],
        queryFn: async () => {
            const response = await getWorkflowVersionHistory(workflowId!, tenantId)
            return response.versions ?? []
        },
        enabled: !!workflowId && !!tenantId,
        staleTime: 30_000,
    })
}

export function useWorkflowAtVersion(
    workflowId: string | null,
    version: number | null,
): UseQueryResult<GetWorkflowAtVersionResponse, Error> {
    const { tenantId } = useWorkflowScope()

    return useQuery({
        queryKey: [...WORKFLOWS_QUERY_KEY, tenantId, workflowId, 'version', version],
        queryFn: () => getWorkflowAtVersion(workflowId!, tenantId, version!),
        enabled: !!workflowId && !!tenantId && version !== null && version >= 1,
        // Legacy published workflows can predate snapshots. Open the draft
        // immediately when that version is absent, but retry transient failures.
        retry: (count, error) => ConnectError.from(error).code !== Code.NotFound && count < 3,
        staleTime: 60_000,
    })
}

export function useSaveWorkflowDraft(): UseMutationResult<SaveWorkflowDraftResponse, Error, Omit<SaveWorkflowDraftParams, 'tenantId'>> {
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (params) => saveWorkflowDraft({ ...params, tenantId }),
        // No query invalidation — draft saves are frequent and don't change list state
    })
}

export function usePublishWorkflow(): UseMutationResult<PublishWorkflowResponse, Error, string> {
    const queryClient = useQueryClient()
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (id) => publishWorkflow(id, tenantId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: WORKFLOWS_QUERY_KEY })
        },
    })
}

export function useUnpublishWorkflow(): UseMutationResult<UnpublishWorkflowResponse, Error, string> {
    const queryClient = useQueryClient()
    const { tenantId } = useWorkflowScope()

    return useMutation({
        mutationFn: (id) => unpublishWorkflow(id, tenantId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: WORKFLOWS_QUERY_KEY })
        },
    })
}

export function useWorkflowActions(enabled = true) {
    const { tenantId } = useWorkflowScope()
    return useQuery({
        queryKey: ['workflow-actions', tenantId],
        queryFn: listWorkflowActions,
        enabled: enabled && !!tenantId,
        staleTime: 60_000,
        retry: false,
    })
}
