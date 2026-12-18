/**
 * Which agents read which collection, and what needs a look. The page joins
 * ListCollections to ListAgents in the browser on each agent's
 * `config.memory.collections` (collection ids, written by the agent form's
 * "Auto-RAG collections"). Pure, so the grouping is tested without a page.
 *
 * The runtime (internal/agents/memory/provider.go) only searches an agent's
 * collections when `memory.enabled` is true and `memory.auto_retrieve` is not
 * false (a missing key means on). It reads snake_case keys only.
 */
import type { MemoryCollection, MemorySearchResult } from '@/server/memory'

/** The fields of an agent the join needs. AgentDefinition fits. */
export interface AgentLike {
    id: string
    name: string
    config?: unknown
}

export interface AgentRef {
    id: string
    name: string
    /** Searches its collections before every reply. */
    reads: boolean
}

export interface CollectionHealth {
    collection: MemoryCollection
    /** Every agent whose settings name this collection: what blocks a delete. */
    linkedBy: AgentRef[]
    /** The linked agents that actually search it before each reply. */
    readBy: AgentRef[]
}

export type Attention =
    /** Read before every reply, but holds nothing. */
    | { kind: 'empty'; key: string; item: CollectionHealth }
    /** Linked in agents' settings, but none of them searches automatically. */
    | { kind: 'unread'; key: string; item: CollectionHealth }
    /** An agent's settings name a collection that is not in the list. */
    | { kind: 'missing'; key: string; agent: AgentRef; missingIds: string[] }

export interface MemoryHealth {
    attention: Attention[]
    readEveryReply: CollectionHealth[]
    notAttached: CollectionHealth[]
    byId: Map<string, CollectionHealth>
    totalDocuments: number
    /** Collections at least one agent searches automatically, empty ones included. */
    searchedCount: number
}

type Obj = Record<string, unknown>

const isObj = (v: unknown): v is Obj => !!v && typeof v === 'object' && !Array.isArray(v)

/** What one agent's memory settings say about collections. */
export function readAgentMemory(config: unknown): { collections: string[]; reads: boolean } {
    const mem = isObj(config) && isObj(config.memory) ? config.memory : undefined
    if (!mem) return { collections: [], reads: false }
    const collections = Array.isArray(mem.collections)
        ? [...new Set(mem.collections.filter((c): c is string => typeof c === 'string' && c !== ''))]
        : []
    return { collections, reads: mem.enabled === true && mem.auto_retrieve !== false }
}

export function buildMemoryHealth(collections: MemoryCollection[], agents: AgentLike[]): MemoryHealth {
    const byId = new Map<string, CollectionHealth>()
    for (const collection of collections) byId.set(collection.id, { collection, linkedBy: [], readBy: [] })

    const attention: Attention[] = []
    const missing: Attention[] = []
    for (const agent of agents) {
        const { collections: ids, reads } = readAgentMemory(agent.config)
        const ref: AgentRef = { id: agent.id, name: agent.name || agent.id, reads }
        const gone: string[] = []
        for (const id of ids) {
            const item = byId.get(id)
            if (!item) {
                gone.push(id)
                continue
            }
            item.linkedBy.push(ref)
            if (reads) item.readBy.push(ref)
        }
        if (gone.length > 0) missing.push({ kind: 'missing', key: `missing:${agent.id}`, agent: ref, missingIds: gone })
    }

    const readEveryReply: CollectionHealth[] = []
    const notAttached: CollectionHealth[] = []
    for (const item of byId.values()) {
        if (item.readBy.length > 0) {
            if (item.collection.documentCount === 0) attention.push({ kind: 'empty', key: `empty:${item.collection.id}`, item })
            else readEveryReply.push(item)
        } else if (item.linkedBy.length > 0) {
            attention.push({ kind: 'unread', key: `unread:${item.collection.id}`, item })
        } else {
            notAttached.push(item)
        }
    }
    attention.push(...missing)

    const byName = (a: CollectionHealth, b: CollectionHealth) => a.collection.name.localeCompare(b.collection.name)
    readEveryReply.sort(byName)
    notAttached.sort(byName)

    return {
        attention,
        readEveryReply,
        notAttached,
        byId,
        totalDocuments: collections.reduce((n, c) => n + c.documentCount, 0),
        searchedCount: [...byId.values()].filter((i) => i.readBy.length > 0).length,
    }
}

/**
 * An agent's config with one collection link added or removed. Everything
 * else in the config is kept as it was: UpdateAgent replaces the config as a
 * whole, so this is a read-modify-write of the full object.
 *
 * Attaching means "search this before every reply", so it also turns
 * automatic retrieval on when the agent had memory off or retrieval
 * disabled. When it has to turn memory on, it writes `auto_extract: false`
 * unless the agent already chose, because the runtime defaults a missing
 * `auto_extract` to on and attaching a collection should not start saving
 * facts from conversations.
 */
export function withCollectionLink(config: unknown, collectionId: string, linked: boolean): Obj {
    const next: Obj = isObj(config) ? (JSON.parse(JSON.stringify(config)) as Obj) : {}
    const mem = isObj(next.memory) ? next.memory : undefined
    const current = readAgentMemory(next).collections

    if (linked) {
        if (!mem) {
            next.memory = { enabled: true, auto_retrieve: true, auto_extract: false, collections: [collectionId] }
            return next
        }
        mem.collections = current.includes(collectionId) ? current : [...current, collectionId]
        if (mem.enabled !== true) {
            mem.enabled = true
            if (!('auto_extract' in mem)) mem.auto_extract = false
        }
        if (mem.auto_retrieve === false) mem.auto_retrieve = true
        return next
    }

    if (!mem) return next
    const rest = current.filter((c) => c !== collectionId)
    // The agent form leaves the key out when nothing is selected.
    if (rest.length > 0) mem.collections = rest
    else delete mem.collections
    return next
}

/** What attaching would change for this agent, said in its checklist row. */
export function attachNote(config: unknown): string | undefined {
    return readAgentMemory(config).reads ? undefined : 'Turns on automatic retrieval for this agent'
}

/** Below this a passage is a weak match: the threshold the old playground used. */
export const WEAK_SCORE = 0.5

export function previewVerdict(results: Pick<MemorySearchResult, 'score'>[]): { count: number; best: number; weak: number } {
    return {
        count: results.length,
        best: results.length === 0 ? 0 : Math.max(...results.map((r) => r.score)),
        weak: results.filter((r) => r.score < WEAK_SCORE).length,
    }
}

export function plural(n: number, one: string, many = `${one}s`): string {
    return `${n.toLocaleString()} ${n === 1 ? one : many}`
}

/** "a", "a and b", "a, b and c". */
export function joinNames(names: string[]): string {
    if (names.length <= 1) return names[0] ?? ''
    return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/** Two decimals, and never "-0.00". */
export function formatScore(score: number): string {
    const fixed = score.toFixed(2)
    return fixed === '-0.00' ? '0.00' : fixed
}
