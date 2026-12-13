import {
  useQuery,
  useMutation,
  useQueryClient,
  type UseQueryResult,
  type UseMutationResult,
} from '@tanstack/react-query'
import {
  listPlaygrounds,
  getPlayground,
  createPlayground,
  updatePlayground,
  deletePlayground,
  type Playground,
  type PlaygroundConfig,
} from '@/server/playgrounds'
import { useOrganizationId } from './use-evaluation-org'

const PLAYGROUNDS_KEY = ['playgrounds']

export function usePlaygrounds(): UseQueryResult<Playground[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...PLAYGROUNDS_KEY, orgId],
    queryFn: () => listPlaygrounds({ tenantId: orgId }),
    enabled: !!orgId,
    refetchOnWindowFocus: false,
  })
}

export function usePlayground(
  id: string,
): UseQueryResult<Playground | undefined, Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...PLAYGROUNDS_KEY, 'detail', orgId, id],
    queryFn: () => getPlayground(id, orgId),
    enabled: !!id && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
  })
}

export function useCreatePlayground(): UseMutationResult<
  Playground | undefined,
  Error,
  { name: string; config: PlaygroundConfig }
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => createPlayground({ ...params, tenantId: orgId }),
    onSuccess: (created) => {
      if (created)
        queryClient.setQueryData(
          [...PLAYGROUNDS_KEY, 'detail', orgId, created.id],
          created,
        )
      queryClient.invalidateQueries({ queryKey: [...PLAYGROUNDS_KEY, orgId] })
    },
  })
}

export function useUpdatePlayground(
  id: string,
): UseMutationResult<
  Playground | undefined,
  Error,
  { id: string; name?: string; config?: PlaygroundConfig }
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    scope: { id: 'playground/' + orgId + '/' + id },
    mutationFn: async (params) => {
      const saved = await updatePlayground({ ...params, tenantId: orgId })
      if (!saved) throw new Error('Playground was not saved')
      return saved
    },
    onSuccess: (saved) => {
      queryClient.setQueryData([...PLAYGROUNDS_KEY, 'detail', orgId, id], saved)
      queryClient.invalidateQueries({ queryKey: [...PLAYGROUNDS_KEY, orgId] })
    },
  })
}

export function useDeletePlayground(): UseMutationResult<
  boolean,
  Error,
  string
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deletePlayground(id, orgId),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: PLAYGROUNDS_KEY })
    },
  })
}
