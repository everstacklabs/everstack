import {
  useQuery,
  useMutation,
  useQueryClient,
  type UseQueryResult,
  type UseMutationResult,
} from '@tanstack/react-query'
import {
  listQueues,
  getQueue,
  createQueue,
  deleteQueue,
  updateQueue,
  getNextItem,
  skipItem,
  type UpdateQueueParams,
  type CreateQueueResponse,
  QueueStatus,
  type QueueItemStatus,
  listQueueItems,
  getQueueStats,
  addItemToQueue,
  addItemsToQueueBatch,
  submitAnnotation,
  populateFromTraces,
  type CreateQueueParams,
  type AddItemToQueueParams,
  type SubmitAnnotationParams,
  type PopulateFromTracesParams,
  type AnnotationQueue,
  type QueueStats,
} from '@/server/annotations'
import { Code, ConnectError } from '@everstack/client'
import { useOrganizationId } from './use-evaluation-org'

const QUEUES_KEY = ['annotation-queues']
const QUEUE_ITEMS_KEY = ['annotation-queue-items']
const NEXT_ITEM_KEY = ['review-item']
const QUEUE_STATS_KEY = ['annotation-queue-stats']

// Keep the same measure first for both one-row and batch review without
// mutating the organization-wide cached list.
export function activeReviewQueues(
  queues: AnnotationQueue[] = [],
  scorerId = '',
) {
  const active = queues.filter((q) => q.status === QueueStatus.ACTIVE)
  if (!scorerId) return active
  return active.sort(
    (a, b) =>
      Number(b.scoreConfigIds.includes(scorerId)) -
      Number(a.scoreConfigIds.includes(scorerId)),
  )
}

export function useAnnotationQueues(
  enabled = true,
): UseQueryResult<AnnotationQueue[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...QUEUES_KEY, orgId],
    queryFn: async () => {
      const result: AnnotationQueue[] = []
      for (;;) {
        const page = await listQueues({
          tenantId: orgId,
          limit: 100,
          offset: result.length,
        })
        result.push(...page.queues)
        if (!page.queues.length || result.length >= page.total) return result
      }
    },
    enabled: enabled && !!orgId,
    retry: false,
    refetchInterval: 30_000,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export function useAnnotationQueue(
  queueId: string,
): UseQueryResult<AnnotationQueue | undefined, Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...QUEUES_KEY, 'detail', orgId, queueId],
    queryFn: async () => {
      const response = await getQueue(queueId, orgId)
      return response.queue
    },
    enabled: !!queueId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export function useQueueItems(
  queueId: string,
  params: {
    status?: QueueItemStatus
    itemId?: string
    limit?: number
    offset?: number
  } = {},
) {
  const tenantId = useOrganizationId()
  return useQuery({
    queryKey: [...QUEUE_ITEMS_KEY, tenantId, queueId, params],
    queryFn: () => listQueueItems({ tenantId, queueId, limit: 50, ...params }),
    enabled: !!queueId && !!tenantId,
    refetchOnWindowFocus: false,
    staleTime: 5000,
  })
}

export function useNextReviewItem(queueId: string, enabled: boolean) {
  const tenantId = useOrganizationId()
  return useQuery({
    queryKey: [...NEXT_ITEM_KEY, tenantId, queueId],
    enabled: enabled && !!tenantId && !!queueId,
    refetchOnWindowFocus: false,
    retry: false,
    queryFn: async () => {
      try {
        return (await getNextItem({ tenantId, queueId })).item ?? null
      } catch (err) {
        if (ConnectError.from(err).code === Code.NotFound) return null
        throw err
      }
    },
  })
}

function useRefreshQueues() {
  const client = useQueryClient()
  return () =>
    Promise.all(
      [
        QUEUES_KEY,
        QUEUE_ITEMS_KEY,
        QUEUE_STATS_KEY,
        NEXT_ITEM_KEY,
        ['score-evidence'],
        ['quality-reviews'],
      ].map((key) => client.invalidateQueries({ queryKey: key })),
    )
}

export function useUpdateQueue() {
  const tenantId = useOrganizationId()
  const refresh = useRefreshQueues()
  return useMutation({
    mutationFn: (params: Omit<UpdateQueueParams, 'tenantId'>) =>
      updateQueue({ ...params, tenantId }),
    onSuccess: refresh,
  })
}

export function useSkipReviewItem() {
  const tenantId = useOrganizationId()
  const refresh = useRefreshQueues()
  return useMutation({
    mutationFn: (itemId: string) => skipItem({ itemId, tenantId }),
    onSuccess: refresh,
  })
}

export function useQueueStats(
  queueId: string,
): UseQueryResult<QueueStats | undefined, Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...QUEUE_STATS_KEY, orgId, queueId],
    queryFn: async () => {
      const response = await getQueueStats(queueId, orgId)
      return response.stats
    },
    enabled: !!queueId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 15_000,
  })
}

export function useCreateQueue(): UseMutationResult<
  CreateQueueResponse,
  Error,
  Omit<CreateQueueParams, 'tenantId'>
> {
  const refresh = useRefreshQueues()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => createQueue({ ...params, tenantId: orgId }),
    onSuccess: refresh,
  })
}

export function useDeleteQueue(): UseMutationResult<unknown, Error, string> {
  const refresh = useRefreshQueues()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteQueue(id, orgId),
    onSuccess: refresh,
  })
}

export function useAddItemToQueue(): UseMutationResult<
  Awaited<ReturnType<typeof addItemToQueue>>,
  Error,
  Omit<AddItemToQueueParams, 'tenantId'>
> {
  const refresh = useRefreshQueues()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => addItemToQueue({ ...params, tenantId: orgId }),
    onSuccess: refresh,
  })
}

export function useSubmitAnnotation(): UseMutationResult<
  unknown,
  Error,
  Omit<SubmitAnnotationParams, 'tenantId'>
> {
  const refresh = useRefreshQueues()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => submitAnnotation({ ...params, tenantId: orgId }),
    onSuccess: refresh,
  })
}

export function usePopulateFromTraces() {
  const refresh = useRefreshQueues()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Omit<PopulateFromTracesParams, 'tenantId'>) =>
      populateFromTraces({ ...params, tenantId: orgId }),
    onSuccess: refresh,
  })
}

export type QualitySelection =
  | { comparisonId: string; scorerId?: string }
  | { trafficRuleId: string; scorerId: string; days: number }
type Source =
  | { evalRunId: string; zeroScores: boolean }
  | { datasetId: string }
  | QualitySelection
export function usePopulateFromSource() {
  const refresh = useRefreshQueues()
  const tenantId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Source & { queueId: string; maxItems: number }) =>
      addItemsToQueueBatch({ ...params, tenantId }),
    onSuccess: refresh,
  })
}
