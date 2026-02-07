import { useState, useRef, useEffect, useCallback, useMemo } from 'react'
import { ArrowUp, Paperclip, ImageIcon, ChevronDown, Sparkles, Box, Loader2, AlertTriangle } from 'lucide-react'
import type { AgentSession } from '@/server/agents'
import { SessionStatus } from '@/server/agents'
import { TurnCard } from './turn-card'
import { ToolCallCard, SANDBOX_TOOLS } from './tool-call-card'
import { SpawnCard } from './spawn-card'
import { useSessionEvents, useCompleteSession, type AgentStreamEvent } from '@/hooks/deployments/use-agents'
import { Button } from '@everstack/ui/components'
import { AgentMarkdown } from './agent-markdown'

const SESSION_STATUS_STYLES: Record<number, { label: string; className: string }> = {
    [SessionStatus.CREATED]: { label: 'Created', className: 'bg-brand-main-700/40 text-brand-main-200' },
    [SessionStatus.RUNNING]: { label: 'Running', className: 'bg-brand-secondary-600/20 text-brand-secondary-300' },
    [SessionStatus.WAITING_FOR_INPUT]: { label: 'Waiting for Input', className: 'bg-brand-secondary-500/15 text-brand-secondary-200' },
    [SessionStatus.WAITING_FOR_APPROVAL]: { label: 'Waiting for Approval', className: 'bg-brand-secondary-700/25 text-brand-secondary-300' },
    [SessionStatus.COMPLETED]: { label: 'Completed', className: 'bg-brand-secondary-400 text-brand-secondary-800' },
    [SessionStatus.FAILED]: { label: 'Failed', className: 'bg-red-500/15 text-red-400' },
    [SessionStatus.CANCELLED]: { label: 'Cancelled', className: 'bg-brand-main-700/30 text-brand-main-300' },
}

export interface ToolResultCacheEntry {
    toolResult?: string
    toolSuccess?: boolean
    toolDurationMs?: number
    sandboxId?: string
    sandboxExitCode?: number
    sandboxDurationMs?: number
}

interface SessionTimelineProps {
    session: AgentSession
}

/** Groups spawn events by tree_id into spawn cards */
function groupSpawnEvents(events: AgentStreamEvent[]) {
    const spawns = new Map<string, {
        task: string
        depth: number
        agentId?: string
        events: AgentStreamEvent[]
        status: 'running' | 'done' | 'failed'
        tokensUsed?: number
    }>()

    for (const e of events) {
        if (e.type === 'spawn.start') {
            const key = `${(e as any).spawnTreeId ?? ''}_${(e as any).spawnDepth ?? 0}`
            spawns.set(key, {
                task: (e as any).spawnTask ?? 'Sub-agent task',
                depth: (e as any).spawnDepth ?? 1,
                agentId: (e as any).agentId,
                events: [],
                status: 'running',
            })
            continue
        }

        if (e.type === 'spawn.end') {
            const key = `${(e as any).spawnTreeId ?? ''}_${(e as any).spawnDepth ?? 0}`
            const spawn = spawns.get(key)
            if (spawn) {
                spawn.status = 'done'
                spawn.tokensUsed = (e as any).totalTokens
            }
            continue
        }

        if (e.type === 'spawn.error') {
            const key = `${(e as any).spawnTreeId ?? ''}_${(e as any).spawnDepth ?? 0}`
            const spawn = spawns.get(key)
            if (spawn) spawn.status = 'failed'
            continue
        }

        // Route child events to their spawn group if they have spawn metadata
        const spawnDepth = (e as any).spawnDepth ?? (e as any).spawn_depth
        const spawnTreeId = (e as any).spawnTreeId ?? (e as any).spawn_tree_id
        if (spawnDepth != null && spawnTreeId != null) {
            const key = `${spawnTreeId}_${spawnDepth}`
            const spawn = spawns.get(key)
            if (spawn) spawn.events.push(e)
        }
    }

    return Array.from(spawns.entries()).map(([key, data]) => ({ key, ...data }))
}

