import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    listStorageConfigs,
    configureStorage,
    deleteStorageConfig,
    getStorageUsage,
    type ConfigureStorageParams,
    type StorageConfig,
} from '@/server/storage'
import { useSession } from '@/hooks/auth'

const STORAGE_CONFIGS_KEY = ['storage-configs']
const STORAGE_USAGE_KEY = ['storage-usage']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

export function useStorageConfigs(): UseQueryResult<StorageConfig[], Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...STORAGE_CONFIGS_KEY, orgId],
        queryFn: async () => {
            const response = await listStorageConfigs({ tenantId: orgId })
            return response.configs ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 30_000,
    })
}

export function useStorageUsage(): UseQueryResult<{ bytesUsed: bigint; bytesQuota: bigint; objectCount: number }, Error> {
    const orgId = useOrganizationId()
    return useQuery({
        queryKey: [...STORAGE_USAGE_KEY, orgId],
        queryFn: async () => {
            const response = await getStorageUsage(orgId)
            return {
                bytesUsed: BigInt(response.usage?.totalBytes ?? 0),
                bytesQuota: BigInt(response.usage?.quotaBytes ?? 0),
                objectCount: Number(response.usage?.objectCount ?? 0),
            }
        },
        enabled: !!orgId,
        refetchOnWindowFocus: false,
        staleTime: 60_000,
    })
}

export function useConfigureStorage(): UseMutationResult<unknown, Error, Omit<ConfigureStorageParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (params) => configureStorage({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: STORAGE_CONFIGS_KEY })
            queryClient.invalidateQueries({ queryKey: STORAGE_USAGE_KEY })
        },
    })
}

export function useDeleteStorageConfig(): UseMutationResult<unknown, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()
    return useMutation({
        mutationFn: (id: string) => deleteStorageConfig(id, orgId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: STORAGE_CONFIGS_KEY })
            queryClient.invalidateQueries({ queryKey: STORAGE_USAGE_KEY })
        },
    })
}
