/**
 * Detects whether this admin UI is running in cloud-managed mode.
 *
 * Resolution order (Phase 5: the mode is EXPLICIT configuration, not a guess):
 * 1. window.__env.DEPLOYMENT_MODE / VITE_DEPLOYMENT_MODE = "cloud" | "self_hosted"
 *    (authoritative; set this at deploy time).
 * 2. window.__env.CLOUD_URL injected by the Go SPA handler implies cloud-managed.
 * 3. Last-resort hostname heuristic for dev proxy mode where nothing is
 *    injected. Fragile (a 4+-label self-hosted everstack.ai subdomain
 *    misclassifies), so it warns and should not be relied on in production.
 */
export function isCloudManaged(): boolean {
    if (typeof window === 'undefined') return false
    const env = (window as any).__env || {}

    const mode = String(env.DEPLOYMENT_MODE || import.meta.env.VITE_DEPLOYMENT_MODE || '').toLowerCase()
    if (mode === 'cloud' || mode === 'cloud_managed') return true
    if (mode === 'self_hosted' || mode === 'selfhosted' || mode === 'standalone') return false

    if (env.CLOUD_URL) return true

    const host = window.location.hostname
    if (host.includes('sslip.io') || host.includes('nip.io') || host.endsWith('.everstack.ai')) {
        const parts = host.split('.')
        if (parts.length >= 4) {
            console.warn('[cloud-mode] inferring cloud-managed from hostname; set DEPLOYMENT_MODE explicitly to remove this guess')
            return true
        }
    }
    return false
}

/**
 * Returns the cloud console URL, or a fallback.
 */
export function getCloudConsoleUrl(): string {
    if (typeof window === 'undefined') return 'https://app.everstack.ai'
    const env = (window as any).__env || {}
    return env.CLOUD_URL || import.meta.env.VITE_CLOUD_URL || 'https://app.everstack.ai'
}

/**
 * Returns the cloud console billing URL for the current org.
 * Falls back to the generic cloud console URL if org can't be determined.
 */
export function getCloudBillingUrl(): string {
    // Try to extract org slug from the tenant domain (e.g. test-3.myorg.127.0.0.1.sslip.io)
    if (typeof window !== 'undefined') {
        const parts = window.location.hostname.split('.')
        if (parts.length >= 2) {
            const orgSlug = parts[1] // second subdomain component is the org slug
        }
    }
    return base
}
