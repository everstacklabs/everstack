import { createClientTransport } from "@everstack/client/web";
import { getApiBaseUrl } from "@/lib/api-url";
import { getActiveOrgId } from "@/lib/active-org";

/** Returns a sane default base URL for API calls */
export function getDefaultBaseUrl(): string {
    return getApiBaseUrl();
}

// activeOrgInterceptor stamps `x-org-id` on every outgoing RPC. The
// gateway's cookie-session middleware (cmd/serve/cookie_session_auth.go)
// reads this header to pick a tenant for users with more than one
// org membership. Single-org users don't strictly need it, but sending
// it unconditionally is cheaper than branching and gives the FE
// defense-in-depth: if the membership query ever returns the wrong row
// first, the explicit header still pins the right tenant.
//
// Shape mirrors the existing apiKeyInterceptor in
// apps/admin/src/server/events.ts — keep them parallel so future
// header-injection interceptors slot in the same way.
const activeOrgInterceptor =
    (next: (req: any) => Promise<any>) => async (req: any) => {
        const orgId = getActiveOrgId();
        if (orgId) {
            req.header.set("x-org-id", orgId);
        }
        return next(req);
    };

/**
 * Create a transport suitable for browser usage (grpc-web) with optional token and overrides.
 * Automatically defaults baseUrl if not provided.
 *
 * The active-org interceptor is prepended so caller-supplied interceptors
 * still run after it; they observe the org header on the outbound request
 * and can override or extend as needed.
 */
export function createServerTransport(token: string | undefined, opts: Record<string, unknown> = {}) {
    const baseUrl = (opts as any).baseUrl ?? getDefaultBaseUrl();
    const callerInterceptors = ((opts as any).interceptors as unknown[]) ?? [];
    const interceptors = [activeOrgInterceptor, ...callerInterceptors];
    return createClientTransport(token, { ...opts, baseUrl, interceptors } as any);
}
