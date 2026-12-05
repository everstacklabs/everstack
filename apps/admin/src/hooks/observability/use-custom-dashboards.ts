import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from '@tanstack/react-query'
import { Code, ConnectError } from '@everstack/client'
import { isFeatureGateError } from '@/lib/feature-gate-error'
import {
  createCustomDashboard,
  deleteCustomDashboard,
  getCustomDashboard,
  listCustomDashboards,
  updateCustomDashboard,
  type CreateCustomDashboardParams,
  type CustomDashboard,
  type CustomDashboardList,
  type UpdateCustomDashboardParams,
} from '@/server/observability'

/**
 * Not "metrics-" prefixed on purpose: the Metrics page's Refresh invalidates
 * every "metrics-*" key, and dashboard definitions do not change with time.
 */
const DASHBOARDS_KEY = ['custom-dashboards'] as const
const listKey = [...DASHBOARDS_KEY, 'list'] as const
const detailKey = (id: string) => [...DASHBOARDS_KEY, 'detail', id] as const

/** NotFound and PermissionDenied will not change on retry. */
export function isDashboardGone(err: unknown): boolean {
  return (
    err instanceof ConnectError &&
    (err.code === Code.NotFound || err.code === Code.PermissionDenied)
  )
}

function retryUnlessGone(failureCount: number, err: Error): boolean {
  return !isDashboardGone(err) && failureCount < 2
}

/** The caller's dashboards and whether its plan lets it create and change them. */
export function useCustomDashboards(): UseQueryResult<CustomDashboardList, Error> {
  return useQuery({
    queryKey: listKey,
    queryFn: listCustomDashboards,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    retry: retryUnlessGone,
  })
}

export function useCustomDashboard(
  id: string | undefined,
): UseQueryResult<CustomDashboard | undefined, Error> {
  return useQuery({
    queryKey: detailKey(id ?? ''),
    queryFn: () => getCustomDashboard(id!),
    enabled: !!id,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
    retry: retryUnlessGone,
  })
}

export function useCreateCustomDashboard(): UseMutationResult<
  CustomDashboard | undefined,
  Error,
  CreateCustomDashboardParams
> {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: createCustomDashboard,
    onSuccess: (dashboard) => {
      if (dashboard) queryClient.setQueryData(detailKey(dashboard.id), dashboard)
      void queryClient.invalidateQueries({ queryKey: listKey })
    },
    onError: (err) => refreshAfterGateRefusal(queryClient, err),
  })
}

export function useUpdateCustomDashboard(): UseMutationResult<
  CustomDashboard | undefined,
  Error,
  UpdateCustomDashboardParams
> {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: updateCustomDashboard,
    onSuccess: (dashboard, params) => {
      if (dashboard) queryClient.setQueryData(detailKey(params.id), dashboard)
      else void queryClient.invalidateQueries({ queryKey: detailKey(params.id) })
      void queryClient.invalidateQueries({ queryKey: listKey })
    },
    onError: (err) => refreshAfterGateRefusal(queryClient, err),
  })
}

/**
 * A plan refusal means can_create is stale (the plan changed since the list
 * loaded); refetch it so the editor controls go away with the prompt.
 */
function refreshAfterGateRefusal(queryClient: ReturnType<typeof useQueryClient>, err: unknown) {
  if (isFeatureGateError(err)) void queryClient.invalidateQueries({ queryKey: listKey })
}

export function useDeleteCustomDashboard(): UseMutationResult<void, Error, string> {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: deleteCustomDashboard,
    // The detail query is left for the caller to drop with
    // useForgetCustomDashboard after it has navigated away; dropping it while
    // the view is mounted would refetch a dashboard that is gone.
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: listKey })
    },
  })
}

/**
 * Drops a dashboard the caller can no longer read: after a delete, or after a
 * workspace admin unshares someone else's dashboard.
 */
export function useForgetCustomDashboard(): (id: string) => void {
  const queryClient = useQueryClient()
  return (id: string) => {
    queryClient.removeQueries({ queryKey: detailKey(id) })
    void queryClient.invalidateQueries({ queryKey: listKey })
  }
}
