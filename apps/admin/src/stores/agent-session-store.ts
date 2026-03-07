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
  subscribeRetries: number
  subscribeAbort: AbortController | null
  turnAbort: AbortController | null
  stoppedByUser: boolean
  lastActiveAt: number
  // Audio controls state
  ttsEnabled: boolean
  sttRecording: boolean
  selectedVoiceProfileId: string | null
}

/** Mutable dedup Sets stored outside Zustand to avoid O(N) cloning per event. */
const seenEventsMap = new Map<string, Set<string>>()

/** Build a deduplication key for an event. High-frequency chunk events use a
 *  sequence-based key (type + toolCallId + truncated delta) since they lack
 *  unique identifiers. All other events key on their distinguishing fields. */
function eventDedupeKey(e: AgentStreamEvent): string {
  if (e.type === 'llm.chunk') {
    // Chunks are high-frequency; use turn + position hint to dedup replays.
    // Two identical chunks in the same turn are extremely unlikely.
    return `${e.type}:${e.turnNumber}:${e.toolCallId}:${e.textDelta?.slice(0, 32)}`
  }
  if (e.type === 'tool_call.start' || e.type === 'tool_call.end') {
    return `${e.type}:${e.turnNumber}:${e.toolCallId}:${e.toolName}`
  }
  // Generic: combine type + turn + toolCallId + toolName + key data fields
  return `${e.type}:${e.turnNumber}:${e.toolCallId}:${e.toolName}:${e.finishReason}:${e.reviewId}:${e.userInputId}`
}

interface AgentSessionState {
  sessions: Record<string, SessionEntry>

  subscribe: (
    sessionId: string,
    sessionStatus: number,
    queryClient: QueryClient,
  ) => void
  startTurn: (
    sessionId: string,
    orgId: string,
    userInput: string,
    queryClient: QueryClient,
    options?: { enableWebSearch?: boolean },
  ) => Promise<void>
  stopStream: (
    sessionId: string,
    orgId: string,
    queryClient: QueryClient,
  ) => Promise<void>
  clearEvents: (sessionId: string) => void
  updateToolResultsCache: (
    sessionId: string,
    entries: Record<string, ToolResultCacheEntry>,
  ) => void
  removeSession: (sessionId: string) => void
  getActiveSessionIds: () => string[]
  toggleTTS: (sessionId: string) => void
  setVoiceProfile: (sessionId: string, profileId: string | null) => void

  /** Create a new trooper session and stream SSE events. Returns the new session ID. */
  startTrooperSession: (
    trooperId: string,
    tenantId: string,
    userInput: string,
    queryClient: QueryClient,
    onSessionResolved?: (sessionId: string) => void,
  ) => Promise<string | null>
  /** Send a follow-up message to an existing trooper session. */
  runTrooperTurn: (
    sessionId: string,
    tenantId: string,
    userInput: string,
    queryClient: QueryClient,
  ) => Promise<void>
}

function createDefaultEntry(): SessionEntry {
  return {
    events: [],
    toolResultsCache: {},
    exposedURLs: {},
    isStreaming: false,
    subscribeRetries: 0,
    subscribeAbort: null,
    turnAbort: null,
    stoppedByUser: false,
    lastActiveAt: 0,
    ttsEnabled: false,
    sttRecording: false,
    selectedVoiceProfileId: null,
  }
}

function ensureEntry(
  sessions: Record<string, SessionEntry>,
  id: string,
): Record<string, SessionEntry> {
  if (sessions[id]) return sessions
  return { ...sessions, [id]: createDefaultEntry() }
}

/** Append an event to the entry, skipping duplicates and pruning if needed. Returns a new entry (immutable).
 *  Dedup Set is stored in the module-level seenEventsMap to avoid cloning it into every Zustand snapshot. */
