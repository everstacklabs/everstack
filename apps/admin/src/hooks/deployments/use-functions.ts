import { useQuery, useQueries, useMutation, useQueryClient, type UseMutationResult, type UseQueryResult } from '@tanstack/react-query'
import {
    listFunctions,
    getFunction,
    createFunction,
    updateFunction,
    deleteFunction,
    getIsolationStatus,
    invokeFunction,
    listFunctionExecutions,
    getFunctionExecution,
    type FunctionRun,
    type InvokeResult,
    type JsonObject,
    type CreateFunctionParams,
    type UpdateFunctionParams,
    type ListFunctionsParams,
    type Function,
    type GetIsolationStatusResponse,
} from '@/server/functions'
import type {
    CreateFunctionResponse,
    UpdateFunctionResponse,
    DeleteFunctionResponse,
} from '@everstack/proto/everstack/functions/v1/functions_pb'
import { useSession } from '@/hooks/auth/use-auth'

const FUNCTIONS_QUERY_KEY = ['functions']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

export function useFunctions(params: Omit<ListFunctionsParams, 'tenantId'> = {}): UseQueryResult<Function[], Error> {
    const orgId = useOrganizationId()
    const { limit, offset } = params

    return useQuery({
        queryKey: [...FUNCTIONS_QUERY_KEY, orgId, limit ?? null, offset ?? null],
        queryFn: async () => {
            const response = await listFunctions({ ...params, tenantId: orgId })
            return response.functions ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useFunction(id: string): UseQueryResult<Function | undefined, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...FUNCTIONS_QUERY_KEY, orgId, id],
        queryFn: async () => {
            if (!id) return undefined
            const response = await getFunction(id, orgId)
            return response.function
        },
        enabled: !!id && !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useCreateFunction(): UseMutationResult<CreateFunctionResponse, Error, Omit<CreateFunctionParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => createFunction({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: FUNCTIONS_QUERY_KEY })
        },
    })
}

export function useUpdateFunction(): UseMutationResult<UpdateFunctionResponse, Error, Omit<UpdateFunctionParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => updateFunction({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: FUNCTIONS_QUERY_KEY })
        },
    })
}

export function useDeleteFunction(): UseMutationResult<DeleteFunctionResponse, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (id) => deleteFunction(id, orgId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: FUNCTIONS_QUERY_KEY })
        },
    })
}

const ISOLATION_STATUS_QUERY_KEY = ['isolation-status']

export function useIsolationStatus(): UseQueryResult<GetIsolationStatusResponse, Error> {
    return useQuery({
        queryKey: ISOLATION_STATUS_QUERY_KEY,
        queryFn: () => getIsolationStatus(),
        staleTime: 30_000, // 30 seconds
        refetchOnWindowFocus: false,
    })
}

// ─── Runs ───────────────────────────────────────────────────────────

/** How many recent runs each row shows as ticks, and the page size asked for. */
export const RUNS_PER_FUNCTION = 20

const RUNS_QUERY_KEY = [...FUNCTIONS_QUERY_KEY, 'runs']

/**
 * The last runs of every listed function, one ListFunctionExecutions call
 * each (no list-level run state exists yet). Returned in the order of `ids`;
 * an entry is undefined while its call is in flight, and `error` is set when
 * that function's history could not be read.
 */
export function useFunctionsRuns(ids: string[]): { runs: (FunctionRun[] | undefined)[]; errors: (Error | null)[]; settled: boolean } {
    const orgId = useOrganizationId()
    const results = useQueries({
        queries: ids.map((id) => ({
            queryKey: [...RUNS_QUERY_KEY, orgId, id],
            queryFn: () => listFunctionExecutions(id, RUNS_PER_FUNCTION),
            enabled: !!orgId && !!id,
            staleTime: 15_000,
            refetchOnWindowFocus: true,
            retry: 1,
        })),
    })
    return {
        runs: results.map((r) => r.data),
        errors: results.map((r) => (r.error as Error | null) ?? null),
        settled: results.every((r) => !r.isPending || r.isError),
    }
}

/**
 * One stored run, read only when someone asks to review its input. Reading
 * it never calls the function.
 */
export function useFunctionRun(id: string | undefined): UseQueryResult<FunctionRun, Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...RUNS_QUERY_KEY, orgId, 'detail', id],
        queryFn: () => getFunctionExecution(id!),
        enabled: !!orgId && !!id,
        staleTime: 5 * 60_000,
        retry: false,
    })
}

/**
 * Calls the function for real. Always a mutation, so nothing (a refetch, a
 * focus, a remount) can fire it: only an explicit Run does. The run lands in
 * that function's history, which is refreshed after.
 */
export function useInvokeFunction(): UseMutationResult<InvokeResult, Error, { id: string; input: JsonObject }> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: ({ id, input }) => invokeFunction(id, input),
        onSettled: (_data, _error, { id }) => {
            queryClient.invalidateQueries({ queryKey: [...RUNS_QUERY_KEY, orgId, id] })
        },
    })
}
