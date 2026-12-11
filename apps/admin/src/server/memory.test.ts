import { describe, expect, it } from 'vitest'
import { collectionFromWire } from './memory'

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
