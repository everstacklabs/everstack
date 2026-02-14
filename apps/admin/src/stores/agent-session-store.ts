import { create } from 'zustand'
import { devtools } from 'zustand/middleware'
import { consumeSSEStream, type AgentStreamEvent } from '@/lib/sse-utils'
import { getApiBaseUrl } from '@/lib/api-url'
import type { QueryClient } from '@tanstack/react-query'

const SESSIONS_QUERY_KEY = ['agent-sessions']

const MAX_EVENTS_PER_SESSION = 2000

export interface ToolResultCacheEntry {
    toolResult?: string
    toolSuccess?: boolean
    toolDurationMs?: number
    sandboxId?: string
    sandboxExitCode?: number
    sandboxDurationMs?: number
    sandboxParentDurationMs?: number
}

interface SessionEntry {
    events: AgentStreamEvent[]
    toolResultsCache: Record<string, ToolResultCacheEntry>
    exposedURLs: Record<number, string>
    isStreaming: boolean
    subscribeAbort: AbortController | null
    turnAbort: AbortController | null
    stoppedByUser: boolean
    lastActiveAt: number
}

interface AgentSessionState {
    sessions: Record<string, SessionEntry>

    subscribe: (sessionId: string, sessionStatus: number, queryClient: QueryClient) => void
    startTurn: (sessionId: string, orgId: string, userInput: string, queryClient: QueryClient) => Promise<void>
    stopStream: (sessionId: string, orgId: string, queryClient: QueryClient) => Promise<void>
    clearEvents: (sessionId: string) => void
    updateToolResultsCache: (sessionId: string, entries: Record<string, ToolResultCacheEntry>) => void
    removeSession: (sessionId: string) => void
    getActiveSessionIds: () => string[]
}

function createDefaultEntry(): SessionEntry {
    return {
        events: [],
        toolResultsCache: {},
        exposedURLs: {},
        isStreaming: false,
        subscribeAbort: null,
        turnAbort: null,
        stoppedByUser: false,
        lastActiveAt: 0,
    }
}

function ensureEntry(sessions: Record<string, SessionEntry>, id: string): Record<string, SessionEntry> {
    if (sessions[id]) return sessions
    return { ...sessions, [id]: createDefaultEntry() }
}

/** Prune events to MAX_EVENTS_PER_SESSION, dropping older llm.chunk events first. */
function pruneEvents(events: AgentStreamEvent[]): AgentStreamEvent[] {
    if (events.length <= MAX_EVENTS_PER_SESSION) return events

    // Separate chunks from non-chunks
    const chunks: AgentStreamEvent[] = []
    const nonChunks: AgentStreamEvent[] = []
    for (const e of events) {
        if (e.type === 'llm.chunk') chunks.push(e)
        else nonChunks.push(e)
    }

    // If dropping all old chunks is enough, keep the newest chunks to fill remaining capacity
    const capacity = MAX_EVENTS_PER_SESSION - nonChunks.length
    if (capacity <= 0) {
        // Extremely unlikely — just keep the tail
        return events.slice(-MAX_EVENTS_PER_SESSION)
    }

    // Keep only the most recent chunks
    const keptChunks = chunks.slice(-capacity)

    // Re-interleave by original order (non-chunks retain position, chunks fill in)
    const keptChunkSet = new Set(keptChunks)
    const result: AgentStreamEvent[] = []
    for (const e of events) {
        if (e.type === 'llm.chunk') {
            if (keptChunkSet.has(e)) result.push(e)
        } else {
            result.push(e)
        }
    }
    return result
}

// SessionStatus.RUNNING from the proto enum
const SESSION_STATUS_RUNNING = 2

