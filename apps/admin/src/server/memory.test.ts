import { afterEach, describe, expect, it, vi } from 'vitest'
import {
    collectionFromWire,
    isMemoryTurnedOff,
    listCollections,
    MemoryServiceError,
    queryCollection,
    searchResultFromWire,
} from './memory'

describe('collectionFromWire', () => {
    it('reads an omitted document count (proto3 default) as zero, so totals stay numbers', () => {
        const collections = [
            collectionFromWire({ id: 'a', name: 'empty' }),
            collectionFromWire({ id: 'b', name: 'docs', documentCount: 12 }),
        ]
        expect(collections.map((c) => c.documentCount)).toEqual([0, 12])
        expect(collections.reduce((n, c) => n + c.documentCount, 0)).toBe(12)
    })
    it('keeps every field the server sent', () => {
        const c = collectionFromWire({ id: 'b', name: 'docs', embeddingDimension: 1536, distanceMetric: 'cosine', metadata: { k: 'v' } })
        expect(c).toMatchObject({ embeddingDimension: 1536, distanceMetric: 'cosine', metadata: { k: 'v' }, description: '' })
    })
})

describe('searchResultFromWire', () => {
    it('reads the first passage (chunk 0) and a zero score as numbers, not undefined', () => {
        expect(searchResultFromWire({ documentId: 'd', chunkText: 'x' })).toEqual({
            documentId: 'd',
            chunkText: 'x',
            chunkIndex: 0,
            score: 0,
            metadata: {},
        })
    })
})

const NOT_CONFIGURED =
    '{"code":"unavailable","message":"memory backend not configured: set features.enable_memory: true in your gateway config with a valid memory backend and embedding model"}'

function answer(status: number, body: string) {
    vi.stubGlobal(
        'fetch',
        vi.fn(async () => new Response(body, { status, headers: { 'Content-Type': 'application/json' } })),
    )
}

describe('memory turned off', () => {
    afterEach(() => vi.unstubAllGlobals())

    it('listCollections surfaces the gateway\'s "not configured" answer instead of an empty list', async () => {
        answer(503, NOT_CONFIGURED)
        const err = await listCollections('t').catch((e: unknown) => e)
        expect(err).toBeInstanceOf(MemoryServiceError)
        expect(isMemoryTurnedOff(err)).toBe(true)
        expect((err as Error).message).toBe('Memory is turned off on this gateway.')
    })

    it('treats a 503 from anything else (a proxy, a gateway that is down) as an outage, not as turned off', async () => {
        answer(503, 'upstream connect error: connection refused')
        const err = await listCollections('t').catch((e: unknown) => e)
        expect(isMemoryTurnedOff(err)).toBe(false)
        expect(isMemoryTurnedOff(new Error('memory backend not configured'))).toBe(false)
    })

    it('still returns the collections when memory is on', async () => {
        answer(200, '{"collections":[{"id":"c1","name":"docs"}]}')
        const list = await listCollections('t')
        expect(list.map((c) => [c.name, c.documentCount])).toEqual([['docs', 0]])
    })

    it('normalises search results', async () => {
        answer(200, '{"results":[{"documentId":"d1","chunkText":"hello","score":0.8}]}')
        const results = await queryCollection({ tenantId: 't', collectionName: 'docs', query: 'q', topK: 3 })
        expect(results[0]).toMatchObject({ chunkIndex: 0, score: 0.8, metadata: {} })
    })
})
