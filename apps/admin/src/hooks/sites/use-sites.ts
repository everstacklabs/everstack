import {
    useMutation,
    useQuery,
    useQueryClient,
    type UseMutationResult,
    type UseQueryResult,
} from '@tanstack/react-query'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import {
    deleteSite,
    getHostingCapabilities,
    getSite,
    listAllSites,
    updateSite,
    type HostingCapabilities,
    type Site,
    type UpdateSiteParams,
} from '@/server/sites'

// evs.run hosted sites. Tenant-scoped resources: no session/org arg
// needed; the client authenticates via the session cookie and the
// server scopes by the authenticated tenant.

export const sitesKey = () => ['sites', getApiBaseUrl(), getActiveOrgId()] as const

/**
 * Whether this deployment has hosting configured at all. Answers even when
 * hosting is off, so the UI can distinguish "switched off here" from "the
 * request failed". A gateway rollout can enable hosting during a session.
 */
export function useHostingCapabilities(enabled = true): UseQueryResult<
    HostingCapabilities,
    Error
> {
    return useQuery({
        queryKey: [...sitesKey(), 'capabilities'],
        enabled,
        queryFn: ({ signal }) => getHostingCapabilities(signal),
        networkMode: 'always',
        refetchOnWindowFocus: false,
        staleTime: 30_000,
        retry: false,
    })
}

export function useSites(enabled: boolean): UseQueryResult<Site[], Error> {
    return useQuery({
        queryKey: sitesKey(),
        enabled,
        queryFn: ({ signal }) => listAllSites(signal),
        networkMode: 'always',
        retry: false,
        refetchOnWindowFocus: false,
        staleTime: 30_000,
    })
}

export function useSite(slug: string): UseQueryResult<Site, Error> {
    return useQuery({
        queryKey: [...sitesKey(), 'detail', slug],
        queryFn: ({ signal }) => getSite(slug, signal),
        networkMode: 'always',
        enabled: !!slug,
        retry: false,
        refetchOnWindowFocus: false,
        staleTime: 30_000,
    })
}

export function useUpdateSite(): UseMutationResult<Site, Error, UpdateSiteParams> {
    const queryClient = useQueryClient()
    const key = sitesKey()
    return useMutation({
        mutationFn: (params) => updateSite(params),
        onSuccess: (site) => {
            // Seed the detail cache with the server response so the page
            // reflects the change immediately, then refresh the list.
            queryClient.setQueryData([...key, 'detail', site.slug], site)
            queryClient.invalidateQueries({ queryKey: key, exact: true })
        },
    })
}

export function useDeleteSite(): UseMutationResult<void, Error, string> {
    const queryClient = useQueryClient()
    const key = sitesKey()
    return useMutation({
        mutationFn: (slug: string) => deleteSite(slug),
        onSuccess: (_data, slug) => {
            queryClient.removeQueries({ queryKey: [...key, 'detail', slug] })
            queryClient.invalidateQueries({ queryKey: key, exact: true })
        },
    })
}
