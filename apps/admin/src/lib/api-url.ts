/**
 * Utility to get the API base URL for the admin UI.
 * 
 * Priority order:
 * 1. VITE_API_BASE_URL environment variable (explicit override for dev/production)
 * 2. Runtime-injected env from the server (for production deployments)
 * 3. Auto-detect from current window location (dynamic, for embedded admin UI)
 * 4. Fallback to localhost (development)
 */
export function getApiBaseUrl(): string {
    // Get Vite env var first (works in both dev and production builds)
    const env = (
        (typeof import.meta !== 'undefined'
            ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
            : undefined) ?? {}
    ) as Record<string, string | undefined>

    // In development, always use explicit env var if provided
    const explicit = env.VITE_API_BASE_URL
    if (explicit) {
        // Guard against cross-site cookie auth breakage:
        // when the app is opened on a remote host but API is hardcoded to localhost.
        if (typeof window !== "undefined" && window.location) {
            try {
                const explicitUrl = new URL(explicit)
                const pageHost = window.location.hostname.toLowerCase()
                const explicitHost = explicitUrl.hostname.toLowerCase()
                const explicitIsLocal =
                    explicitHost === "localhost" ||
                    explicitHost === "127.0.0.1" ||
                    explicitHost === "::1"
                const pageIsLocal =
                    pageHost === "localhost" ||
                    pageHost === "127.0.0.1" ||
                    pageHost === "::1"

                if (explicitIsLocal && !pageIsLocal) {
                    return `${window.location.protocol}//${window.location.host}`
                }
            } catch {
                // If explicit isn't a valid URL, keep existing behavior and return it.
            }
        }

        return explicit
    }

    // Prefer runtime-injected env from the server (production)
    if (typeof window !== "undefined" && (window as any).__env && (window as any).__env.VITE_API_BASE_URL) {
        return (window as any).__env.VITE_API_BASE_URL as string
    }

    // Prefer same-origin (window) when available - for embedded admin UI
    if (typeof window !== "undefined" && window.location) {
        const detectedUrl = `${window.location.protocol}//${window.location.host}`
        return detectedUrl
    }

    // Last resort for SSR/build tools
    return 'http://localhost:8089'
}

/**
 * Alternative API URL getter that waits for client-side hydration
 */
export function getClientApiBaseUrl(): string {
    // Force client-side detection by checking for window again
    if (typeof window === "undefined") {
        return 'http://localhost:8089';
    }

    // Use the same detection logic but ensure we're client-side
    const env = (window as any).__env__ || {};
    if (env.VITE_API_BASE_URL) {
        return env.VITE_API_BASE_URL;
    }

    const detectedUrl = `${window.location.protocol}//${window.location.host}`;

    return detectedUrl;
}
