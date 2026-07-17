import { getApiBaseUrl } from '@/lib/api-url'

// ─── evs.run hosted sites (everstack.hosting.v1.SitesService) ───────────────
// These endpoints are served by the grpc-gateway JSON mux
// (internal/api/grpc/server/gateway.go), which marshals with
// UseProtoNames (snake_case), UseEnumNumbers (enums as ints, though we
// also accept the name strings defensively), int64 as strings, and
// EmitUnpopulated: false (zero-value fields are omitted). Requests are
// authenticated by the session cookie like the other admin REST calls;
// the server scopes results to the authenticated tenant.

export type SiteStatus = 'active' | 'expired' | 'disabled' | 'unknown'
export type SiteAccess = 'public' | 'noindex'

export interface Site {
    id: string
    slug: string
    status: SiteStatus
    access: SiteAccess
    spaFallback: boolean
    currentVersion: number
    totalBytes: number
    fileCount: number
    /** Live URL, e.g. https://{slug}.evs.run */
    url: string
    claimed: boolean
    /** RFC 3339 timestamp; undefined = permanent (never expires). */
    expiresAt?: string
    createdAt?: string
    lastPublishedAt?: string
}

// Wire shape as emitted by the grpc-gateway (see marshaler notes above).
interface WireSite {
    id?: string
    slug?: string
    status?: number | string
    access?: number | string
    spa_fallback?: boolean
    current_version?: number
    total_bytes?: number | string
    file_count?: number
    url?: string
    claimed?: boolean
    expires_at?: string
    created_at?: string
    last_published_at?: string
}

const STATUS_FROM_WIRE: Record<string, SiteStatus> = {
    1: 'active',
    2: 'expired',
    3: 'disabled',
    SITE_STATUS_ACTIVE: 'active',
    SITE_STATUS_EXPIRED: 'expired',
    SITE_STATUS_DISABLED: 'disabled',
}

const ACCESS_FROM_WIRE: Record<string, SiteAccess> = {
    1: 'public',
    2: 'noindex',
    SITE_ACCESS_PUBLIC: 'public',
    SITE_ACCESS_NOINDEX: 'noindex',
}

// SiteAccess -> proto enum number for PATCH bodies (protojson accepts
// numbers regardless of the marshal options).
const ACCESS_TO_WIRE: Record<SiteAccess, number> = {
    public: 1,
    noindex: 2,
}

function normalizeSite(raw: WireSite): Site {
    return {
        id: raw.id ?? '',
        slug: raw.slug ?? '',
        status: STATUS_FROM_WIRE[String(raw.status)] ?? 'unknown',
        access: ACCESS_FROM_WIRE[String(raw.access)] ?? 'public',
        spaFallback: raw.spa_fallback ?? false,
        currentVersion: raw.current_version ?? 0,
        totalBytes: Number(raw.total_bytes ?? 0),
        fileCount: raw.file_count ?? 0,
        url: raw.url ?? '',
        claimed: raw.claimed ?? false,
        expiresAt: raw.expires_at,
        createdAt: raw.created_at,
        lastPublishedAt: raw.last_published_at,
    }
}

const baseUrl = getApiBaseUrl()

export type ListSitesParams = {
    pageSize?: number
    pageToken?: string
}

export async function listSites(
    params?: ListSitesParams,
): Promise<{ sites: Site[]; nextPageToken: string }> {
    const qs = new URLSearchParams()
    if (params?.pageSize) qs.set('page_size', String(params.pageSize))
    if (params?.pageToken) qs.set('page_token', params.pageToken)
    const suffix = qs.size > 0 ? `?${qs}` : ''
    const res = await fetch(`${baseUrl}/v1/sites${suffix}`, { credentials: 'include' })
    if (!res.ok) throw new Error(`Failed to list sites: ${res.status} ${await res.text()}`)
    const body = (await res.json()) as { sites?: WireSite[]; next_page_token?: string }
    return {
        sites: (body.sites ?? []).map(normalizeSite),
        nextPageToken: body.next_page_token ?? '',
    }
}

export async function getSite(slug: string): Promise<Site> {
    const res = await fetch(`${baseUrl}/v1/sites/${encodeURIComponent(slug)}`, {
        credentials: 'include',
    })
    if (!res.ok) throw new Error(`Failed to get site: ${res.status} ${await res.text()}`)
    const body = (await res.json()) as { site?: WireSite }
    return normalizeSite(body.site ?? {})
}

export type UpdateSiteParams = {
    slug: string
    spaFallback?: boolean
    access?: SiteAccess
}

export async function updateSite(params: UpdateSiteParams): Promise<Site> {
    const body: { spa_fallback?: boolean; access?: number } = {}
    if (params.spaFallback !== undefined) body.spa_fallback = params.spaFallback
    if (params.access !== undefined) body.access = ACCESS_TO_WIRE[params.access]
    const res = await fetch(`${baseUrl}/v1/sites/${encodeURIComponent(params.slug)}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify(body),
    })
    if (!res.ok) throw new Error(`Failed to update site: ${res.status} ${await res.text()}`)
    const respBody = (await res.json()) as { site?: WireSite }
    return normalizeSite(respBody.site ?? {})
}

export async function deleteSite(slug: string): Promise<void> {
    const res = await fetch(`${baseUrl}/v1/sites/${encodeURIComponent(slug)}`, {
        method: 'DELETE',
        credentials: 'include',
    })
    if (!res.ok && res.status !== 204) {
        throw new Error(`Failed to delete site: ${res.status} ${await res.text()}`)
    }
}
