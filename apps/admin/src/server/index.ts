import { createClientTransport } from "@everstack/client/web";

/** Returns a sane default base URL for API calls */
export function getDefaultBaseUrl(): string {
    const viteEnv = (typeof import.meta !== "undefined" && (import.meta as any).env) || undefined;
    const nodeEnv = typeof process !== "undefined" && typeof process.env !== "undefined" ? process.env : undefined;
    return (
        (viteEnv?.VITE_API_BASE_URL as string | undefined) ||
        (nodeEnv?.VITE_API_BASE_URL as string | undefined) ||
        (nodeEnv?.API_BASE_URL as string | undefined) ||
        "http://localhost:8089"
    );
}

/**
 * Create a transport suitable for browser usage (grpc-web) with optional token and overrides.
 * Automatically defaults baseUrl if not provided.
 */
export function createServerTransport(token: string | undefined, opts: Record<string, unknown> = {}) {
    const baseUrl = (opts as any).baseUrl ?? getDefaultBaseUrl();
    return createClientTransport(token, { ...opts, baseUrl } as any);
}