function appendEvent(sessionId: string, entry: SessionEntry, event: AgentStreamEvent): SessionEntry {
  const key = eventDedupeKey(event)
  let seen = seenEventsMap.get(sessionId)
  if (!seen) {
    seen = new Set()
    seenEventsMap.set(sessionId, seen)
  }
  if (seen.has(key)) {
    return entry // duplicate — skip
  }
  seen.add(key)
  const newEvents = pruneEvents([...entry.events, event])
  return { ...entry, events: newEvents }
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

/** Batches rapid SSE events into a single Zustand set() call per microtask.
 *  Reduces store updates from N events/sec to ~1 batched update per frame. */
function createEventBatcher(
  sessionId: string,
  set: (fn: (s: AgentSessionState) => Partial<AgentSessionState>) => void,
) {
  let pending: AgentStreamEvent[] = []
  let scheduled = false

  return (event: AgentStreamEvent) => {
    pending.push(event)
    if (scheduled) return
    scheduled = true
    queueMicrotask(() => {
      const batch = pending
      pending = []
      scheduled = false

      set((s) => {
        let entry = s.sessions[sessionId] ?? createDefaultEntry()
        let changed = false
        let exposedURLs = entry.exposedURLs

        for (const evt of batch) {
          const updated = appendEvent(sessionId, entry, evt)
          if (updated !== entry) {
            entry = updated
            changed = true
            if (
              evt.type === 'sandbox.port.expose' &&
              evt.data?.url &&
              evt.data?.port
            ) {
              exposedURLs = {
                ...exposedURLs,
                [evt.data.port as number]: evt.data.url as string,
              }
            }
          }
        }

        if (!changed) return s

        return {
          sessions: {
            ...s.sessions,
            [sessionId]: {
              ...entry,
              exposedURLs,
              lastActiveAt: Date.now(),
            },
          },
        }
      })
    })
  }
}

// SessionStatus.RUNNING from the proto enum
const SESSION_STATUS_RUNNING = 2
const SESSION_STATUS_WAITING_FOR_INPUT = 3
const SESSION_STATUS_WAITING_FOR_APPROVAL = 4

export const useAgentSessionStore = create<AgentSessionState>()(
  devtools(
    (set, get) => ({
      sessions: {},

      subscribe: (sessionId, sessionStatus, queryClient) => {
        // Allow subscribing for any active session status — channel
        // sessions spend most time in WAITING_FOR_INPUT between turns.
        const isActiveStatus =
          sessionStatus === SESSION_STATUS_RUNNING ||
          sessionStatus === SESSION_STATUS_WAITING_FOR_INPUT ||
          sessionStatus === SESSION_STATUS_WAITING_FOR_APPROVAL
        if (!isActiveStatus) return

        const state = get()
        const existing = state.sessions[sessionId]

        // Idempotent: already streaming or already has an active subscribe connection → skip
        if (
          existing?.isStreaming ||
          existing?.subscribeAbort ||
          existing?.turnAbort
        )
          return

        const controller = new AbortController()

        // Store the abort controller but do NOT set isStreaming yet.
        // We only set isStreaming: true once we confirm the SSE
        // connection is active (non-204 response). This prevents
        // UI flicker during polling retries.
        set((s) => {
          const sessions = ensureEntry(s.sessions, sessionId)
          return {
            sessions: {
              ...sessions,
              [sessionId]: {
                ...sessions[sessionId],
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
              console.log(
                '[agent-session-store] Session not running (204), will retry',
              )
              // Session runner not active — may be idle between turns
              // (e.g. channel session). Refetch data and retry subscribe
              // in case a new turn starts shortly.
              queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })

              // Retry subscribe after a delay — handles channel sessions
              // where a Discord/Slack message may re-launch the runner.
              const current = get().sessions[sessionId]
              if (current?.subscribeAbort !== controller) return
              const retryCount = current.subscribeRetries
              if (retryCount < 20 && !controller.signal.aborted) {
                set((s) => ({
                  sessions: {
                    ...s.sessions,
                    [sessionId]: {
                      ...(s.sessions[sessionId] ?? createDefaultEntry()),
                      isStreaming: false,
                      // Keep controller reference but track retries
                      subscribeAbort: controller,
                      subscribeRetries: retryCount + 1,
                    },
                  },
                }))
                await new Promise((r) => setTimeout(r, 3000))
                if (!controller.signal.aborted) {
                  const currentAfterDelay = get().sessions[sessionId]
                  if (currentAfterDelay?.subscribeAbort !== controller) return
                  // Clear subscribeAbort before re-invoking so
                  // the idempotency check allows re-entry.
                  set((s) => ({
                    sessions: {
                      ...s.sessions,
                      [sessionId]: {
                        ...(s.sessions[sessionId] ?? createDefaultEntry()),
                        subscribeAbort: null,
                      },
                    },
                  }))
                  get().subscribe(sessionId, sessionStatus, queryClient)
                }
              } else {
                const currentAfterRetry = get().sessions[sessionId]
                if (currentAfterRetry?.subscribeAbort !== controller) return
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
              }
              return
            }

            if (!response.ok || !response.body) {
              console.warn(
                '[agent-session-store] Subscribe failed:',
                response.status,
              )
              const current = get().sessions[sessionId]
              if (current?.subscribeAbort !== controller) return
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

            // Now we know the stream is active — mark isStreaming
            const current = get().sessions[sessionId]
            if (current?.subscribeAbort !== controller) return
            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  isStreaming: true,
                  lastActiveAt: Date.now(),
                },
              },
            }))

            const batchEvent = createEventBatcher(sessionId, set)
            await consumeSSEStream(
              response,
              (event) => {
                const current = get().sessions[sessionId]
                if (current?.subscribeAbort !== controller) return
                batchEvent(event)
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
            const isCurrentSubscribe = entry?.subscribeAbort === controller
            if (!isCurrentSubscribe) return
            const stoppedByUser = entry?.stoppedByUser ?? false

            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  isStreaming: false,
                  subscribeAbort: null,
                  stoppedByUser: false,
                  subscribeRetries: 0,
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

              // Re-subscribe after a short delay — handles channel
              // sessions that may get a new turn from Discord/Slack.
              setTimeout(() => {
                const current = get().sessions[sessionId]
                if (
                  !current?.isStreaming &&
                  !current?.subscribeAbort &&
                  !current?.turnAbort &&
                  !current?.stoppedByUser
                ) {
                  get().subscribe(sessionId, sessionStatus, queryClient)
                }
              }, 2000)
            }
          }
        })()
      },

      startTurn: async (sessionId, orgId, userInput, queryClient, options) => {
        if (!sessionId || !orgId) return

        const state = get()
        const existing = state.sessions[sessionId]

        // Abort any active subscribe stream before starting a new turn
        existing?.subscribeAbort?.abort()

        const turnController = new AbortController()

        // Preserve existing events — never wipe history.
        // Reset dedup set so new turn events are not filtered as duplicates.
        seenEventsMap.delete(sessionId)

        // Compute the next turn number from existing events
        const existingEvents = existing?.events ?? []
        let maxTurn = 0
        for (const e of existingEvents) {
          if (e.turnNumber > maxTurn) maxTurn = e.turnNumber
        }
        const nextTurn = maxTurn + 1

        // Inject a synthetic turn.start event with the user's input immediately,
        // so it's visible in the timeline even if the backend never responds.
        const syntheticTurnStart: AgentStreamEvent = {
          type: 'turn.start',
          sessionId,
          turnNumber: nextTurn,
          textDelta: '',
          toolCallId: '',
          toolName: '',
          toolArgs: '',
          toolResult: '',
          toolSuccess: false,
          toolDurationMs: 0,
          finishReason: '',
          error: '',
          promptTokens: 0,
          completionTokens: 0,
          totalTokens: 0,
          reviewId: '',
          approvalAction: '',
          pendingToolCalls: [],
          sandboxId: '',
          sandboxExitCode: 0,
          sandboxDurationMs: 0,
          fallbackFromModel: '',
          fallbackToModel: '',
          fallbackAttempt: 0,
          userInputId: '',
          data: { user_input: userInput },
        }

        set((s) => {
          const sessions = ensureEntry(s.sessions, sessionId)
          return {
            sessions: {
              ...sessions,
              [sessionId]: {
                ...sessions[sessionId],
                events: [...existingEvents, syntheticTurnStart],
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

        try {
          const response = await fetch(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              tenant_id: orgId,
              user_input: userInput,
              enable_streaming: true,
              enable_web_search: options?.enableWebSearch ?? false,
            }),
            signal: turnController.signal,
          })

          if (!response.ok || !response.body) {
            const statusText = response.statusText || `HTTP ${response.status}`
            console.error(
              '[agent-session-store] Bad response:',
              response.status,
            )
            // Inject error event so the user sees what went wrong
            const errorEvent: AgentStreamEvent = {
              ...syntheticTurnStart,
              type: 'session.error',
              error: `Request failed: ${statusText}`,
            }
            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  events: [...(s.sessions[sessionId]?.events ?? []), errorEvent],
                  isStreaming: false,
                  turnAbort: null,
                },
              },
            }))
            return
          }

          const batchEvent = createEventBatcher(sessionId, set)
          await consumeSSEStream(
            response,
            (event) => {
              const current = get().sessions[sessionId]
              if (current?.turnAbort !== turnController) return
              batchEvent(event)
            },
            turnController.signal,
            'startTurn',
          )
        } catch (err) {
          if ((err as Error).name !== 'AbortError') {
            console.error('[agent-session-store] startTurn error:', err)
            // Inject error event for network failures
            const errorEvent: AgentStreamEvent = {
              ...syntheticTurnStart,
              type: 'session.error',
              error: `Connection error: ${(err as Error).message}`,
            }
            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  events: [...(s.sessions[sessionId]?.events ?? []), errorEvent],
                  isStreaming: false,
                  turnAbort: null,
                },
              },
            }))
          }
        } finally {
          const entry = get().sessions[sessionId]
          const isCurrentTurn = entry?.turnAbort === turnController
          if (!isCurrentTurn) return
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
            console.error(
              '[agent-session-store] stopStream interrupt error:',
              err,
            )
          }
        }

        // The turn projection is async; give it a moment, then refresh.
        setTimeout(() => {
          queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
        }, 1000)
      },

      clearEvents: (sessionId) => {
        seenEventsMap.delete(sessionId)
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
        seenEventsMap.delete(sessionId)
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

      toggleTTS: (sessionId) => {
        set((state) => {
          const sessions = ensureEntry(state.sessions, sessionId)
          const entry = sessions[sessionId]
          return {
            sessions: {
              ...sessions,
              [sessionId]: { ...entry, ttsEnabled: !entry.ttsEnabled },
            },
          }
        })
      },

      setVoiceProfile: (sessionId, profileId) => {
        set((state) => {
          const sessions = ensureEntry(state.sessions, sessionId)
          const entry = sessions[sessionId]
          return {
            sessions: {
              ...sessions,
              [sessionId]: { ...entry, selectedVoiceProfileId: profileId },
            },
          }
        })
      },

      startTrooperSession: async (trooperId, tenantId, userInput, queryClient, onSessionResolved) => {
        const { createTrooperSessionStream } = await import('@/server/troopers')
        const turnController = new AbortController()

        // We'll use a temp session ID until we parse it from SSE
        const tempId = `ws-pending-${trooperId}`
        seenEventsMap.delete(tempId)
        set((s) => ({
          sessions: {
            ...ensureEntry(s.sessions, tempId),
            [tempId]: {
              ...createDefaultEntry(),
              isStreaming: true,
              turnAbort: turnController,
              lastActiveAt: Date.now(),
            },
          },
        }))

        let resolvedSessionId: string | null = null

        try {
          const response = await createTrooperSessionStream(tenantId, trooperId, userInput)
          if (!response.ok || !response.body) {
            console.error('[agent-session-store] trooper session bad response:', response.status)
            set((s) => {
              const { [tempId]: _, ...rest } = s.sessions
              return { sessions: rest }
            })
            return null
          }

          let activeBatcher = createEventBatcher(tempId, set)
          await consumeSSEStream(
            response,
            (event) => {
              // Extract session ID from session.start event
              if (event.type === 'session.start' && event.sessionId) {
                resolvedSessionId = event.sessionId
                // Migrate temp entry to real session ID
                set((s) => {
                  const entry = s.sessions[tempId]
                  if (!entry) return s
                  const { [tempId]: _, ...rest } = s.sessions
                  seenEventsMap.set(resolvedSessionId!, seenEventsMap.get(tempId) ?? new Set())
                  seenEventsMap.delete(tempId)
                  return { sessions: { ...rest, [resolvedSessionId!]: entry } }
                })
                // Switch batcher to target the real session ID
                activeBatcher = createEventBatcher(resolvedSessionId, set)
                // Notify caller immediately so UI can mount SessionTimeline
                // while streaming is still in progress.
                onSessionResolved?.(resolvedSessionId)
              }
              activeBatcher(event)
            },
            turnController.signal,
            'startTrooperSession',
          )
        } catch (err) {
          if ((err as Error).name !== 'AbortError') {
            console.error('[agent-session-store] startTrooperSession error:', err)
          }
        } finally {
          const finalId = resolvedSessionId ?? tempId
          set((s) => {
            const entry = s.sessions[finalId]
            if (!entry) return s
            return {
              sessions: {
                ...s.sessions,
                [finalId]: { ...entry, isStreaming: false, turnAbort: null },
              },
            }
          })
          // Clean up temp entry if still around
          if (resolvedSessionId && resolvedSessionId !== tempId) {
            set((s) => {
              const { [tempId]: _, ...rest } = s.sessions
              return { sessions: rest }
            })
          }
          setTimeout(() => {
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
          }, 1000)
        }
        return resolvedSessionId
      },

      runTrooperTurn: async (sessionId, tenantId, userInput, queryClient) => {
        if (!sessionId || !tenantId) return

        const existing = get().sessions[sessionId]
        existing?.subscribeAbort?.abort()

        const turnController = new AbortController()
        // Reset dedup set for new turn, but preserve existing events
        seenEventsMap.delete(sessionId)

        const existingEvents = existing?.events ?? []
        let maxTurn = 0
        for (const e of existingEvents) {
          if (e.turnNumber > maxTurn) maxTurn = e.turnNumber
        }
        const nextTurn = maxTurn + 1

        const syntheticTurnStart: AgentStreamEvent = {
          type: 'turn.start',
          sessionId,
          turnNumber: nextTurn,
          textDelta: '',
          toolCallId: '',
          toolName: '',
          toolArgs: '',
          toolResult: '',
          toolSuccess: false,
          toolDurationMs: 0,
          finishReason: '',
          error: '',
          promptTokens: 0,
          completionTokens: 0,
          totalTokens: 0,
          reviewId: '',
          approvalAction: '',
          pendingToolCalls: [],
          sandboxId: '',
          sandboxExitCode: 0,
          sandboxDurationMs: 0,
          fallbackFromModel: '',
          fallbackToModel: '',
          fallbackAttempt: 0,
          userInputId: '',
          data: { user_input: userInput },
        }

        set((s) => ({
          sessions: {
            ...ensureEntry(s.sessions, sessionId),
            [sessionId]: {
              ...(s.sessions[sessionId] ?? createDefaultEntry()),
              events: [...existingEvents, syntheticTurnStart],
              isStreaming: true,
              subscribeAbort: null,
              turnAbort: turnController,
              stoppedByUser: false,
              lastActiveAt: Date.now(),
            },
          },
        }))

        try {
          const { steerTrooperSessionStream } = await import('@/server/troopers')
          const response = await steerTrooperSessionStream(tenantId, sessionId, userInput)
          if (!response.ok || !response.body) {
            const statusText = response.statusText || `HTTP ${response.status}`
            console.error('[agent-session-store] trooper steer bad response:', response.status)
            const errorEvent: AgentStreamEvent = {
              ...syntheticTurnStart,
              type: 'session.error',
              error: `Request failed: ${statusText}`,
            }
            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  events: [...(s.sessions[sessionId]?.events ?? []), errorEvent],
                  isStreaming: false,
                  turnAbort: null,
                },
              },
            }))
            return
          }

          const batchEvent = createEventBatcher(sessionId, set)
          await consumeSSEStream(
            response,
            (event) => {
              const current = get().sessions[sessionId]
              if (current?.turnAbort !== turnController) return
              batchEvent(event)
            },
            turnController.signal,
            'runTrooperTurn',
          )
        } catch (err) {
          if ((err as Error).name !== 'AbortError') {
            console.error('[agent-session-store] runTrooperTurn error:', err)
            const errorEvent: AgentStreamEvent = {
              ...syntheticTurnStart,
              type: 'session.error',
              error: `Connection error: ${(err as Error).message}`,
            }
            set((s) => ({
              sessions: {
                ...s.sessions,
                [sessionId]: {
                  ...(s.sessions[sessionId] ?? createDefaultEntry()),
                  events: [...(s.sessions[sessionId]?.events ?? []), errorEvent],
                  isStreaming: false,
                  turnAbort: null,
                },
              },
            }))
          }
        } finally {
          const entry = get().sessions[sessionId]
          if (entry?.turnAbort !== turnController) return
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
          setTimeout(() => {
            queryClient.invalidateQueries({ queryKey: SESSIONS_QUERY_KEY })
          }, 1000)
        }
      },
    }),
    { name: 'agent-session-store' },
  ),
)