export function SessionTimeline({ session }: SessionTimelineProps) {
    const [userInput, setUserInput] = useState('')
    const [pendingMessage, setPendingMessage] = useState<string | null>(null)
    const { events, isStreaming, startTurn, clearEvents } = useSessionEvents(session.id, session.status)
    const completeMutation = useCompleteSession()

    const textareaRef = useRef<HTMLTextAreaElement>(null)
    const scrollRef = useRef<HTMLDivElement>(null)
    const [autoScroll, setAutoScroll] = useState(true)
    const prevTurnsLenRef = useRef(session.turns?.length ?? 0)

    const statusStyle = SESSION_STATUS_STYLES[session.status] ?? { label: 'Unknown', className: 'bg-gray-500/20 text-gray-400' }
    // Sessions can be continued unless they are cancelled or failed
    const sessionCanContinue = session.status !== SessionStatus.CANCELLED &&
        session.status !== SessionStatus.FAILED
    const isActive = sessionCanContinue || isStreaming || events.length > 0

    // Cache tool call results so they survive the streaming-events → persisted-turns
    // transition. Without this, execution output (stdout/stderr, exit codes, durations)
    // disappears once the turn is persisted and streaming events are cleared.
    const toolResultsCacheRef = useRef<Map<string, ToolResultCacheEntry>>(new Map())

    // Clear streaming events and pending message only when the session.turns array
    // actually grows (meaning the turn data is persisted and available for rendering).
    const currentTurnsLen = session.turns?.length ?? 0
    useEffect(() => {
        if (currentTurnsLen > prevTurnsLenRef.current) {
            // Save tool call results before clearing events
            for (const e of events) {
                if (e.type === 'tool_call.end' && e.toolCallId) {
                    toolResultsCacheRef.current.set(e.toolCallId, {
                        toolResult: e.toolResult,
                        toolSuccess: e.toolSuccess,
                        toolDurationMs: e.toolDurationMs,
                        sandboxId: e.sandboxId,
                        sandboxExitCode: e.sandboxExitCode,
                        sandboxDurationMs: e.sandboxDurationMs,
                    })
                }
            }
            clearEvents()
            setPendingMessage(null)
        }
        prevTurnsLenRef.current = currentTurnsLen
    }, [currentTurnsLen, clearEvents, events])

    // Auto-scroll to bottom on new events
    useEffect(() => {
        if (autoScroll && scrollRef.current) {
            scrollRef.current.scrollTop = scrollRef.current.scrollHeight
        }
    }, [events, autoScroll, session.turns])

    // Auto-resize textarea
    useEffect(() => {
        const ta = textareaRef.current
        if (ta) {
            ta.style.height = 'auto'
            ta.style.height = `${Math.min(ta.scrollHeight, 200)}px`
        }
    }, [userInput])

    const handleScroll = useCallback(() => {
        if (!scrollRef.current) return
        const { scrollTop, scrollHeight, clientHeight } = scrollRef.current
        setAutoScroll(scrollHeight - scrollTop - clientHeight < 60)
    }, [])

    const scrollToBottom = useCallback(() => {
        if (scrollRef.current) {
            scrollRef.current.scrollTop = scrollRef.current.scrollHeight
            setAutoScroll(true)
        }
    }, [])

    const handleSend = async () => {
        const input = userInput.trim()
        if (!input || isStreaming) return
        setUserInput('')
        setPendingMessage(input)
        setAutoScroll(true)
        await startTurn(input)
    }

    const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
        if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault()
            handleSend()
        }
    }

    const handleEndSession = () => {
        completeMutation.mutate(session.id)
    }

    // Build live streaming display elements
    const streamingText = events
        .filter((e) => e.type === 'llm.chunk' && !(e as any).spawnDepth && !(e as any).spawn_depth)
        .map((e) => e.textDelta)
        .join('')

    const toolCallStarts = events.filter(
        (e) => e.type === 'tool_call.start' && !(e as any).spawnDepth && !(e as any).spawn_depth
    )
    const toolCallEnds = events.filter(
        (e) => e.type === 'tool_call.end' && !(e as any).spawnDepth && !(e as any).spawn_depth
    )

    const spawnGroups = useMemo(() => groupSpawnEvents(events), [events])

    // Derive the current thinking/processing phase from events
    const thinkingPhase = useMemo(() => {
        if (!isStreaming || !pendingMessage) return null
        if (events.length === 0) return 'Thinking'

        // Walk events to determine current phase
        const types = new Set(events.map((e) => e.type))

        // Once we have text or tool calls, the main UI takes over
        if (streamingText || toolCallStarts.length > 0 || spawnGroups.length > 0) return null

        if (types.has('llm.start')) return 'Reasoning'
        if (types.has('turn.start')) return 'Processing'
        if (types.has('session.start')) return 'Analyzing'

        return 'Thinking'
    }, [isStreaming, pendingMessage, events, streamingText, toolCallStarts, spawnGroups])

    const sandboxState = useMemo(() => {
        let isReady = false
        let sandboxId = ''
        let hasError = false
        let errorMsg = ''

        for (const e of events) {
            if (e.type === 'sandbox.ready') {
                isReady = true
                sandboxId = e.sandboxId || (e as any).sandbox_id || ''
            } else if (e.type === 'sandbox.error') {
                hasError = true
                errorMsg = e.error || (e as any).message || 'Unknown sandbox error'
            } else if (e.type === 'sandbox.destroy') {
                isReady = false
            }
        }

        return { isReady, sandboxId, hasError, errorMsg }
    }, [events])

    const fallbackEvents = useMemo(() => {
        return events.filter(
            (e) => e.type === 'fallback.triggered' || e.type === 'fallback.succeeded' || e.type === 'fallback.failed'
        )
    }, [events])

    return (
        <div className="flex flex-col h-full">
            {/* Status bar */}
            <div className="shrink-0 flex items-center justify-between px-4 py-2.5 border-b border-brand-main-800/30">
                <div className="flex items-center gap-3">
                    <span className={`px-2.5 py-0.5 rounded-full text-[10px] font-medium ${statusStyle.className}`}>
                        {statusStyle.label}
                    </span>
                    <span className="text-xs text-white/30">
                        {session.turnCount} turn{session.turnCount !== 1 ? 's' : ''}
                    </span>
                    {session.totalTokens > 0 && (
                        <span className="text-xs text-white/30">
                            {session.totalTokens.toLocaleString()} tokens
                        </span>
                    )}
                    {isStreaming && (
                        <span className="flex items-center gap-1.5 text-[10px] text-blue-400">
                            <span className="inline-block w-1.5 h-1.5 rounded-full bg-blue-400 animate-pulse" />
                            Streaming
                        </span>
                    )}
                    {sandboxState.isReady && (
                        <span className="flex items-center gap-1.5 text-[10px] text-cyan-400">
                            <Box className="w-3 h-3" />
                            Sandbox active
                        </span>
                    )}
                </div>
                <div className="flex items-center gap-3">
                    <span className="text-[10px] text-white/20 font-mono">{session.id.slice(0, 12)}</span>
                    {isActive && !isStreaming && (
                        <button
                            type="button"
                            onClick={handleEndSession}
                            disabled={completeMutation.isPending}
                            className="text-[10px] text-white/40 hover:text-white/60 transition-colors px-2.5 py-1 rounded-md border border-brand-main-700/30 hover:border-brand-main-600/50"
                        >
                            {completeMutation.isPending ? 'Ending...' : 'End Session'}
                        </button>
                    )}
                </div>
            </div>

            {/* Chat area */}
            <div
                ref={scrollRef}
                onScroll={handleScroll}
                className="flex-1 overflow-y-auto min-h-0"
            >
                <div className="max-w-3xl mx-auto px-4 py-6 space-y-6">
                    {/* Empty state */}
                    {session.turns.length === 0 && !pendingMessage && events.length === 0 && (
                        <div className="flex flex-col items-center justify-center py-24 text-white/20">
                            <Sparkles className="w-8 h-8 mb-3 text-brand-secondary-500/30" />
                            <p className="text-sm">Start a conversation with the agent</p>
                        </div>
                    )}

                    {/* Persisted turns */}
                    {session.turns.map((turn) => (
                        <TurnCard key={turn.id} turn={turn} sessionId={session.id} toolResultsCache={toolResultsCacheRef.current} />
                    ))}

                    {/* Pending user message */}
                    {pendingMessage && (
                        <div className="flex justify-end">
                            <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                                <div className="text-sm text-white/90 whitespace-pre-wrap">{pendingMessage}</div>
                            </div>
                        </div>
                    )}

                    {/* Thinking indicator — shown before first meaningful event */}
                    {thinkingPhase && (
                        <div className="flex gap-3">
                            <div className="shrink-0 w-6 h-6 rounded-full bg-brand-secondary-500/15 flex items-center justify-center mt-0.5">
                                <Sparkles className="w-3.5 h-3.5 text-brand-secondary-400" />
                            </div>
                            <div className="flex items-center gap-2 text-sm text-white/40">
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                                <span>{thinkingPhase}</span>
                                <span className="flex gap-0.5">
                                    <span className="inline-block w-1 h-1 rounded-full bg-white/30 animate-bounce [animation-delay:0ms]" />
                                    <span className="inline-block w-1 h-1 rounded-full bg-white/30 animate-bounce [animation-delay:150ms]" />
                                    <span className="inline-block w-1 h-1 rounded-full bg-white/30 animate-bounce [animation-delay:300ms]" />
                                </span>
                            </div>
                        </div>
                    )}

                    {/* Live streaming content */}
                    {events.length > 0 && (
                        <div className="space-y-4">
                            {/* Live tool calls */}
                            {toolCallStarts.map((tc, i) => {
                                const ended = toolCallEnds.find((e) => e.toolCallId === tc.toolCallId)
                                const isSandboxTool = SANDBOX_TOOLS.has(tc.toolName)
                                return (
                                    <ToolCallCard
                                        key={`${tc.toolCallId}-${i}`}
                                        toolCallId={tc.toolCallId}
                                        toolName={tc.toolName}
                                        toolArgs={tc.toolArgs}
                                        toolResult={ended?.toolResult}
                                        toolSuccess={ended?.toolSuccess}
                                        toolDurationMs={ended?.toolDurationMs}
                                        status={ended ? (ended.toolSuccess ? 'done' : 'failed') : 'running'}
                                        {...(isSandboxTool ? {
                                            sandboxId: ended?.sandboxId || sandboxState.sandboxId,
                                            sandboxExitCode: ended?.sandboxExitCode,
                                            sandboxDurationMs: ended?.sandboxDurationMs,
                                            sessionId: session.id,
                                        } : {})}
                                    />
                                )
                            })}

                            {/* Spawn cards */}
                            {spawnGroups.map((spawn) => (
                                <SpawnCard
                                    key={spawn.key}
                                    task={spawn.task}
                                    depth={spawn.depth}
                                    agentId={spawn.agentId}
                                    events={spawn.events}
                                    status={spawn.status}
                                    tokensUsed={spawn.tokensUsed}
                                />
                            ))}

                            {/* Fallback events */}
                            {fallbackEvents.map((fe, i) => (
                                <div
                                    key={`fallback-${i}`}
                                    className={`flex items-center gap-2 rounded-lg px-3 py-2 text-xs border ${
                                        fe.type === 'fallback.succeeded'
                                            ? 'bg-green-500/10 text-green-400 border-green-500/15'
                                            : fe.type === 'fallback.failed'
                                              ? 'bg-red-500/10 text-red-400 border-red-500/15'
                                              : 'bg-yellow-500/10 text-yellow-400 border-yellow-500/15'
                                    }`}
                                >
                                    <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                                    <span>
                                        {fe.type === 'fallback.triggered' && (
                                            <>Fallback: {fe.fallbackFromModel} → {fe.fallbackToModel} (attempt {fe.fallbackAttempt})</>
                                        )}
                                        {fe.type === 'fallback.succeeded' && (
                                            <>Fallback succeeded: using {fe.fallbackToModel}</>
                                        )}
                                        {fe.type === 'fallback.failed' && (
                                            <>Fallback exhausted: all models failed</>
                                        )}
                                    </span>
                                </div>
                            ))}

                            {/* Sandbox error */}
                            {sandboxState.hasError && (
                                <div className="rounded-xl bg-red-500/10 px-4 py-3 text-sm text-red-400 border border-red-500/15">
                                    Sandbox error: {sandboxState.errorMsg}
                                </div>
                            )}

                            {/* Streaming assistant text */}
                            {streamingText && (
                                <div className="flex gap-3">
                                    <div className="shrink-0 w-6 h-6 rounded-full bg-brand-secondary-500/15 flex items-center justify-center mt-1">
                                        <Sparkles className="w-3.5 h-3.5 text-brand-secondary-400" />
                                    </div>
                                    <div className="min-w-0 flex-1 text-sm text-white/85">
                                        <AgentMarkdown isStreaming={isStreaming}>{streamingText}</AgentMarkdown>
                                    </div>
                                </div>
                            )}
                        </div>
                    )}
                </div>

                {/* Scroll-to-bottom button */}
                {!autoScroll && (
                    <button
                        type="button"
                        onClick={scrollToBottom}
                        className="sticky bottom-4 left-1/2 -translate-x-1/2 flex items-center gap-1.5 px-3 py-1.5 rounded-full bg-brand-main-800/90 border border-brand-main-700/50 text-xs text-white/50 hover:text-white/70 transition-colors shadow-lg backdrop-blur-sm"
                    >
                        <ChevronDown className="w-3 h-3" />
                        New messages
                    </button>
                )}
            </div>

            {/* Input area */}
            {isActive && (
                <div className="shrink-0 border-t border-brand-main-800/30">
                    <div className="max-w-3xl mx-auto px-4 py-3">
                        <div className="rounded-lg border border-brand-main-600 bg-brand-main-950 focus-within:ring-1 focus-within:ring-brand-secondary-500 transition-colors">
                            <textarea
                                ref={textareaRef}
                                value={userInput}
                                onChange={(e) => setUserInput(e.target.value)}
                                onKeyDown={handleKeyDown}
                                placeholder="Message agent..."
                                disabled={isStreaming}
                                rows={1}
                                className="w-full resize-none bg-transparent px-4 pt-3 pb-1 text-sm text-white placeholder:text-white/25 focus:outline-none disabled:opacity-50 max-h-[200px]"
                            />
                            <div className="flex items-center justify-between px-2 pb-2">
                                <div className="flex items-center gap-0.5">
                                    <Button
                                        size="xs"
                                        variant="transparent"
                                        title="Attach files (coming soon)"
                                        disabled
                                        className="rounded-sm text-white/25 hover:text-white/50 hover:bg-brand-main-800/50 transition-colors disabled:hover:bg-transparent disabled:hover:text-white/25 disabled:cursor-not-allowed"
                                    >
                                        <Paperclip className="w-4 h-4" />
                                    </Button>
                                    <Button size="xs"
                                        variant="transparent"
                                        type="button"
                                        title="Attach images (coming soon)"
                                        disabled
                                        className="rounded-sm text-white/25 hover:text-white/50 hover:bg-brand-main-800/50 transition-colors disabled:hover:bg-transparent disabled:hover:text-white/25 disabled:cursor-not-allowed"
                                    >
                                        <ImageIcon className="w-4 h-4" />
                                    </Button>
                                </div>
                                <div className="flex items-center gap-2">
                                    {!isStreaming && userInput.trim() && (
                                        <span className="text-[11px] text-brand-main-300 font-light hidden sm:flex items-center gap-1 select-none">
                                            <kbd className="bg-white/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">↵</kbd>
                                            to send ·
                                            <kbd className="bg-white/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">⇧↵</kbd>
                                            for newline
                                        </span>

                                    )}
                                    <Button
                                        size="xs"
                                        variant="default"
                                        type="button"
                                        onClick={handleSend}
                                        disabled={isStreaming || !userInput.trim()}
                                    >
                                        <ArrowUp className="w-4 h-4" />
                                    </Button>
                                </div>
                            </div>
                        </div>
                    </div>
                </div>
            )}
        </div>
    )
}
