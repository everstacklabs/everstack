import { useQuery, useMutation, useQueryClient, type UseMutationResult, type UseQueryResult } from '@tanstack/react-query'
import {
    listAgents,
    getAgent,
    createAgent,
    updateAgent,
    deleteAgent,
    createSession,
    listSessions,
    getSession,
    cancelSession,
    completeSession,
    listReviews,
    submitReview,
    type ListAgentsParams,
    type CreateAgentParams,
    type UpdateAgentParams,
    type CreateSessionParams,
    type ListSessionsParams,
    type ListReviewsParams,
    type SubmitReviewParams,
    type AgentDefinition,
    type AgentSession,
    type ApprovalReview,
    ApprovalReviewStatus,
    SessionStatus,
} from '@/server/agents'
import type {
    CreateAgentResponse,
    UpdateAgentResponse,
    DeleteAgentResponse,
    CreateSessionResponse,
    CancelSessionResponse,
    CompleteSessionResponse,
    SubmitReviewResponse,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
import { useSession } from '@/hooks/auth/use-auth'
import { useState, useCallback, useRef, useEffect } from 'react'
import { getApiBaseUrl } from '@/lib/api-url'

const AGENTS_QUERY_KEY = ['agents']
const SESSIONS_QUERY_KEY = ['agent-sessions']
const REVIEWS_QUERY_KEY = ['agent-reviews']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

// ─── Agent Query Hooks ──────────────────────────────────────────────

export function useAgents(params: Omit<ListAgentsParams, 'tenantId'> = {}): UseQueryResult<AgentDefinition[], Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...AGENTS_QUERY_KEY, orgId, params],
        queryFn: async () => {
            const response = await listAgents({ ...params, tenantId: orgId })
            return response.agents ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useAgent(id: string): UseQueryResult<AgentDefinition | undefined, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...AGENTS_QUERY_KEY, orgId, id],
        queryFn: async () => {
            if (!id) return undefined
            const response = await getAgent(id, orgId)
            return response.agent
        },
        enabled: !!id && !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

// ─── Agent Mutation Hooks ───────────────────────────────────────────

export function useCreateAgent(): UseMutationResult<CreateAgentResponse, Error, Omit<CreateAgentParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => createAgent({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: AGENTS_QUERY_KEY })
        },
    })
}

export function useUpdateAgent(): UseMutationResult<UpdateAgentResponse, Error, Omit<UpdateAgentParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => updateAgent({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: AGENTS_QUERY_KEY })
        },
    })
}

export function useDeleteAgent(): UseMutationResult<DeleteAgentResponse, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (id) => deleteAgent(id, orgId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: AGENTS_QUERY_KEY })
        },
    })
}

// ─── Session Query Hooks ────────────────────────────────────────────

export function useSessions(params: Omit<ListSessionsParams, 'tenantId'> = {}): UseQueryResult<AgentSession[], Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...SESSIONS_QUERY_KEY, orgId, params],
        queryFn: async () => {
            const response = await listSessions({ ...params, tenantId: orgId })
            return response.sessions ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useSession_(id: string): UseQueryResult<AgentSession | undefined, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...SESSIONS_QUERY_KEY, orgId, id],
        queryFn: async () => {
            if (!id) return undefined
            const response = await getSession(id, orgId)
            return response.session
        },
        enabled: !!id && !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function useCancelSession(): UseMutationResult<CancelSessionResponse, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (sessionId) => cancelSession(sessionId, orgId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        },
    })
}

export function useCompleteSession(): UseMutationResult<CompleteSessionResponse, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (sessionId) => completeSession(sessionId, orgId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        },
    })
}

export function useCreateSession(): UseMutationResult<CreateSessionResponse, Error, Omit<CreateSessionParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => createSession({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        },
    })
}

// ─── Review Hooks ───────────────────────────────────────────────────

export function useReviews(params: Omit<ListReviewsParams, 'tenantId'> = {}): UseQueryResult<ApprovalReview[], Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...REVIEWS_QUERY_KEY, orgId, params],
        queryFn: async () => {
            const response = await listReviews({ ...params, tenantId: orgId })
            return response.reviews ?? []
        },
        enabled: !!orgId,
        refetchOnWindowFocus: true,
        refetchOnMount: true,
        staleTime: 0,
    })
}

export function usePendingReviews(): UseQueryResult<ApprovalReview[], Error> {
    return useReviews({ status: ApprovalReviewStatus.PENDING })
}

export function useSubmitReview(): UseMutationResult<SubmitReviewResponse, Error, Omit<SubmitReviewParams, 'tenantId'>> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params) => submitReview({ ...params, tenantId: orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: REVIEWS_QUERY_KEY })
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        },
    })
}

// ─── SSE Streaming Hook ─────────────────────────────────────────────

export interface AgentStreamEvent {
    type: string
    sessionId: string
    turnNumber: number
    textDelta: string
    toolCallId: string
    toolName: string
    toolArgs: string
    toolResult: string
    toolSuccess: boolean
    toolDurationMs: number
    finishReason: string
    error: string
    promptTokens: number
    completionTokens: number
    totalTokens: number
    reviewId: string
    approvalAction: string
    pendingToolCalls: Array<{ toolCallId: string; toolName: string; toolArgs: string }>
    sandboxId: string
    sandboxExitCode: number
    sandboxDurationMs: number
    fallbackFromModel: string
    fallbackToModel: string
    fallbackAttempt: number
}

