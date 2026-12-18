import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    listCollections,
    getCollection,
    createCollection,
    deleteCollection,
    addDocuments,
    queryCollection,
    isMemoryTurnedOff,
    MemoryServiceError,
    type MemoryCollection,
    type MemorySearchResult,
    type NewDocument,
} from '@/server/memory'
import { getAgent, updateAgent, type AgentDefinition, type UpdateAgentParams } from '@/server/agents'
import { withCollectionLink } from '@/components/deployments/memory/memory-health'
import { useSession } from '@/hooks/auth/use-auth'

const COLLECTIONS_QUERY_KEY = ['memory-collections']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

// ─── Query Hooks ────────────────────────────────────────────────────

export function useCollections(): UseQueryResult<MemoryCollection[], Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...COLLECTIONS_QUERY_KEY, orgId],
        queryFn: () => listCollections(orgId),
        enabled: !!orgId,
        // "Turned off" is a setting, not a blip: retrying it only delays the
        // page that says how to turn memory on.
        retry: (count, err) => !isMemoryTurnedOff(err) && count < 2,
    })
}

export function useCollection(name: string): UseQueryResult<MemoryCollection, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...COLLECTIONS_QUERY_KEY, orgId, name],
        queryFn: () => getCollection(orgId, name),
        enabled: !!orgId && !!name,
        retry: (count, err) => !isMemoryTurnedOff(err) && !(err instanceof MemoryServiceError && err.status === 404) && count < 2,
    })
}

// ─── Mutation Hooks ─────────────────────────────────────────────────

export function useCreateCollection(): UseMutationResult<
    MemoryCollection,
    Error,
    { name: string; description?: string; embeddingModel?: string; embeddingDimension?: number; distanceMetric?: string }
> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => createCollection({ tenantId: orgId, ...params }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: COLLECTIONS_QUERY_KEY })
        },
    })
}

export function useDeleteCollection(): UseMutationResult<void, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (name: string) => deleteCollection(orgId, name),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: COLLECTIONS_QUERY_KEY })
        },
    })
}

export function useAddDocuments(): UseMutationResult<
    { documentIds: string[]; chunksCreated: number },
    Error,
    { collectionName: string; documents: NewDocument[]; chunkSize?: number }
> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => addDocuments({ tenantId: orgId, ...params }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: COLLECTIONS_QUERY_KEY })
        },
    })
}

export function useQueryCollection(): UseMutationResult<
    MemorySearchResult[],
    Error,
    { collectionName: string; query: string; topK?: number; minScore?: number }
> {
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => queryCollection({ tenantId: orgId, ...params }),
    })
}

// ─── Agent links ────────────────────────────────────────────────────

const AGENTS_QUERY_KEY = ['agents']

// One write at a time per agent: UpdateAgent replaces the whole config, so
// two quick edits that both read the old config would undo each other.
const agentWrites = new Map<string, Promise<unknown>>()

function serialised<T>(agentId: string, run: () => Promise<T>): Promise<T> {
    const previous = agentWrites.get(agentId) ?? Promise.resolve()
    const next = previous.catch(() => undefined).then(run)
    agentWrites.set(agentId, next)
    const cleanup = () => {
        if (agentWrites.get(agentId) === next) agentWrites.delete(agentId)
    }
    // finally() produces a second rejected promise on a failed edit.
    void next.then(cleanup, cleanup)
    return next
}

export interface CollectionLinkChange {
    agentId: string
    collectionId: string
    /** True attaches the collection to the agent; false removes the link. */
    linked: boolean
}

/**
 * Attach a collection to an agent, or remove the link, through the same
 * UpdateAgent call the agent form uses. The agent is read fresh before each
 * write and only `config.memory` changes; everything else in the config is
 * sent back as it was (see withCollectionLink).
 */
export function useCollectionLink(): UseMutationResult<AgentDefinition, Error, CollectionLinkChange> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: ({ agentId, collectionId, linked }) =>
            serialised(JSON.stringify([orgId, agentId]), async () => {
                const fresh = (await getAgent(agentId, orgId)).agent
                if (!fresh) throw new Error('This agent no longer exists.')
                const config = withCollectionLink(fresh.config, collectionId, linked)
                await updateAgent({
                    tenantId: orgId,
                    id: agentId,
                    config: config as UpdateAgentParams['config'],
                })
                return { ...fresh, config: config as AgentDefinition['config'] } as AgentDefinition
            }),
        onSuccess: (agent) => {
            // The list is read from a projection that lags the write, so
            // show the new link now and refetch once it has caught up.
            queryClient.setQueriesData({ queryKey: [...AGENTS_QUERY_KEY, orgId] }, (data: unknown) => {
                if (Array.isArray(data)) return data.map((a: AgentDefinition) => (a.id === agent.id ? { ...a, config: agent.config } : a))
                if (data && typeof data === 'object' && (data as AgentDefinition).id === agent.id) return { ...(data as AgentDefinition), config: agent.config }
                return data
            })
            setTimeout(() => {
                queryClient.invalidateQueries({ queryKey: [...AGENTS_QUERY_KEY, orgId] })
            }, 800)
        },
    })
}
