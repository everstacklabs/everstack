/**
 * Detects whether this admin UI is running in cloud-managed mode.
 *
 * Detection methods (any match = cloud-managed):
 * 1. window.__env.CLOUD_URL injected by the Go SPA handler (production)
 * 2. Subdomain structure like {slug}.{org}.{baseDomain} (dev proxy mode)
 */
export function isCloudManaged(): boolean {
    if (typeof window === 'undefined') return false
    const env = (window as any).__env || {}
    if (env.CLOUD_URL) return true
    // In dev proxy mode, the Go SPA handler doesn't inject __env.
    // Detect by hostname: cloud instances use tenant subdomains like
    // {slug}.{org}.127.0.0.1.sslip.io or {slug}.{org}.everstack.ai
    const host = window.location.hostname
    if (host.includes('sslip.io') || host.includes('nip.io') || host.endsWith('.everstack.ai')) {
        const parts = host.split('.')
        return parts.length >= 4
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
