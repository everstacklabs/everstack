import { isCloudManaged, getCloudConsoleUrl } from '@/lib/cloud-mode'

// Once a redirect is in flight, drop subsequent calls. A burst of parallel
// queries that all fail with the same auth error would otherwise pile up
// navigations; the first one wins and the rest no-op. Module-scoped so the
// guard survives across React renders without needing a ref.
let redirecting = false

/**
 * Bounce the browser to the cloud control plane's /login. Called from
 * transport interceptors when an instance API call returns an auth-shaped
 * Connect error — usually because the cloud session is gone, or because
 * the user holds a valid cloud session but no org membership for this
 * instance. Either way, the SPA can't recover from here — only the cloud
 * can re-auth the user (and re-evaluate membership for this instance).
 *
 * Cloud-managed mode only. Self-hosted instances have their own local
 * /login form that AuthGuard already targets via tanstack-router; bouncing
 * to a cloud URL would be wrong there.
 */
export function redirectToCloudLogin(): void {
    if (redirecting) return
    if (typeof window === 'undefined') return
    if (!isCloudManaged()) return
    if (window.location.href === target) return
    redirecting = true
    window.location.href = target
}

/**
 * Returns true if the given Connect-style error represents an auth
 * failure that should bounce to cloud /login. We treat both
 * `Unauthenticated` (16) and `PermissionDenied` (7) as "wrong session for
 * this instance" — a per-resource PermissionDenied would also bounce,
 * which is the lesser evil: after re-auth on the cloud the user lands
 * back on the same URL and either succeeds (it was a session/membership
 * issue) or sees the same denial in the UI (genuinely off-limits). The
 * alternative — let auth-shaped errors render as broken UI — is the bug
 * users actually hit.
 *
 * Accepts numeric codes (Connect's wire format) and the string aliases
 * some SDK builds surface so the check survives a transport upgrade.
 */
export function isAuthError(err: unknown): boolean {
    if (!err || typeof err !== 'object') return false
    const code = (err as { code?: unknown }).code
    return (
        code === 16 ||
        code === 7 ||
        code === 'unauthenticated' ||
        code === 'permission_denied'
    )
}
