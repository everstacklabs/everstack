import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from '@everstack/ui/components'
import {
  createGitHubIssue,
  getGitHubIssueAccess,
  linkGitHubIssue,
  listGitHubIssueRepositories,
  previewGitHubIssue,
  unlinkGitHubIssue,
  type CreateGitHubIssueParams,
} from '@/server/issues'
import { ISSUES_KEY, writeErrorMessage } from './use-issues'

const ACCESS_KEY = [...ISSUES_KEY, 'github', 'access'] as const

/** Whether the workspace can create GitHub issues, and how to fix it. */
export function useGitHubIssueAccess() {
  return useQuery({
    queryKey: ACCESS_KEY,
    queryFn: () => getGitHubIssueAccess(false),
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: 1,
  })
}

/** Re-reads GitHub now (after the owner fixed a permission). */
export function useRecheckGitHubIssueAccess() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => getGitHubIssueAccess(true),
    onSuccess: (data) => qc.setQueryData(ACCESS_KEY, data),
    onError: (err: Error) => toast.error(`Could not check GitHub: ${writeErrorMessage(err)}`),
  })
}

export function useGitHubIssueRepositories(installationId: bigint | undefined, enabled: boolean) {
  return useQuery({
    queryKey: [...ISSUES_KEY, 'github', 'repos', installationId?.toString() ?? ''],
    queryFn: () => listGitHubIssueRepositories(installationId!),
    enabled: enabled && installationId !== undefined,
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: false,
  })
}

/** The server-built default title and body; read fresh each time the dialog opens. */
export function useGitHubIssuePreview(fingerprint: string, enabled: boolean) {
  return useQuery({
    queryKey: [...ISSUES_KEY, 'github', 'preview', fingerprint],
    queryFn: () => previewGitHubIssue(fingerprint),
    enabled,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: false,
  })
}

/** Writes refetch the issue: its links, the list's GitHub mark and the timeline. */
function useGitHubWrite<V, R>(fn: (vars: V) => Promise<R>, verb: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: fn,
    onSuccess: () => qc.invalidateQueries({ queryKey: ISSUES_KEY }),
    onError: (err: Error) => {
      toast.error(`Could not ${verb}: ${writeErrorMessage(err)}`)
    },
  })
}

export function useCreateGitHubIssue() {
  return useGitHubWrite((p: CreateGitHubIssueParams) => createGitHubIssue(p), 'create the GitHub issue')
}

export function useLinkGitHubIssue() {
  return useGitHubWrite((p: { fingerprint: string; url: string }) => linkGitHubIssue(p), 'link it')
}

export function useUnlinkGitHubIssue() {
  return useGitHubWrite((p: { id: string }) => unlinkGitHubIssue(p), 'unlink it')
}