/** Shared SSE line parser — reads an SSE body stream and dispatches parsed events. */
async function consumeSSEStream(
    response: Response,
    onEvent: (event: AgentStreamEvent) => void,
    signal?: AbortSignal,
    debugLabel = 'sse',
) {
    if (!response.body) return

    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let chunkCount = 0
    let eventCount = 0

    try {
        while (true) {
            const { done, value } = await reader.read()
            if (done) {
                console.log(`[${debugLabel}] Stream done. Total chunks:`, chunkCount, 'events:', eventCount)
                break
            }

            chunkCount++
            const chunk = decoder.decode(value, { stream: true })
            buffer += chunk

            if (chunkCount <= 3) {
                console.log(`[${debugLabel}] Chunk`, chunkCount, ':', chunk.substring(0, 200))
            }

            const lines = buffer.split('\n')
            buffer = lines.pop() ?? ''

            for (const line of lines) {
                if (!line.startsWith('data: ')) continue
                const jsonStr = line.slice(6).trim()
                if (!jsonStr || jsonStr === '[DONE]') continue

                try {
                    const event = JSON.parse(jsonStr) as AgentStreamEvent
                    eventCount++
                    if (eventCount <= 5) {
                        console.log(`[${debugLabel}] Event`, eventCount, ':', event.type)
                    }
                    onEvent(event)
                } catch (parseErr) {
                    console.warn(`[${debugLabel}] Failed to parse JSON:`, jsonStr.substring(0, 100), parseErr)
                }
            }
        }
    } finally {
        // Cancel the reader if the signal was aborted (e.g. component unmount)
        if (signal?.aborted) {
            reader.cancel().catch(() => {})
        }
    }
}

export function useSessionEvents(sessionId: string, sessionStatus?: number) {
    const [events, setEvents] = useState<AgentStreamEvent[]>([])
    const [isStreaming, setIsStreaming] = useState(false)
    const abortRef = useRef<AbortController | null>(null)
    const subscribeAbortRef = useRef<AbortController | null>(null)
    const orgId = useOrganizationId()
    const queryClient = useQueryClient()

    // Auto-subscribe to events when session is RUNNING on mount (reconnect).
    const isSessionRunning = sessionStatus === SessionStatus.RUNNING
    useEffect(() => {
        if (!isSessionRunning || !sessionId || isStreaming) return

        const baseUrl = getApiBaseUrl()
        const url = `${baseUrl}/v1/agents/sessions/${sessionId}/events/subscribe`

        const controller = new AbortController()
        subscribeAbortRef.current = controller

        console.log('[useSessionEvents] Auto-subscribing to running session:', sessionId)
        setIsStreaming(true)

        ;(async () => {
            try {
                const response = await fetch(url, {
                    method: 'GET',
                    signal: controller.signal,
                })

                if (response.status === 204) {
                    // Session is not running on this instance — nothing to stream
                    console.log('[useSessionEvents] Session not running (204), skipping subscribe')
                    setIsStreaming(false)
                    return
                }

                if (!response.ok || !response.body) {
                    console.warn('[useSessionEvents] Subscribe failed:', response.status)
                    setIsStreaming(false)
                    return
                }

                await consumeSSEStream(
                    response,
                    (event) => setEvents((prev) => [...prev, event]),
                    controller.signal,
                    'subscribe',
                )
            } catch (err) {
                if ((err as Error).name !== 'AbortError') {
                    console.error('[useSessionEvents] Subscribe error:', err)
                }
            } finally {
                setIsStreaming(false)
                subscribeAbortRef.current = null
                queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
            }
        })()

        return () => {
            controller.abort()
        }
    // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [isSessionRunning, sessionId])

    const startTurn = useCallback(async (userInput: string) => {
        if (!sessionId || !orgId) return

        // Abort any active subscribe stream before starting a new turn
        subscribeAbortRef.current?.abort()

        console.log('[useSessionEvents] Starting turn for session:', sessionId)

        // Clear events from the previous turn right as the new stream starts
        setEvents([])
        setIsStreaming(true)

        const baseUrl = getApiBaseUrl()
        const url = `${baseUrl}/v1/agents/sessions/${sessionId}/turns/stream`

        abortRef.current = new AbortController()

        try {
            console.log('[useSessionEvents] Sending request to:', url)
            const response = await fetch(url, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    tenant_id: orgId,
                    user_input: userInput,
                    enable_streaming: true,
                }),
                signal: abortRef.current.signal,
            })

            console.log('[useSessionEvents] Response status:', response.status, 'ok:', response.ok, 'has body:', !!response.body)

            if (!response.ok || !response.body) {
                console.error('[useSessionEvents] Bad response, stopping')
                setIsStreaming(false)
                return
            }

            await consumeSSEStream(
                response,
                (event) => setEvents((prev) => [...prev, event]),
                abortRef.current.signal,
                'startTurn',
            )
        } catch (err) {
            if ((err as Error).name !== 'AbortError') {
                console.error('[useSessionEvents] SSE stream error:', err)
            }
        } finally {
            console.log('[useSessionEvents] Finalizing, invalidating queries')
            setIsStreaming(false)
            abortRef.current = null
            // Refetch session data so new turns appear in the timeline
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        }
    }, [sessionId, orgId, queryClient])

    const stopStream = useCallback(() => {
        abortRef.current?.abort()
        subscribeAbortRef.current?.abort()
    }, [])

    const clearEvents = useCallback(() => {
        setEvents([])
    }, [])

    return { events, isStreaming, startTurn, stopStream, clearEvents }
}
