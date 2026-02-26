import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    listEvalRuns,
    getEvalRun,
    createEvalRun,
    cancelEvalRun,
    getEvalRunItems,
    getEvalRunSummary,
    type CreateEvalRunParams,
    type EvalRun,
    type EvalRunItem,
} from '@/server/evals'
import type { GetEvalRunSummaryResponse } from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import { useSession } from '@/hooks/auth'

const EVAL_RUNS_KEY = ['eval-runs']
const EVAL_RUN_ITEMS_KEY = ['eval-run-items']
const EVAL_RUN_SUMMARY_KEY = ['eval-run-summary']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

export function useEvalRuns(datasetId?: string): UseQueryResult<EvalRun[], Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUNS_KEY, orgId, datasetId],
        queryFn: async () => {
            const response = await listEvalRuns({ tenantId: orgId, datasetId })
            return response.evalRuns ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 15_000,
        refetchInterval: 30_000,
    })
}

export function useEvalRun(runId: string): UseQueryResult<EvalRun | undefined, Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUNS_KEY, 'detail', orgId, runId],
        queryFn: async () => {
            const response = await getEvalRun(runId, orgId)
            return response.evalRun
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 10_000,
        refetchInterval: 15_000,
    })
}

export function useEvalRunItems(runId: string, limit = 100): UseQueryResult<EvalRunItem[], Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUN_ITEMS_KEY, orgId, runId, limit],
        queryFn: async () => {
            const response = await getEvalRunItems({ tenantId: orgId, runId, limit })
            return response.items ?? []
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 10_000,
        refetchInterval: 15_000,
    })
}

export function useEvalRunSummary(runId: string): UseQueryResult<GetEvalRunSummaryResponse | undefined, Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUN_SUMMARY_KEY, orgId, runId],
        queryFn: async () => {
            return await getEvalRunSummary(runId, orgId)
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 10_000,
    })
}

export function useCreateEvalRun(): UseMutationResult<unknown, Error, Omit<CreateEvalRunParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (params) => createEvalRun({ ...params, tenantId: orgId }),
        onSuccess: () => queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY }),
    })
}

export function useCancelEvalRun(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (id: string) => cancelEvalRun(id, orgId),
        onSuccess: () => queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY }),
    })
}
