import { useEffect } from 'react'
import { Navigate, useLocation } from '@tanstack/react-router'
import { useAuthMode, useSession, useGlobalLogoutWatcher } from '@/hooks/auth'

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
 *    - Self-hosted with users → redirect to local /login
 *    - **Cloud-managed instance → redirect to the cloud's /login**
 *      (local /login can't actually re-auth the user — only the cloud can)
 */
export function AuthGuard({ children }: AuthGuardProps) {
    const location = useLocation()
    const { data: authMode, isLoading: authModeLoading, isError: authModeError } = useAuthMode()
    const { data: session, isLoading: sessionLoading, isError: sessionError } = useSession()

    // Cross-tab cloud signout watcher. Polls for the `evs_global_logout_at`
    // parent-domain cookie set by the cloud control plane's signout cascade
    // and navigates to `${cloudConsoleUrl}/login` within ~1s when it
    // changes. Cloud-managed mode only — no-op otherwise.
    useGlobalLogoutWatcher()

    // Public routes that don't require authentication
    const publicRoutes = ['/login', '/register', '/invite', '/device']

    const unauthed = !!sessionError || !session?.authenticated

    // For cloud-managed instances, unauthenticated state means "the cloud
    // session is gone." Local /login on the instance can't re-auth the
    // user (the instance has no login form of its own); only the cloud
    // can. Send the user there directly via a full navigation so the
    // browser carries any remaining cookies and the cloud's session check
    // runs against the parent-domain cookie that is the source of truth.
    useEffect(() => {
        if (isPublicRoute) return
        if (authModeLoading || sessionLoading) return
        if (authModeError) return
        if (!authMode?.mode || authMode.mode === 'unspecified') return
        if (!unauthed) return
        if (!isCloudManaged()) return
        if (typeof window !== 'undefined' && window.location.href !== target) {
            window.location.href = target
        }
    }, [
        isPublicRoute,
        authModeLoading,
        sessionLoading,
        authModeError,
        authMode?.mode,
        unauthed,
    ])

    // If on a public route, don't guard
    if (isPublicRoute) {
        return <>{children}</>
    }

    // If auth mode check failed (endpoint doesn't exist = auth disabled), allow access
    if (authModeError) {
        return <>{children}</>
    }

    // Show loading state while checking auth
    if (authModeLoading || sessionLoading) {
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950 light:bg-zinc-50">
                <div className="text-zinc-400 light:text-zinc-600">Loading...</div>
            </div>
        )
    }

    // If auth mode is undefined/unspecified, auth is disabled - allow access
    if (!authMode?.mode || authMode.mode === 'unspecified') {
        return <>{children}</>
    }

    // Unauthenticated.
    if (unauthed) {
        // Cloud-managed: the useEffect above kicks off a window.location
        // navigation to the cloud's /login. Render a brief placeholder
        // until the browser navigates.
        if (isCloudManaged()) {
            return (
                <div className="flex h-screen items-center justify-center bg-zinc-950 light:bg-zinc-50">
                    <div className="text-zinc-400 light:text-zinc-600">Redirecting to cloud sign-in…</div>
                </div>
            )
        }
        // Self-hosted: route locally (instance /login or /register).
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950 light:bg-zinc-50">
                <div className="text-zinc-400 light:text-zinc-600">Redirecting…</div>
                <Navigate to={authMode.mode === 'self_hosted' && !authMode.hasUsers ? '/register' : '/login'} />
            </div>
        )
    }

    // Authenticated - allow access
    return <>{children}</>
}