export const useAgentSessionStore = create<AgentSessionState>()(
    devtools(
        (set, get) => ({
            sessions: {},

            subscribe: (sessionId, sessionStatus, queryClient) => {
                if (sessionStatus !== SESSION_STATUS_RUNNING) return

                const state = get()
                const existing = state.sessions[sessionId]

                // Idempotent: already streaming via subscribe or turn → skip
                if (existing?.isStreaming) return

                const controller = new AbortController()

                // Mark streaming immediately
                set((s) => {
                    const sessions = ensureEntry(s.sessions, sessionId)
                    return {
                        sessions: {
                            ...sessions,
                            [sessionId]: {
                                ...sessions[sessionId],
                                isStreaming: true,
                                subscribeAbort: controller,
                                lastActiveAt: Date.now(),
                            },
                        },
                    }
                })

                const baseUrl = getApiBaseUrl()
                const url = `${baseUrl}/v1/agents/sessions/${sessionId}/events/subscribe`

                console.log('[agent-session-store] Subscribing to session:', sessionId)

                ;(async () => {
                    try {
                        const response = await fetch(url, {
                            method: 'GET',
                            signal: controller.signal,
                        })

                        if (response.status === 204) {
                            console.log('[agent-session-store] Session not running (204), skipping subscribe')
                            set((s) => ({
                                sessions: {
                                    ...s.sessions,
                                    [sessionId]: {
                                        ...(s.sessions[sessionId] ?? createDefaultEntry()),
                                        isStreaming: false,
                                        subscribeAbort: null,
                                    },
                                },
                            }))
                            return
                        }

                        if (!response.ok || !response.body) {
                            console.warn('[agent-session-store] Subscribe failed:', response.status)
                            set((s) => ({
                                sessions: {
                                    ...s.sessions,
                                    [sessionId]: {
                                        ...(s.sessions[sessionId] ?? createDefaultEntry()),
                                        isStreaming: false,
                                        subscribeAbort: null,
                                    },
                                },
                            }))
                            return
                        }

                        await consumeSSEStream(
                            response,
                            (event) => {
                                set((s) => {
                                    const entry = s.sessions[sessionId] ?? createDefaultEntry()
                                    const newEvents = pruneEvents([...entry.events, event])
                                    let exposedURLs = entry.exposedURLs
                                    if (event.type === 'sandbox.port.expose' && event.data?.url && event.data?.port) {
                                        exposedURLs = { ...exposedURLs, [event.data.port as number]: event.data.url as string }
                                    }
                                    return {
                                        sessions: {
                                            ...s.sessions,
                                            [sessionId]: {
                                                ...entry,
                                                events: newEvents,
                                                exposedURLs,
                                                lastActiveAt: Date.now(),
                                            },
                                        },
                                    }
                                })
                            },
                            controller.signal,
                            'subscribe',
                        )
                    } catch (err) {
                        if ((err as Error).name !== 'AbortError') {
                            console.error('[agent-session-store] Subscribe error:', err)
                        }
                    } finally {
                        const entry = get().sessions[sessionId]
                        const stoppedByUser = entry?.stoppedByUser ?? false

                        set((s) => ({
                            sessions: {
                                ...s.sessions,
                                [sessionId]: {
                                    ...(s.sessions[sessionId] ?? createDefaultEntry()),
                                    isStreaming: false,
                                    subscribeAbort: null,
                                    stoppedByUser: false,
                                },
                            },
                        }))

                        if (!stoppedByUser) {
                            // Delay invalidation to give the async CQRS projection
                            // time to persist turns to the read-model table before
                            // the refetch happens.
                            setTimeout(() => {
                                queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
                            }, 1000)
                        }
                    }
                })()
            },

            startTurn: async (sessionId, orgId, userInput, queryClient) => {
                if (!sessionId || !orgId) return

                const state = get()
                const existing = state.sessions[sessionId]

                // Abort any active subscribe stream before starting a new turn
                existing?.subscribeAbort?.abort()

                const turnController = new AbortController()

                // Clear events and start streaming
                set((s) => {
                    const sessions = ensureEntry(s.sessions, sessionId)
                    return {
                        sessions: {
                            ...sessions,
                            [sessionId]: {
                                ...sessions[sessionId],
                                events: [],
                                isStreaming: true,
                                subscribeAbort: null,
                                turnAbort: turnController,
                                stoppedByUser: false,
                                lastActiveAt: Date.now(),
                            },
                        },
                    }
                })

                const baseUrl = getApiBaseUrl()
                const url = `${baseUrl}/v1/agents/sessions/${sessionId}/turns/stream`

                console.log('[agent-session-store] Starting turn for session:', sessionId)

                try {
                    const response = await fetch(url, {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({
                            tenant_id: orgId,
                            user_input: userInput,
                            enable_streaming: true,
                        }),
                        signal: turnController.signal,
                    })

                    if (!response.ok || !response.body) {
                        console.error('[agent-session-store] Bad response:', response.status)
                        set((s) => ({
                            sessions: {
                                ...s.sessions,
                                [sessionId]: {
                                    ...(s.sessions[sessionId] ?? createDefaultEntry()),
                                    isStreaming: false,
                                    turnAbort: null,
                                },
                            },
                        }))
                        return
                    }

                    await consumeSSEStream(
                        response,
                        (event) => {
                            set((s) => {
                                const entry = s.sessions[sessionId] ?? createDefaultEntry()
                                const newEvents = pruneEvents([...entry.events, event])
                                let exposedURLs = entry.exposedURLs
                                if (event.type === 'sandbox.port.expose' && event.data?.url && event.data?.port) {
                                    exposedURLs = { ...exposedURLs, [event.data.port as number]: event.data.url as string }
                                }
                                return {
                                    sessions: {
                                        ...s.sessions,
                                        [sessionId]: {
                                            ...entry,
                                            events: newEvents,
                                            exposedURLs,
                                            lastActiveAt: Date.now(),
                                        },
                                    },
                                }
                            })
                        },
                        turnController.signal,
                        'startTurn',
                    )
                } catch (err) {
                    if ((err as Error).name !== 'AbortError') {
                        console.error('[agent-session-store] startTurn error:', err)
                    }
                } finally {
                    const entry = get().sessions[sessionId]
                    const stoppedByUser = entry?.stoppedByUser ?? false

                    set((s) => ({
                        sessions: {
                            ...s.sessions,
                            [sessionId]: {
                                ...(s.sessions[sessionId] ?? createDefaultEntry()),
                                isStreaming: false,
                                turnAbort: null,
                                stoppedByUser: false,
                            },
                        },
                    }))

                    if (!stoppedByUser) {
                        // Delay invalidation to give the async CQRS projection
                        // time to persist turns to the read-model table before
                        // the refetch happens.
                        setTimeout(() => {
                            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
                        }, 1000)
                    }
                }
            },

            stopStream: async (sessionId, orgId, queryClient) => {
                set((s) => {
                    const entry = s.sessions[sessionId]
                    if (!entry) return s

                    entry.subscribeAbort?.abort()
                    entry.turnAbort?.abort()

                    return {
                        sessions: {
                            ...s.sessions,
                            [sessionId]: {
                                ...entry,
                                stoppedByUser: true,
                            },
                        },
                    }
                })

                if (orgId) {
                    const baseUrl = getApiBaseUrl()
                    const url = `${baseUrl}/v1/agents/sessions/${sessionId}/turns/stop`
                    try {
                        await fetch(url, {
                            method: 'POST',
                            headers: { 'Content-Type': 'application/json' },
                            body: JSON.stringify({ tenant_id: orgId }),
                        })
                    } catch (err) {
                        console.error('[agent-session-store] stopStream interrupt error:', err)
                    }
                }

                // The turn projection is async; give it a moment, then refresh.
                setTimeout(() => {
                    queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
                }, 1000)
            },

            clearEvents: (sessionId) => {
                set((s) => {
                    const entry = s.sessions[sessionId]
                    if (!entry) return s
                    return {
                        sessions: {
                            ...s.sessions,
                            [sessionId]: { ...entry, events: [] },
                        },
                    }
                })
            },

            updateToolResultsCache: (sessionId, entries) => {
                set((s) => {
                    const entry = s.sessions[sessionId]
                    if (!entry) return s
                    return {
                        sessions: {
                            ...s.sessions,
                            [sessionId]: {
                                ...entry,
                                toolResultsCache: { ...entry.toolResultsCache, ...entries },
                            },
                        },
                    }
                })
            },

            removeSession: (sessionId) => {
                set((s) => {
                    const entry = s.sessions[sessionId]
                    if (entry) {
                        entry.subscribeAbort?.abort()
                        entry.turnAbort?.abort()
                    }
                    const { [sessionId]: _, ...rest } = s.sessions
                    return { sessions: rest }
                })
            },

            getActiveSessionIds: () => {
                const sessions = get().sessions
                return Object.keys(sessions).filter((id) => sessions[id].isStreaming)
            },
        }),
        { name: 'agent-session-store' },
    ),
)
