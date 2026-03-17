export function isCloudManaged(): boolean {
    if (typeof window === 'undefined') return false
    const env = (window as any).__env || {}
    return !!env.CLOUD_URL
}

/**
 * Returns the cloud console URL, or a fallback.
 */
export function getCloudConsoleUrl(): string {
    const env = (window as any).__env || {}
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
