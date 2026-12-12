import { describe, expect, it } from 'vitest'
import { collectionFromWire } from '@/server/memory'
import { attachNote, buildMemoryHealth, formatScore, previewVerdict, readAgentMemory, withCollectionLink } from './memory-health'

const col = (id: string, name: string, documentCount = 0) => collectionFromWire({ id, name, documentCount })
const agent = (id: string, memory?: Record<string, unknown>, extra: Record<string, unknown> = {}) => ({
    id,
    name: id,
    config: memory ? { ...extra, memory } : extra,
})
const reading = (ids: string[]) => ({ enabled: true, auto_retrieve: true, collections: ids })

describe('readAgentMemory', () => {
    it('reads only when memory is enabled and retrieval is not turned off (a missing auto_retrieve means on)', () => {
        expect(readAgentMemory({ memory: { enabled: true, collections: ['a'] } })).toEqual({ collections: ['a'], reads: true })
        expect(readAgentMemory({ memory: { enabled: true, auto_retrieve: false, collections: ['a'] } }).reads).toBe(false)
        expect(readAgentMemory({ memory: { enabled: false, collections: ['a'] } }).reads).toBe(false)
        expect(readAgentMemory(undefined)).toEqual({ collections: [], reads: false })
    })
    it('ignores junk and duplicates in the list', () => {
        expect(readAgentMemory({ memory: { collections: ['a', 'a', 3, '', null, 'b'] } }).collections).toEqual(['a', 'b'])
    })
})

describe('buildMemoryHealth', () => {
    const collections = [col('c-docs', 'product-docs', 1204), col('c-pricing', 'pricing-faq', 0), col('c-notes', 'meeting-notes', 52)]

    it('flags an empty collection an agent reads before every reply, and does not count it as read', () => {
        const h = buildMemoryHealth(collections, [agent('sales', reading(['c-pricing', 'c-docs']))])
        expect(h.attention).toEqual([expect.objectContaining({ kind: 'empty', key: 'empty:c-pricing' })])
        expect(h.readEveryReply.map((i) => i.collection.name)).toEqual(['product-docs'])
        expect(h.searchedCount).toBe(2)
    })

    it('flags an agent still linked to a collection id that is not in the list', () => {
        const h = buildMemoryHealth(collections, [agent('support', reading(['c-docs', 'c-deleted']))])
        const missing = h.attention.find((a) => a.kind === 'missing')
        expect(missing).toMatchObject({ agent: { id: 'support' }, missingIds: ['c-deleted'] })
        expect(h.byId.get('c-docs')?.readBy.map((a) => a.id)).toEqual(['support'])
    })

    it('puts a collection no agent names under not attached', () => {
        const h = buildMemoryHealth(collections, [agent('support', reading(['c-docs']))])
        expect(h.notAttached.map((i) => i.collection.name)).toEqual(['meeting-notes', 'pricing-faq'])
        expect(h.totalDocuments).toBe(1256)
    })

    it('keeps a link from an agent with retrieval off: it blocks delete, but the collection is not read', () => {
        const h = buildMemoryHealth(collections, [agent('quiet', { enabled: true, auto_retrieve: false, collections: ['c-notes'] })])
        const notes = h.byId.get('c-notes')
        expect(notes?.linkedBy.map((a) => a.id)).toEqual(['quiet'])
        expect(notes?.readBy).toEqual([])
        expect(h.attention).toEqual([expect.objectContaining({ kind: 'unread', key: 'unread:c-notes' })])
        expect(h.notAttached.map((i) => i.collection.id)).not.toContain('c-notes')
        expect(h.searchedCount).toBe(0)
    })

    it('lists every reader of a shared collection once per agent', () => {
        const h = buildMemoryHealth(collections, [agent('a', reading(['c-docs'])), agent('b', reading(['c-docs', 'c-docs']))])
        expect(h.byId.get('c-docs')?.readBy.map((a) => a.id)).toEqual(['a', 'b'])
    })
})

describe('withCollectionLink', () => {
    const full = {
        sandbox: { enabled: true, image: 'node:22', allowed_hosts: ['a.com'] },
        skills: ['x'],
        disabled_runtime_tools: ['bash'],
        memory: { enabled: true, scope: 'user', auto_retrieve: true, auto_retrieve_top_k: 7, auto_extract: true, collections: ['c1'] },
    }

    it('adds a link and keeps every other setting as it was', () => {
        const next = withCollectionLink(full, 'c2', true)
        expect(next).toEqual({ ...full, memory: { ...full.memory, collections: ['c1', 'c2'] } })
        // The input is not changed in place.
        expect(full.memory.collections).toEqual(['c1'])
    })

    it('does not add the same link twice', () => {
        expect((withCollectionLink(full, 'c1', true).memory as { collections: string[] }).collections).toEqual(['c1'])
    })

    it('removes a link and keeps the rest of memory', () => {
        const next = withCollectionLink({ ...full, memory: { ...full.memory, collections: ['c1', 'gone'] } }, 'gone', false)
        expect(next).toEqual(full)
    })

    it('drops the empty list the way the agent form does', () => {
        const next = withCollectionLink(full, 'c1', false)
        expect(next.memory).toEqual({ enabled: true, scope: 'user', auto_retrieve: true, auto_retrieve_top_k: 7, auto_extract: true })
        expect(next.sandbox).toEqual(full.sandbox)
    })

    it('turns retrieval on, and leaves fact extraction off, when the agent had no memory settings', () => {
        expect(withCollectionLink({ skills: ['x'] }, 'c1', true)).toEqual({
            skills: ['x'],
            memory: { enabled: true, auto_retrieve: true, auto_extract: false, collections: ['c1'] },
        })
        expect(withCollectionLink(undefined, 'c1', true).memory).toMatchObject({ enabled: true, collections: ['c1'] })
    })

    it('turns retrieval back on for an agent that had it off, keeping its own extraction choice', () => {
        const next = withCollectionLink({ memory: { enabled: false, auto_retrieve: false, auto_extract: true } }, 'c1', true)
        expect(next.memory).toEqual({ enabled: true, auto_retrieve: true, auto_extract: true, collections: ['c1'] })
    })

    it('removing a link from an agent with no memory settings changes nothing', () => {
        expect(withCollectionLink({ skills: ['x'] }, 'c1', false)).toEqual({ skills: ['x'] })
    })

    it('says when attaching will turn retrieval on', () => {
        expect(attachNote(full)).toBeUndefined()
        expect(attachNote({})).toMatch(/turns on/i)
    })
})

describe('previewVerdict', () => {
    it('counts passages, the best score and the weak ones', () => {
        expect(previewVerdict([{ score: 0.84 }, { score: 0.41 }, { score: 0.2 }])).toEqual({ count: 3, best: 0.84, weak: 2 })
        expect(previewVerdict([])).toEqual({ count: 0, best: 0, weak: 0 })
        // A negative best (an orthogonal match) is still the best, not 0.
        expect(previewVerdict([{ score: -0.2 }]).best).toBe(-0.2)
    })
    it('never prints a negative zero', () => {
        expect(formatScore(-0.0001)).toBe('0.00')
        expect(formatScore(0.836)).toBe('0.84')
    })
})
