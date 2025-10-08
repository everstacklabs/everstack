/**
 * Utility to get the API base URL for the admin UI.
 * 
 * Priority order:
 * 1. VITE_API_BASE_URL environment variable (explicit override)
 * 2. Auto-detect from current window location (dynamic)
 * 3. Fallback to localhost (development)
 */
export function getApiBaseUrl(): string {
    // Prefer runtime-injected env from the server
    if (typeof window !== "undefined" && (window as any).__env && (window as any).__env.VITE_API_BASE_URL) {
        return (window as any).__env.VITE_API_BASE_URL as string
    }
    // Prefer same-origin (window) when available
    if (typeof window !== "undefined" && window.location) {
        const detectedUrl = `${window.location.protocol}//${window.location.host}`
        return detectedUrl
    }
    // Fallback to explicit env if provided and not localhost
    const env = (
        (typeof import.meta !== 'undefined'
            ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
            : undefined) ?? {}
    ) as Record<string, string | undefined>

    const explicit = env.VITE_API_BASE_URL
    if (explicit && !/localhost/i.test(explicit)) {
        return explicit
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
