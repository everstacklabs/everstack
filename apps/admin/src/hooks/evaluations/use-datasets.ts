import {
  useQuery,
  useMutation,
  useQueryClient,
  type UseQueryResult,
  type UseMutationResult,
} from '@tanstack/react-query'
import {
  listDatasetVersions,
  createDatasetVersion,
  generateDatasetItems,
  generateRedTeamDataset,
  updateDatasetItem,
  listDatasets,
  getDataset,
  createDataset,
  updateDataset,
  deleteDataset,
  listDatasetItems,
  createDatasetItem,
  createDatasetItemBatch,
  deleteDatasetItem,
  type CreateDatasetParams,
  type UpdateDatasetParams,
  type CreateDatasetItemParams,
  type CreateDatasetItemBatchParams,
  type Dataset,
  type DatasetItem,
} from '@/server/datasets'
import { useOrganizationId } from './use-evaluation-org'

const DATASETS_KEY = ['datasets']
const DATASET_ITEMS_KEY = ['dataset-items']

export function useDatasets(): UseQueryResult<Dataset[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...DATASETS_KEY, orgId],
    queryFn: async () => {
      const response = await listDatasets({ tenantId: orgId })
      return response.datasets ?? []
    },
    enabled: !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export function useDataset(
  datasetId: string,
): UseQueryResult<Dataset | undefined, Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...DATASETS_KEY, 'detail', orgId, datasetId],
    queryFn: async () => {
      const response = await getDataset(datasetId, orgId)
      return response.dataset
    },
    enabled: !!datasetId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export function useDatasetItems(
  datasetId: string,
  limit = 100,
): UseQueryResult<DatasetItem[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...DATASET_ITEMS_KEY, orgId, datasetId, limit],
    queryFn: async () => {
      const response = await listDatasetItems({
        tenantId: orgId,
        datasetId,
        limit,
        status: 'active',
      })
      return response.items ?? []
    },
    enabled: !!datasetId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 15_000,
  })
}

export function useCreateDataset() {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Omit<CreateDatasetParams, 'tenantId'>) =>
      createDataset({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useUpdateDataset(): UseMutationResult<
  unknown,
  Error,
  Omit<UpdateDatasetParams, 'tenantId'>
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => updateDataset({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useDeleteDataset(): UseMutationResult<unknown, Error, string> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteDataset(id, orgId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useCreateDatasetItem(): UseMutationResult<
  unknown,
  Error,
  Omit<CreateDatasetItemParams, 'tenantId'>
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => createDatasetItem({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASET_ITEMS_KEY })
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useCreateDatasetItemBatch(): UseMutationResult<
  unknown,
  Error,
  Omit<CreateDatasetItemBatchParams, 'tenantId'>
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) =>
      createDatasetItemBatch({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASET_ITEMS_KEY })
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useDeleteDatasetItem(): UseMutationResult<
  unknown,
  Error,
  string
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteDatasetItem(id, orgId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: DATASET_ITEMS_KEY })
      await queryClient.invalidateQueries({ queryKey: DATASETS_KEY })
    },
  })
}

export function useDatasetVersions(datasetId: string) {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: ['dataset-versions', orgId, datasetId],
    queryFn: () => listDatasetVersions(datasetId),
    enabled: !!orgId && !!datasetId,
  })
}

export function useCreateDatasetVersion() {
  const orgId = useOrganizationId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: createDatasetVersion,
    onSuccess: (version) =>
      client.invalidateQueries({
        queryKey: ['dataset-versions', orgId, version.datasetId],
      }),
  })
}

export function useGenerateExamples() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (
      params:
        | Parameters<typeof generateDatasetItems>[0]
        | Parameters<typeof generateRedTeamDataset>[0],
    ) => {
      const result =
        'categories' in params
          ? await generateRedTeamDataset(params)
          : await generateDatasetItems(params)
      return result.itemsCreated
    },
    onSettled: () =>
      Promise.all(
        [DATASETS_KEY, DATASET_ITEMS_KEY].map((queryKey) =>
          client.invalidateQueries({ queryKey }),
        ),
      ),
  })
}

export function useEditDatasetItem() {
  const tenantId = useOrganizationId()
  const client = useQueryClient()
  return useMutation({
    mutationFn: (
      params: Omit<Parameters<typeof updateDatasetItem>[0], 'tenantId'>,
    ) => updateDatasetItem({ ...params, tenantId }),
    onSuccess: () => client.invalidateQueries({ queryKey: DATASET_ITEMS_KEY }),
  })
}

export function useExamplePage(
  datasetId: string,
  datasetVersionId: string,
  search: string,
  offset: number,
  limit = 25,
) {
  const tenantId = useOrganizationId()
  return useQuery({
    queryKey: [
      ...DATASET_ITEMS_KEY,
      tenantId,
      datasetId,
      'page',
      datasetVersionId,
      search,
      offset,
      limit,
    ],
    queryFn: () =>
      listDatasetItems({
        tenantId,
        datasetId,
        datasetVersionId,
        search,
        status: 'active',
        offset,
        limit,
      }),
    enabled: !!datasetId && !!tenantId,
  })
}
