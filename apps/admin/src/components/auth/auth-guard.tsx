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
    const publicRoutes = ['/login', '/register', '/invite']

    const unauthed = !!sessionError || !session?.authenticated

    // Cloud-managed instances are detected by host/env independently of the
    // backend RPCs, so this stays trustworthy even when getAuthMode fails.
    const cloudManaged = isCloudManaged()

    // We cannot establish the auth mode: the RPC errored or returned the
    // unspecified sentinel. On a cloud-managed instance this MUST NOT fail
    // open (audit finding H5) — a transient backend error would otherwise
    // expose protected content to an unauthenticated user. We only treat
    // "unknown auth mode" as "auth disabled" for non-cloud (self-hosted /
    // local dev) deployments.
    const authModeUnknown = authModeError || !authMode?.mode || authMode.mode === 'unspecified'

    // For cloud-managed instances, an unauthenticated (or undeterminable)
    // state means "the cloud session is gone / unverifiable." Local /login on
    // the instance can't re-auth the user (the instance has no login form of
    // its own); only the cloud can. Send the user there via a full navigation
    // so the browser carries any remaining cookies and the cloud's session
    // check runs against the parent-domain cookie that is the source of truth.
    useEffect(() => {
        if (isPublicRoute) return
        if (authModeLoading || sessionLoading) return
        if (!cloudManaged) return
        // Cloud-managed: redirect on unauthenticated OR on an undeterminable
        // auth mode. Both are fail-closed states.
        if (!unauthed && !authModeUnknown) return
        if (typeof window !== 'undefined' && window.location.href !== target) {
            window.location.href = target
        }
    }, [
        isPublicRoute,
        authModeLoading,
        sessionLoading,
        cloudManaged,
        authModeUnknown,
        unauthed,
    ])

    // If on a public route, don't guard
    if (isPublicRoute) {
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

    // Cloud-managed instances fail closed whenever auth can't be confirmed:
    // either the session is gone or the auth mode is undeterminable. The
    // effect above kicks off a full navigation to the cloud's /login; render
    // a brief placeholder until the browser leaves.
    if (cloudManaged && (authModeUnknown || unauthed)) {
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950">
                <div className="text-zinc-400">Redirecting to cloud sign-in…</div>
            </div>
        )
    }

    // Non-cloud (self-hosted / local dev): an undeterminable auth mode is
    // treated as "auth not configured" and access is allowed. This branch is
    // unreachable for cloud-managed instances (handled above).
    if (authModeUnknown) {
        return <>{children}</>
    }

    // Unauthenticated (self-hosted with auth enabled). Cloud-managed was
    // already handled above, so this is always the local routing case.
    if (unauthed) {
        return (
            <div className="flex h-screen items-center justify-center bg-zinc-950">
                <div className="text-zinc-400">Redirecting…</div>
                <Navigate to={authMode.mode === 'self_hosted' && !authMode.hasUsers ? '/register' : '/login'} />
            </div>
        )
    }

    // Authenticated - allow access
    return <>{children}</>
}
