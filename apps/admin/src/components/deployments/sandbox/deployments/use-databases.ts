import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { changeDatabase, databasesEnabled, listDatabases, type DatabaseCatalog } from '@/server/app-services'

export const databaseKey = () => ['app-databases', getApiBaseUrl(), getActiveOrgId()] as const

export function useDatabasesEnabled(enabled = true, { watch = false } = {}) {
  const strict = useHostingRedesign()
  return useQuery({
    queryKey: [...databaseKey(), 'capabilities', strict],
    enabled,
    queryFn: ({ signal }) => databasesEnabled(signal, strict),
    retry: false,
    staleTime: 60_000,
    ...(watch && { refetchInterval: 30_000 }),
  })
}

export function useDatabases(enabled = true, { live = true, select }: {
  live?: boolean
  select?: (catalog: DatabaseCatalog) => DatabaseCatalog
} = {}) {
  return useQuery({
    queryKey: databaseKey(),
    enabled, select,
    queryFn: ({ signal }) => listDatabases(signal),
    retry: false,
    gcTime: 0,
    refetchInterval: !live ? false : ({ state }) => state.data?.services.some(({ status }) =>
      ['provisioning', 'suspending', 'retiring', 'purging'].includes(status)) ? 2500 : 20_000,
  })
}

export function useDatabaseChange() {
  const cache = useQueryClient()
  return useMutation({
    mutationFn: changeDatabase,
    retry: false,
    // Complete the inline link action before a full catalog can unmount
    // the creator when its last available slot has just been used.
    onSettled: () => { void cache.invalidateQueries({ queryKey: databaseKey(), exact: true }) },
  })
}
