import { Navigate, useLocation } from '@tanstack/react-router'
import { useAuthMode, useSession } from '@/hooks/auth'

interface AuthGuardProps {
    children: React.ReactNode
}

/**
 * AuthGuard wraps protected routes and handles authentication redirects.
 * 
 * Flow:
 * 1. If auth service is not available (error/disabled), allow access
 * 2. If loading, show loading state (prevents flash)
 * 3. If authenticated, render children
 * 4. If not authenticated:
 *    - Self-hosted with no users → redirect to /register
 *    - Self-hosted with users → redirect to /login
 *    - Cloud mode → redirect to /login (SSO)
 */
export function AuthGuard({ children }: AuthGuardProps) {
    const location = useLocation()
    const { data: authMode, isLoading: authModeLoading, isError: authModeError } = useAuthMode()
    const { data: session, isLoading: sessionLoading, isError: sessionError } = useSession()

    // Public routes that don't require authentication
    const publicRoutes = ['/login', '/register', '/invite']

    // If on a public route, don't guard
    if (isPublicRoute) {
        return <>{children}</>
    }

    // If auth mode check failed (endpoint doesn't exist = auth disabled), allow access
    // This handles the case where auth.mode = "none" in config
    if (authModeError) {
        return <>{children}</>
    }

    // Show loading state while checking auth
    if (authModeLoading || sessionLoading) {
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950">
                <div className="text-zinc-400">Loading...</div>
            </div>
        )
    }

    // If auth mode is undefined/unspecified, auth is disabled - allow access
    if (!authMode?.mode || authMode.mode === 'unspecified') {
        return <>{children}</>
    }

    // If session check failed or not authenticated, redirect to login
    // Session errors (like network issues) should be treated as unauthenticated
    if (sessionError || !session?.authenticated) {
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950">
                <div className="text-zinc-400">Redirecting...</div>
                <Navigate to={authMode.mode === 'self_hosted' && !authMode.hasUsers ? '/register' : '/login'} />
            </div>
        )
    }

    // Authenticated - allow access
    return <>{children}</>
}
