import { getApiBaseUrl } from '@/lib/api-url'

const env = (
    (typeof import.meta !== 'undefined'
        ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
        : undefined) ?? {}
) as Record<string, string | undefined>

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''
const rpcBase = `${baseUrl}${connectBase}/everstack.memory.v1.MemoryService`

// ─── Types ──────────────────────────────────────────────────────────

export interface MemoryCollection {
    id: string
    tenantId: string
    name: string
    description: string
    embeddingModel: string
    embeddingDimension: number
    distanceMetric: string
    documentCount: number
    metadata: Record<string, string>
    createdAt: string
    updatedAt: string
}

type WireCollection = Partial<MemoryCollection>

/**
 * Connect's JSON leaves out fields at their proto3 default, so an empty
 * collection arrives without documentCount (0) and the overview summed it to
 * NaN. Fill the defaults back in once, here, so every caller gets numbers.
 */
export function collectionFromWire(c: WireCollection): MemoryCollection {
    return {
        id: c.id ?? '',
        tenantId: c.tenantId ?? '',
        name: c.name ?? '',
        description: c.description ?? '',
        embeddingModel: c.embeddingModel ?? '',
        embeddingDimension: c.embeddingDimension ?? 0,
        distanceMetric: c.distanceMetric ?? '',
        documentCount: c.documentCount ?? 0,
        metadata: c.metadata ?? {},
        createdAt: c.createdAt ?? '',
        updatedAt: c.updatedAt ?? '',
    }
}

export interface MemorySearchResult {
    documentId: string
    chunkText: string
    chunkIndex: number
    score: number
    metadata: Record<string, string>
}

/** The same proto3 defaults as collections: chunk 0 and a score of 0 arrive omitted. */
export function searchResultFromWire(r: Partial<MemorySearchResult>): MemorySearchResult {
    return {
        documentId: r.documentId ?? '',
        chunkText: r.chunkText ?? '',
        chunkIndex: r.chunkIndex ?? 0,
        score: r.score ?? 0,
        metadata: r.metadata ?? {},
    }
}

// ─── ConnectRPC Transport ───────────────────────────────────────────

function friendlyMemoryError(status: number, raw: string): string {
    if (/memory backend not configured/i.test(raw)) return 'Memory is turned off on this gateway.'
    if (raw.includes('connection refused') || /"code":\s*"unavailable"/.test(raw))
        return 'Memory service is currently unavailable. The vector database may be starting up or unreachable.'
    if (status === 401 || status === 403) return 'You do not have permission to access the memory service.'
    if (/embedding/i.test(raw)) return 'The embedding provider could not process the text. Check the provider and try again.'
    if (/already exists/i.test(raw)) return 'A collection with this name already exists.'
    if (status === 404 && /"code":\s*"not_found"/.test(raw)) return 'Not found. It may have been deleted.'
    if (status === 404) return 'Memory service endpoint not found. Please check your deployment configuration.'
    if (status === 400 && /"code":\s*"invalid_argument"/.test(raw)) {
        const m = raw.match(/"message":\s*"([^"]+)"/)
        if (m) return m[1].charAt(0).toUpperCase() + m[1].slice(1)
    }
    return 'An unexpected error occurred with the memory service. Please try again later.'
}

export class MemoryServiceError extends Error {
    status: number
    detail: string
    constructor(status: number, detail: string, friendly: string) {
        super(friendly)
        this.name = 'MemoryServiceError'
        this.status = status
        this.detail = detail
    }
}

async function connectRPC<TReq, TResp>(method: string, body: TReq): Promise<TResp> {
    const res = await fetch(`${rpcBase}/${method}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify(body),
    })
    if (!res.ok) {
        const text = await res.text()
        throw new MemoryServiceError(res.status, text, friendlyMemoryError(res.status, text))
    }
    return res.json()
}

// ─── API Functions ──────────────────────────────────────────────────

/**
 * The gateway answers every memory call with Connect's `unavailable` and
 * "memory backend not configured" when `features.enable_memory` is off or no
 * vector store or embedder is set up. That is a setting to change, not an
 * outage, so the page says so instead of showing an empty list. A 503 from
 * anything else (a proxy in front of a gateway that is down) stays an error.
 */
export function isMemoryTurnedOff(err: unknown): boolean {
    return (
        err instanceof MemoryServiceError &&
        err.status === 503 &&
        /memory backend not configured/i.test(err.detail)
    )
}

export async function listCollections(tenantId: string): Promise<MemoryCollection[]> {
    const resp = await connectRPC<{ tenantId: string }, { collections?: WireCollection[] }>(
        'ListCollections',
        { tenantId }
    )
    return (resp.collections ?? []).map(collectionFromWire)
}

export async function getCollection(tenantId: string, name: string): Promise<MemoryCollection> {
    const resp = await connectRPC<
        { tenantId: string; name: string },
        { collection?: WireCollection }
    >('GetCollection', { tenantId, name })
    if (!resp.collection) throw new Error('Collection not found')
    return collectionFromWire(resp.collection)
}

export async function createCollection(params: {
    tenantId: string
    name: string
    description?: string
    embeddingModel?: string
    embeddingDimension?: number
    distanceMetric?: string
}): Promise<MemoryCollection> {
    const resp = await connectRPC<
        {
            tenantId: string
            name: string
            description?: string
            embeddingModel?: string
            embeddingDimension?: number
            distanceMetric?: string
        },
        { collection?: WireCollection }
    >('CreateCollection', {
        tenantId: params.tenantId,
        name: params.name,
        description: params.description ?? '',
        embeddingModel: params.embeddingModel ?? '',
        embeddingDimension: params.embeddingDimension ?? 0,
        distanceMetric: params.distanceMetric ?? 'cosine',
    })
    if (!resp.collection) throw new Error('Failed to create collection')
    return collectionFromWire(resp.collection)
}

export async function deleteCollection(tenantId: string, name: string): Promise<void> {
    await connectRPC<{ tenantId: string; name: string }, { success: boolean }>(
        'DeleteCollection',
        { tenantId, name }
    )
}

export interface NewDocument {
    content: string
    /** Shown next to every passage that comes back: a file name or a path. */
    source?: string
}

export async function addDocuments(params: {
    tenantId: string
    collectionName: string
    documents: NewDocument[]
    chunkSize?: number
}): Promise<{ documentIds: string[]; chunksCreated: number }> {
    const resp = await connectRPC<
        {
            tenantId: string
            collectionName: string
            documents: { content: string; source?: string }[]
            chunkSize?: number
        },
        { documentIds?: string[]; chunksCreated?: number }
    >('AddDocuments', {
        tenantId: params.tenantId,
        collectionName: params.collectionName,
        documents: params.documents.map((d) => ({ content: d.content, source: d.source ?? '' })),
        chunkSize: params.chunkSize ?? 512,
    })
    return { documentIds: resp.documentIds ?? [], chunksCreated: resp.chunksCreated ?? 0 }
}

export async function queryCollection(params: {
    tenantId: string
    collectionName: string
    query: string
    topK?: number
    minScore?: number
}): Promise<MemorySearchResult[]> {
    const resp = await connectRPC<
        {
            tenantId: string
            collectionName: string
            query: string
            topK?: number
            minScore?: number
        },
        { results?: Partial<MemorySearchResult>[] }
    >('QueryCollection', {
        tenantId: params.tenantId,
        collectionName: params.collectionName,
        query: params.query,
        topK: params.topK ?? 5,
        minScore: params.minScore ?? 0,
    })
    return (resp.results ?? []).map(searchResultFromWire)
}
