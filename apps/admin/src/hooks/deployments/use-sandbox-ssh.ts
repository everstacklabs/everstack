import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import { getSandboxSSHInfo, grantSandboxSSHAccess, revokeSandboxSSHAccess, type SSHInfo } from '@/server/ssh'

const SANDBOX_SSH_INFO_KEY = ['sandbox-ssh-info']

export function useSandboxSSHInfo(sandboxId: string | undefined): UseQueryResult<SSHInfo, Error> {
    return useQuery({
        queryKey: [...SANDBOX_SSH_INFO_KEY, sandboxId],
        queryFn: () => getSandboxSSHInfo(sandboxId!),
        enabled: !!sandboxId,
    })
}

export function useGrantSSHAccess(): UseMutationResult<{ success: boolean }, Error, { sandboxId: string; userId: string }> {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: ({ sandboxId, userId }: { sandboxId: string; userId: string }) =>
            grantSandboxSSHAccess(sandboxId, userId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SANDBOX_SSH_INFO_KEY })
        },
    })
}

export function useRevokeSSHAccess(): UseMutationResult<{ success: boolean }, Error, { sandboxId: string; userId: string }> {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: ({ sandboxId, userId }: { sandboxId: string; userId: string }) =>
            revokeSandboxSSHAccess(sandboxId, userId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SANDBOX_SSH_INFO_KEY })
        },
    })
}
