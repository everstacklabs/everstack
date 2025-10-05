import { createClientTransport } from "@everstack/client/web";
import { getApiBaseUrl } from "@/utils/api-url";

/** Returns a sane default base URL for API calls */
export function getDefaultBaseUrl(): string {
    return getApiBaseUrl();
}

/**
 * Create a transport suitable for browser usage (grpc-web) with optional token and overrides.
 * Automatically defaults baseUrl if not provided.
 */
export function createServerTransport(token: string | undefined, opts: Record<string, unknown> = {}) {
    const baseUrl = (opts as any).baseUrl ?? getDefaultBaseUrl();
    return createClientTransport(token, { ...opts, baseUrl } as any);
}
