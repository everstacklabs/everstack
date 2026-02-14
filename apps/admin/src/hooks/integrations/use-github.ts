import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    listGitHubInstallations,
    linkGitHubInstallation,
    removeGitHubInstallation,
    listGitHubRepositories,
    listGitHubBranches,
    type GitHubInstallation,
    type GitHubRepository,
    type GitHubBranch,
} from '@/server/github'
import { useSession } from '@/hooks/auth/use-auth'

const GITHUB_INSTALLATIONS_KEY = ['github-installations']
const GITHUB_REPOS_KEY = ['github-repos']
const GITHUB_BRANCHES_KEY = ['github-branches']

function useOrganizationContext() {
    const sessionQuery = useSession()
    const orgId = sessionQuery.data?.user?.organizations?.[0]?.id ?? ''
    const isSessionReady = sessionQuery.isSuccess && sessionQuery.data?.authenticated === true
    return { orgId, isSessionReady }
}

// ─── Query Hooks ────────────────────────────────────────────────────

export function useGitHubInstallations(
    options?: { enabled?: boolean }
): UseQueryResult<GitHubInstallation[], Error> {
    const { orgId, isSessionReady } = useOrganizationContext()
    const externallyEnabled = options?.enabled ?? true

    return useQuery({
        queryKey: [...GITHUB_INSTALLATIONS_KEY, orgId],
        queryFn: () => listGitHubInstallations(orgId),
        enabled: externallyEnabled && isSessionReady && !!orgId,
        staleTime: 2 * 60 * 1000,
        gcTime: 15 * 60 * 1000,
        refetchOnMount: false,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
        retry: false,
    })
}

export function useGitHubRepositories(
    installationId: number,
    opts?: { query?: string; page?: number; perPage?: number }
): UseQueryResult<{ repositories: GitHubRepository[]; total: number }, Error> {
    const { orgId, isSessionReady } = useOrganizationContext()

    return useQuery({
        queryKey: [...GITHUB_REPOS_KEY, orgId, installationId, opts],
        queryFn: () => listGitHubRepositories(orgId, installationId, opts),
        enabled: isSessionReady && !!orgId && installationId > 0,
        staleTime: 60 * 1000,
        refetchOnWindowFocus: false,
        retry: false,
    })
}

export function useGitHubBranches(
    installationId: number,
    owner: string,
    repo: string,
    opts?: { page?: number; perPage?: number }
): UseQueryResult<GitHubBranch[], Error> {
    const { orgId, isSessionReady } = useOrganizationContext()

    return useQuery({
        queryKey: [...GITHUB_BRANCHES_KEY, orgId, installationId, owner, repo, opts],
        queryFn: () => listGitHubBranches(orgId, installationId, owner, repo, opts),
        enabled: isSessionReady && !!orgId && installationId > 0 && !!owner && !!repo,
        staleTime: 60 * 1000,
        refetchOnWindowFocus: false,
        retry: false,
    })
}

// ─── Mutation Hooks ─────────────────────────────────────────────────

export function useLinkGitHubInstallation(): UseMutationResult<
    GitHubInstallation,
    Error,
    { installationId: number }
> {
    const { orgId } = useOrganizationContext()
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: ({ installationId }) => linkGitHubInstallation(orgId, installationId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: GITHUB_INSTALLATIONS_KEY })
        },
    })
}

export function useRemoveGitHubInstallation(): UseMutationResult<
    void,
    Error,
    { installationId: number }
> {
    const { orgId } = useOrganizationContext()
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: ({ installationId }) => removeGitHubInstallation(orgId, installationId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: GITHUB_INSTALLATIONS_KEY })
        },
    })
}
