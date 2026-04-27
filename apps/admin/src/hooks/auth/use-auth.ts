import { useEffect, useRef } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
    getAuthMode as getAuthModeApi,
    getSession as getSessionApi,
    refreshSession as refreshSessionApi,
    login as loginApi,
    register as registerApi,
    requestMagicLink as requestMagicLinkApi,
    signOut as signOutApi,
} from '@/server/auth'

// Refresh interval: 4 minutes (tokens typically expire in 5-15 minutes)
const TOKEN_REFRESH_INTERVAL = 4 * 60 * 1000

export type AuthMode = 'cloud' | 'self_hosted' | 'unspecified'

export interface User {
    id: string
    email: string
    name?: string
    avatarUrl?: string
    createdAt: string
    updatedAt: string
}

export interface Organization {
    id: string
    slug: string
    name: string
    role: number // 1 = owner, 2 = admin, 3 = member
}

export interface UserWithOrganizations {
    user: User
    organizations?: Organization[]
}

export interface AuthModeResponse {
    mode: AuthMode
    hasUsers: boolean
}

export interface LoginResponse {
    success: boolean
    user: UserWithOrganizations
    sessionToken: string
}

export interface RegisterResponse {
    success: boolean
    user: UserWithOrganizations
    sessionToken: string
}

export interface SessionResponse {
    authenticated: boolean
    user?: UserWithOrganizations
}

export function useAuthMode() {
    return useQuery({
        queryKey: ['auth', 'mode'],
        queryFn: async (): Promise<AuthModeResponse> => {
            const response = await getAuthModeApi()
            return {
                mode: response.mode === 1 ? 'cloud' : response.mode === 2 ? 'self_hosted' : 'unspecified',
                hasUsers: response.hasUsers ?? false,
            }
        },
        staleTime: Infinity,
    })
}

export function useSession() {
    const queryClient = useQueryClient()
    const refreshIntervalRef = useRef<NodeJS.Timeout | null>(null)

    const query = useQuery({
        queryKey: ['auth', 'session'],
        queryFn: async (): Promise<SessionResponse> => {
            const response = await getSessionApi()
            const sessionResponse = {
                authenticated: response.authenticated ?? false,
                user: response.user as SessionResponse['user'],
            }
            return sessionResponse
        },
        retry: false,
        staleTime: 1000 * 60 * 5, // 5 minutes
    })

    // Set up automatic token refresh when authenticated
    useEffect(() => {
        const isAuthenticated = query.data?.authenticated

        if (isAuthenticated) {
            // Start refresh interval
            refreshIntervalRef.current = setInterval(async () => {
                try {
                    await refreshSessionApi()
                    console.debug('Session refreshed successfully')
                } catch (err) {
                    console.warn('Failed to refresh session:', err)
                    // Re-check session state on failure
                    queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
                }
            }, TOKEN_REFRESH_INTERVAL)
        } else {
            // Stop refresh interval when not authenticated
            if (refreshIntervalRef.current) {
                clearInterval(refreshIntervalRef.current)
                refreshIntervalRef.current = null
            }
        }

        // Cleanup on unmount
        return () => {
            if (refreshIntervalRef.current) {
                clearInterval(refreshIntervalRef.current)
                refreshIntervalRef.current = null
            }
        }
    }, [query.data?.authenticated, queryClient])

    return query
}

/**
 * Hook to manually refresh the session
 */
export function useRefreshSession() {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: async () => {
            const response = await refreshSessionApi()
            return response
        },
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
        },
    })
}

export function useLogin() {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: async ({ email, password }: { email: string; password: string }): Promise<LoginResponse> => {
            const response = await loginApi(email, password)
            return response as unknown as LoginResponse
        },
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
        },
    })
}

export function useRegister() {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: async ({ email, password, name }: { email: string; password: string; name?: string }): Promise<RegisterResponse> => {
            const response = await registerApi(email, password, name)
            return response as unknown as RegisterResponse
        },
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
            queryClient.invalidateQueries({ queryKey: ['auth', 'mode'] })
        },
    })
}

export function useRequestMagicLink() {
    return useMutation({
        mutationFn: async ({ email }: { email: string }) => {
            const response = await requestMagicLinkApi(email)
            return response
        },
    })
}

export function useSignOut() {
    const queryClient = useQueryClient()

    return useMutation({
        mutationFn: async () => {
            await signOutApi()
        },
        onMutate: () => {
            // Immediately clear session data to trigger AuthGuard redirect
            queryClient.setQueryData(['auth', 'session'], {
                authenticated: false,
                user: undefined,
            })
        },
        onSettled: () => {
            // Clear all queries and force a full page reload.
            queryClient.clear()
            // Cloud-managed instances must also kill the cloud session,
            // otherwise the next /api/auth/signin auto-redirects through cloud
            // (still authenticated there) → mints a new instance token →
            // signs the user back in. Chain through the cloud signout endpoint
            // so the cloud session dies and bounces the browser back to
            // /login here, where they have to re-auth properly.
            if (isCloudManaged()) {
                const returnUrl = encodeURIComponent(window.location.origin + '/login')
                window.location.href = `${cloudUrl}/api/auth/signout?returnUrl=${returnUrl}`
                return
            }
            window.location.href = '/login'
        },
    })
}
