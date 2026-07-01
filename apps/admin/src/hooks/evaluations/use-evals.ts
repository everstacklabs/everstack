import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    listEvalRuns,
    getEvalRun,
    createEvalRun,
    cancelEvalRun,
    deleteEvalRun,
    retryEvalRun,
    getEvalRunItems,
    getEvalRunSummary,
    compareEvalRuns,
    setBaseline,
    listEvalSchedules,
    createEvalSchedule,
    updateEvalSchedule,
    deleteEvalSchedule,
    type CreateEvalRunParams,
    type CreateEvalScheduleParams,
    type UpdateEvalScheduleParams,
    type EvalRun,
    type EvalRunItem,
    type EvalSchedule,
} from '@/server/evals'
import type { GetEvalRunSummaryResponse, CompareEvalRunsResponse } from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import { useSession } from '@/hooks/auth'

const EVAL_RUNS_KEY = ['eval-runs']
const EVAL_RUN_ITEMS_KEY = ['eval-run-items']
const EVAL_RUN_SUMMARY_KEY = ['eval-run-summary']
const EVAL_SCHEDULES_KEY = ['eval-schedules']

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
    const query = useQuery({
        queryKey: [...EVAL_RUNS_KEY, 'detail', orgId, runId],
        queryFn: async () => {
            const response = await getEvalRun(runId, orgId)
            return response.evalRun
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 2_000,
        refetchInterval: (query) => {
            const status = (query.state.data as any)?.status?.toLowerCase()
            if (status === 'pending' || status === 'running') return 3_000
            return false
        },
    })
    return query
}

export function useEvalRunItems(runId: string, isActive = false, limit = 100): UseQueryResult<EvalRunItem[], Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUN_ITEMS_KEY, orgId, runId, limit],
        queryFn: async () => {
            const response = await getEvalRunItems({ tenantId: orgId, runId, limit })
            return response.items ?? []
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 2_000,
        refetchInterval: isActive ? 3_000 : false,
    })
}

export function useEvalRunSummary(runId: string, isActive = false): UseQueryResult<GetEvalRunSummaryResponse | undefined, Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_RUN_SUMMARY_KEY, orgId, runId],
        queryFn: async () => {
            return await getEvalRunSummary(runId, orgId)
        },
        enabled: !!runId && !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 2_000,
        refetchInterval: isActive ? 5_000 : false,
    })
}

export function useCreateEvalRun(): UseMutationResult<unknown, Error, Omit<CreateEvalRunParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (params) => createEvalRun({ ...params, tenantId: orgId }),
        onSuccess: async (data, variables) => {
            const created = (data as any)?.evalRun
            if (created && orgId) {
                const baseRun = {
                    ...created,
                    datasetId: created.datasetId || variables.datasetId,
                    name: created.name || variables.name,
                    status: created.status || 'pending',
                    createdAt: created.createdAt || new Date().toISOString(),
                }

                const updateList = (key: unknown[]) => {
                    queryClient.setQueryData(key, (existing: any[] | undefined) => {
                        const list = existing ? [...existing] : []
                        if (!list.some((r) => r.id === baseRun.id)) {
                            list.unshift(baseRun)
                        }
                        return list
                    })
                }

                updateList([...EVAL_RUNS_KEY, orgId, undefined])
                updateList([...EVAL_RUNS_KEY, orgId, variables.datasetId])
            }

            await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
            setTimeout(() => {
                queryClient.refetchQueries({ queryKey: EVAL_RUNS_KEY })
            }, 750)
        },
    })
}

export function useCancelEvalRun(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (id: string) => cancelEvalRun(id, orgId),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
        },
    })
}

export function useDeleteEvalRun(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (id: string) => deleteEvalRun(id, orgId),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
        },
    })
}

export function useRetryEvalRun(): UseMutationResult<
    unknown,
    Error,
    { id: string; retryAll: boolean }
> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: ({ id, retryAll }) => retryEvalRun(id, orgId, retryAll),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
            await queryClient.invalidateQueries({ queryKey: EVAL_RUN_ITEMS_KEY })
            await queryClient.invalidateQueries({ queryKey: EVAL_RUN_SUMMARY_KEY })
        },
    })
}

export function useCompareEvalRuns(
    runIds: string[],
): UseQueryResult<CompareEvalRunsResponse, Error> {
    const orgId = useOrganizationId()
    // Sort so the cache key is order-independent (A,B and B,A are one fetch).
    const key = [...runIds].sort().join(',')
    return useQuery({
        queryKey: [...EVAL_RUNS_KEY, 'compare', orgId, key],
        queryFn: () => compareEvalRuns({ tenantId: orgId, runIds }),
        enabled: !!orgId && runIds.length >= 2,
        refetchOnWindowFocus: false,
        staleTime: 5_000,
    })
}

// ─── Baseline ────────────────────────────────────────────────────────

export function useSetBaseline(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (runId: string) => setBaseline(runId, orgId),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
        },
    })
}

// ─── Eval Schedules ──────────────────────────────────────────────────

export function useEvalSchedules(datasetId?: string): UseQueryResult<EvalSchedule[], Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...EVAL_SCHEDULES_KEY, orgId, datasetId],
        queryFn: async () => {
            const response = await listEvalSchedules({ tenantId: orgId, datasetId })
            return response.schedules ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 15_000,
        refetchInterval: 60_000,
    })
}

export function useCreateEvalSchedule(): UseMutationResult<unknown, Error, Omit<CreateEvalScheduleParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (params) => createEvalSchedule({ ...params, tenantId: orgId }),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
        },
    })
}

export function useUpdateEvalSchedule(): UseMutationResult<unknown, Error, Omit<UpdateEvalScheduleParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (params) => updateEvalSchedule({ ...params, tenantId: orgId }),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
        },
    })
}

export function useDeleteEvalSchedule(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (id: string) => deleteEvalSchedule(id, orgId),
        onSuccess: async () => {
            await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
        },
    })
}
