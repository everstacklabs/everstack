import { useState, useRef, useEffect, useCallback, useMemo } from 'react'
import { ArrowUp, Paperclip, ImageIcon, ChevronDown, Sparkles, Box, Loader2, AlertTriangle, ExternalLink, MessageCircleQuestion, Send, Clock, Square, Terminal, Globe } from 'lucide-react'
import type { AgentSession } from '@/server/agents'
import { SessionStatus } from '@/server/agents'
import { TurnCard } from './turn-card'
import { ToolCallCard, SANDBOX_TOOLS, SANDBOX_TOOL_LABELS } from './tool-call-card'
import { SpawnCard } from './spawn-card'
import { useSessionEvents, useCompleteSession, type AgentStreamEvent, type ToolResultCacheEntry } from '@/hooks/deployments/use-agents'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import { Button } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { AgentMarkdown } from './agent-markdown'
import { useAnimatedText } from '@/hooks/use-animated-text'
import { useAnimatedNumber } from '@/hooks/use-animated-number'
import { useLiveTokenCount } from '@/hooks/use-live-token-count'
import { Iconify } from '@everstack/ui/icons'
import { parseMention } from '@/lib/mention-parser'
import { FileMentionDropdown, type FileMentionDropdownHandle } from './file-mention-dropdown'

const { Sheet, SheetContent, SheetHeader, SheetBody, SheetTitle } = ui

const SESSION_STATUS_STYLES: Record<number, { label: string; className: string }> = {
    [SessionStatus.CREATED]: { label: 'Created', className: 'bg-brand-main-700/40 text-brand-main-200' },
    [SessionStatus.RUNNING]: { label: 'Running', className: 'bg-brand-secondary-600/20 text-brand-secondary-300' },
    [SessionStatus.WAITING_FOR_INPUT]: { label: 'Waiting for Input', className: 'bg-brand-secondary-500/15 text-brand-secondary-200' },
    [SessionStatus.WAITING_FOR_APPROVAL]: { label: 'Waiting for Approval', className: 'bg-brand-secondary-700/25 text-brand-secondary-300' },
    [SessionStatus.COMPLETED]: { label: 'Completed', className: 'bg-brand-secondary-400 text-brand-secondary-800' },
    [SessionStatus.FAILED]: { label: 'Failed', className: 'bg-red-500/15 text-red-400' },
    [SessionStatus.CANCELLED]: { label: 'Cancelled', className: 'bg-brand-main-700/30 text-brand-main-300' },
}

// ToolResultCacheEntry is re-exported from the hook for consumers that imported from here
export type { ToolResultCacheEntry } from '@/hooks/deployments/use-agents'

interface TemplateCardData {
    id: string
    name: string
    slug: string
    description: string
    icon: string
    iconColor: string
    image: string
    networkMode: string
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

function LiveTokenCounter({
    persistedTokens,
    events,
    isStreaming,
}: {
    persistedTokens: number
    events: AgentStreamEvent[]
    isStreaming: boolean
}) {
    const liveTokens = useLiveTokenCount(events)
    const rawCount = isStreaming
        ? persistedTokens + liveTokens.totalTokens
        : persistedTokens
    const displayCount = useAnimatedNumber(rawCount, !isStreaming)

    if (displayCount <= 0) return null

    return (
        <span
            className={`text-xs font-mono tabular-nums transition-colors duration-300 ${
                isStreaming ? 'text-blue-400' : 'text-white/30'
            }`}
        >
            {displayCount.toLocaleString()} tokens
        </span>
    )
}

export function SessionTimeline({ session }: SessionTimelineProps) {
    const [userInput, setUserInput] = useState('')
    const [pendingMessage, setPendingMessage] = useState<string | null>(null)
    const { events, isStreaming, startTurn, stopStream, clearEvents, toolResultsCache, exposedURLs } = useSessionEvents(session.id, session.status)
    const completeMutation = useCompleteSession()

    const textareaRef = useRef<HTMLTextAreaElement>(null)
    const scrollRef = useRef<HTMLDivElement>(null)
    const [autoScroll, setAutoScroll] = useState(true)
    const prevTurnsLenRef = useRef(session.turns?.length ?? 0)

    const [sandboxSheetOpen, setSandboxSheetOpen] = useState(false)
    const [urlDropdownOpen, setUrlDropdownOpen] = useState(false)

    // File mention dropdown state
    const [mentionOpen, setMentionOpen] = useState(false)
    const [mentionFilter, setMentionFilter] = useState('')
    const [mentionRange, setMentionRange] = useState<{ start: number; end: number }>({ start: 0, end: 0 })
    const mentionDropdownRef = useRef<FileMentionDropdownHandle>(null)

    const statusStyle = SESSION_STATUS_STYLES[session.status] ?? { label: 'Unknown', className: 'bg-gray-500/20 text-gray-400' }
    // Sessions can be continued unless they are cancelled or failed
    const sessionCanContinue = session.status !== SessionStatus.CANCELLED &&
        session.status !== SessionStatus.FAILED
    const isActive = sessionCanContinue || isStreaming || events.length > 0

    // Clear streaming events and pending message only when the session.turns array
    // actually grows (meaning the turn data is persisted and available for rendering).
    const currentTurnsLen = session.turns?.length ?? 0
    useEffect(() => {
        if (currentTurnsLen > prevTurnsLenRef.current) {
            // Save tool call results to the store before clearing events
            const entries: Record<string, ToolResultCacheEntry> = {}
            for (const e of events) {
                if (e.type === 'tool_call.end' && e.toolCallId) {
                    entries[e.toolCallId] = {
                        toolResult: e.toolResult,
                        toolSuccess: e.toolSuccess,
                        toolDurationMs: e.toolDurationMs,
                        sandboxId: e.sandboxId,
                        sandboxExitCode: e.sandboxExitCode,
                        sandboxDurationMs: e.sandboxDurationMs,
                        sandboxParentDurationMs: e.sandboxParentDurationMs,
                    }
                }
            }
            if (Object.keys(entries).length > 0) {
                useAgentSessionStore.getState().updateToolResultsCache(session.id, entries)
            }
            clearEvents()
            setPendingMessage(null)
            setSubmittedUserInput(null)
        }
        prevTurnsLenRef.current = currentTurnsLen
    }, [currentTurnsLen, clearEvents, events, session.id])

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

    const handleInputChange = useCallback((e: React.ChangeEvent<HTMLTextAreaElement>) => {
        const val = e.target.value
        setUserInput(val)
        const cursor = e.target.selectionStart ?? val.length
        const token = parseMention(val, cursor)
        if (token) {
            setMentionOpen(true)
            setMentionFilter(token.filter)
            setMentionRange({ start: token.start, end: token.end })
        } else {
            setMentionOpen(false)
        }
    }, [])

    const handleMentionSelect = useCallback((filePath: string) => {
        const before = userInput.slice(0, mentionRange.start)
        const after = userInput.slice(mentionRange.end)
        const newValue = `${before}@${filePath} ${after}`
        setUserInput(newValue)
        setMentionOpen(false)
        const caretPos = mentionRange.start + filePath.length + 2 // @+path+space
        requestAnimationFrame(() => {
            textareaRef.current?.setSelectionRange(caretPos, caretPos)
            textareaRef.current?.focus()
        })
    }, [userInput, mentionRange])

    const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
        // Intercept keys when mention dropdown is open
        if (mentionOpen && !e.nativeEvent.isComposing) {
            if (['ArrowUp', 'ArrowDown', 'Enter', 'Escape', 'Tab'].includes(e.key)) {
                e.preventDefault()
                mentionDropdownRef.current?.handleKey(e.key)
                return
            }
        }
        if (e.key === 'Enter' && !e.shiftKey) {
            e.preventDefault()
            handleSend()
        }
    }

    const handleEndSession = () => {
        completeMutation.mutate(session.id)
    }

    const handleStop = () => {
        void stopStream()
    }

    // Build live streaming display elements
    const rawStreamingText = events
        .filter((e) => e.type === 'llm.chunk' && !(e as any).spawnDepth && !(e as any).spawn_depth)
        .map((e) => e.textDelta)
        .join('')

    const streamingText = useAnimatedText(rawStreamingText, isStreaming)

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

    // Collect all sandbox tool calls from both persisted turns and live streaming events
    const sandboxToolCalls = useMemo(() => {
        const calls: Array<{
            key: string
            turnNumber?: number
            toolCallId: string
            toolName: string
            toolArgs?: string
            toolResult?: string
            toolSuccess?: boolean
            toolDurationMs?: number
            status: 'running' | 'done' | 'failed'
            sandboxId?: string
            sandboxExitCode?: number
            sandboxDurationMs?: number
            sandboxParentDurationMs?: number
            sessionId?: string
        }> = []

        // 1. Persisted turns
        for (const turn of session.turns) {
            if (!turn.toolCalls) continue
            let tcs: Array<{
                id: string
                function: { name: string; arguments: string }
                result?: string
                success?: boolean
                duration_ms?: number
                sandbox_parent_duration_ms?: number
            }> = []
            try { tcs = JSON.parse(turn.toolCalls) } catch { continue }

            for (const tc of tcs) {
                if (!SANDBOX_TOOLS.has(tc.function.name)) continue
                const cached = toolResultsCache[tc.id]
                calls.push({
                    key: `persisted-${tc.id}`,
                    turnNumber: turn.turnNumber,
                    toolCallId: tc.id,
                    toolName: tc.function.name,
                    toolArgs: tc.function.arguments,
                    toolResult: tc.result ?? cached?.toolResult,
                    toolSuccess: tc.success ?? cached?.toolSuccess,
                    toolDurationMs: tc.duration_ms ?? cached?.toolDurationMs,
                    status: (tc.success ?? cached?.toolSuccess) === false ? 'failed' : 'done',
                    sandboxId: cached?.sandboxId,
                    sandboxExitCode: cached?.sandboxExitCode,
                    sandboxDurationMs: cached?.sandboxDurationMs,
                    sandboxParentDurationMs: tc.sandbox_parent_duration_ms ?? cached?.sandboxParentDurationMs,
                    sessionId: session.id,
                })
            }
        }

        // 2. Live streaming events
        for (const tc of toolCallStarts) {
            if (!SANDBOX_TOOLS.has(tc.toolName)) continue
            const ended = toolCallEnds.find((e) => e.toolCallId === tc.toolCallId)
            calls.push({
                key: `live-${tc.toolCallId}`,
                toolCallId: tc.toolCallId,
                toolName: tc.toolName,
                toolArgs: tc.toolArgs,
                toolResult: ended?.toolResult,
                toolSuccess: ended?.toolSuccess,
                toolDurationMs: ended?.toolDurationMs,
                status: ended ? (ended.toolSuccess ? 'done' : 'failed') : 'running',
                sandboxId: ended?.sandboxId || sandboxState.sandboxId,
                sandboxExitCode: ended?.sandboxExitCode,
                sandboxDurationMs: ended?.sandboxDurationMs,
                sandboxParentDurationMs: ended?.sandboxParentDurationMs,
                sessionId: session.id,
            })
        }

        return calls
    }, [session.turns, session.id, toolCallStarts, toolCallEnds, sandboxState.sandboxId])

    const portExposeEvents = useMemo(() => {
        return events.filter((e) => e.type === 'sandbox.port.expose')
    }, [events])

    // Template selection cards — persist across event clears so cards remain
    // visible after the turn is persisted (events are cleared at that point).
    const [pendingTemplates, setPendingTemplates] = useState<TemplateCardData[] | null>(null)

    useEffect(() => {
        // Detect template select event → show cards
        const selectEvent = events.find((e) => e.type === 'sandbox.template.select')
        if (selectEvent) {
            const data = selectEvent.data || {}
            if (data.templates && Array.isArray(data.templates)) {
                setPendingTemplates((data.templates as any[]).map((t: any) => ({
                    id: t.id,
                    name: t.name,
                    slug: t.slug,
                    description: t.description,
                    icon: t.icon,
                    iconColor: t.icon_color,
                    image: t.image,
                    networkMode: t.network_mode,
                })))
            }
        }

        // Clear cards if sandbox_set_template was called (user already selected)
        const setTemplateCall = events.find(
            (e) => e.type === 'tool_call.start' && e.toolName === 'sandbox_set_template'
        )
        if (setTemplateCall) {
            setPendingTemplates(null)
        }
    }, [events])

    const handleTemplateSelect = useCallback((slug: string, name: string) => {
        if (isStreaming) return
        setPendingTemplates(null)
        setPendingMessage(`Use the **${name}** environment`)
        setAutoScroll(true)
        startTurn(`Use the ${name} environment (${slug})`)
    }, [isStreaming, startTurn])

    const fallbackEvents = useMemo(() => {
        return events.filter(
            (e) => e.type === 'fallback.triggered' || e.type === 'fallback.succeeded' || e.type === 'fallback.failed'
        )
    }, [events])

    // User input (ask_user) state
    const [userInputResponse, setUserInputResponse] = useState('')
    const [userInputSubmitting, setUserInputSubmitting] = useState(false)
    const [submittedUserInput, setSubmittedUserInput] = useState<string | null>(null)

    const dedupeOptions = useCallback((values: string[]) => {
        const seen = new Set<string>()
        const out: string[] = []
        for (const value of values) {
            const trimmed = value.trim()
            if (!trimmed || seen.has(trimmed)) continue
            seen.add(trimmed)
            out.push(trimmed)
        }
        return out
    }, [])

    const pendingUserInput = useMemo(() => {
        // Find the latest user_input.requested event that hasn't been resolved
        let latestRequest: { inputId: string; question: string; options: string[] } | null = null
        const resolvedIds = new Set<string>()

        for (const e of events) {
            if (e.type === 'user_input.received' || e.type === 'user_input.cancelled') {
                resolvedIds.add(e.userInputId || (e.data?.input_id as string) || '')
            }
        }

        for (const e of events) {
            if (e.type === 'user_input.requested') {
                const inputId = e.userInputId || (e.data?.input_id as string) || ''
                console.log('[pendingUserInput] user_input.requested event:', { userInputId: e.userInputId, dataInputId: e.data?.input_id, resolvedInputId: inputId })
                if (!resolvedIds.has(inputId)) {
                    latestRequest = {
                        inputId,
                        question: (e.data?.question as string) || '',
                        options: dedupeOptions((e.data?.options as string[]) || []),
                    }
                }
            }
        }

        return latestRequest
    }, [events, dedupeOptions])

    const handleUserInputSubmit = useCallback(async (text: string) => {
        if (!pendingUserInput || userInputSubmitting) return
        setUserInputSubmitting(true)
        try {
            const inputId = pendingUserInput.inputId
            if (!inputId) {
                console.error('[handleUserInputSubmit] input_id is empty, pendingUserInput:', pendingUserInput)
                return
            }
            setSubmittedUserInput(text)
            const res = await fetch(`/v1/agents/sessions/${session.id}/user-input`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ input_id: inputId, text }),
            })
            if (res.ok) {
                setUserInputResponse('')
            } else {
                const errBody = await res.text().catch(() => '')
                console.error('[handleUserInputSubmit] Error:', res.status, errBody)
                setSubmittedUserInput(null)
            }
        } finally {
            setUserInputSubmitting(false)
        }
    }, [pendingUserInput, userInputSubmitting, session.id])

    const resolvedUserInputs = useMemo(() => {
        const resolved: Array<{ inputId: string; question: string; response: string }> = []
        const questionMap = new Map<string, string>()
        for (const e of events) {
            if (e.type === 'user_input.requested') {
                const inputId = e.userInputId || ''
                questionMap.set(inputId, (e.data?.question as string) || '')
            }
        }
        for (const e of events) {
            if (e.type === 'user_input.received') {
                const inputId = e.userInputId || ''
                resolved.push({
                    inputId,
                    question: questionMap.get(inputId) || '',
                    response: (e.data?.response as string) || '',
                })
            }
        }
        return resolved
    }, [events])

    const cancelledUserInputs = useMemo(() => {
        const cancelled: Array<{ inputId: string; question: string; reason: string }> = []
        const questionMap = new Map<string, string>()
        for (const e of events) {
            if (e.type === 'user_input.requested') {
                const inputId = e.userInputId || ''
                questionMap.set(inputId, (e.data?.question as string) || '')
            }
        }
        for (const e of events) {
            if (e.type === 'user_input.cancelled') {
                const inputId = e.userInputId || ''
                cancelled.push({
                    inputId,
                    question: questionMap.get(inputId) || '',
                    reason: e.finishReason || (e.data?.reason as string) || 'timeout',
                })
            }
        }
        return cancelled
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
                    <LiveTokenCounter
                        persistedTokens={session.totalTokens}
                        events={events}
                        isStreaming={isStreaming}
                    />
                    {isStreaming && (
                        <span className="flex items-center gap-1.5 text-[10px] text-blue-400">
                            <span className="inline-block w-1.5 h-1.5 rounded-full bg-blue-400 animate-pulse" />
                            Streaming
                        </span>
                    )}
                    {(sandboxState.isReady || sandboxToolCalls.length > 0) && (
                        <button
                            type="button"
                            onClick={() => setSandboxSheetOpen(true)}
                            className="flex items-center gap-1.5 text-[10px] text-cyan-400 hover:text-cyan-300 transition-colors"
                        >
                            {sandboxToolCalls.some((tc) => tc.status === 'running') ? (
                                <Loader2 className="w-3 h-3 animate-spin" />
                            ) : (
                                <Box className="w-3 h-3" />
                            )}
                            Sandbox active
                            {sandboxToolCalls.length > 0 && (
                                <span className="px-1.5 py-0.5 rounded-full bg-cyan-500/15 text-cyan-300 font-medium">
                                    {sandboxToolCalls.length}
                                </span>
                            )}
                        </button>
                    )}
                    {(() => {
                        const urlEntries = Object.entries(exposedURLs)
                        if (urlEntries.length === 0) return null
                        if (urlEntries.length === 1) {
                            const [, url] = urlEntries[0]
                            return (
                                <a
                                    href={url}
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    className="flex items-center gap-1.5 text-[10px] text-cyan-400 hover:text-cyan-300 transition-colors"
                                >
                                    <Globe className="w-3 h-3" />
                                    Open App
                                    <ExternalLink className="w-2.5 h-2.5" />
                                </a>
                            )
                        }
                        return (
                            <div className="relative">
                                <button
                                    type="button"
                                    onClick={() => setUrlDropdownOpen((v) => !v)}
                                    className="flex items-center gap-1.5 text-[10px] text-cyan-400 hover:text-cyan-300 transition-colors"
                                >
                                    <Globe className="w-3 h-3" />
                                    Open App
                                    <ChevronDown className="w-2.5 h-2.5" />
                                </button>
                                {urlDropdownOpen && (
                                    <div className="absolute top-full left-0 mt-1 z-50 min-w-[140px] rounded-md border border-brand-main-700/50 bg-brand-main-900 shadow-lg py-1">
                                        {urlEntries.map(([port, url]) => (
                                            <a
                                                key={port}
                                                href={url}
                                                target="_blank"
                                                rel="noopener noreferrer"
                                                className="flex items-center gap-2 px-3 py-1.5 text-[11px] text-cyan-300 hover:bg-brand-main-800 transition-colors"
                                            >
                                                Port {port}
                                                <ExternalLink className="w-2.5 h-2.5 ml-auto opacity-50" />
                                            </a>
                                        ))}
                                    </div>
                                )}
                            </div>
                        )
                    })()}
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
                        <TurnCard key={turn.id} turn={turn} sessionId={session.id} toolResultsCache={toolResultsCache} hideSandboxTools />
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
                            {/* Live tool calls (sandbox tools shown in sheet instead) */}
                            {toolCallStarts
                                .filter((tc) => !SANDBOX_TOOLS.has(tc.toolName))
                                .map((tc, i) => {
                                    const ended = toolCallEnds.find((e) => e.toolCallId === tc.toolCallId)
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
                                        />
                                    )
                                })}

                            {/* Inline sandbox running indicator */}
                            {(() => {
                                const runningSandbox = sandboxToolCalls.filter((tc) => tc.status === 'running')
                                if (runningSandbox.length === 0) return null
                                const current = runningSandbox[runningSandbox.length - 1]
                                const label = SANDBOX_TOOL_LABELS[current.toolName] ?? current.toolName
                                return (
                                    <button
                                        type="button"
                                        onClick={() => setSandboxSheetOpen(true)}
                                        className="flex items-center gap-2 w-full rounded-lg px-3 py-2 border border-cyan-500/15 bg-cyan-500/5 hover:bg-cyan-500/10 transition-colors text-left"
                                    >
                                        <Loader2 className="w-3.5 h-3.5 text-cyan-400 animate-spin shrink-0" />
                                        <span className="text-xs text-cyan-300">
                                            Running in sandbox: <span className="font-medium">{label}</span>
                                        </span>
                                        {sandboxToolCalls.length > 1 && (
                                            <span className="ml-auto px-1.5 py-0.5 rounded-full bg-cyan-500/15 text-cyan-300 text-[10px] font-medium">
                                                {sandboxToolCalls.length} ops
                                            </span>
                                        )}
                                    </button>
                                )
                            })()}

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

                            {/* Port exposure events */}
                            {portExposeEvents.map((pe, i) => {
                                const data = pe.data || {}
                                const url = data.url as string | undefined
                                const port = data.port as number | undefined
                                return (
                                    <div
                                        key={`port-${i}`}
                                        className="flex items-center gap-2 rounded-lg px-3 py-2 text-xs border bg-cyan-500/8 text-cyan-300 border-cyan-500/15"
                                    >
                                        <Box className="w-3.5 h-3.5 shrink-0 text-cyan-400/70" />
                                        <span>Port {port} exposed</span>
                                        {url && (
                                            <a
                                                href={url}
                                                target="_blank"
                                                rel="noopener noreferrer"
                                                className="ml-1 inline-flex items-center gap-1 font-mono text-cyan-300 hover:text-cyan-200 underline underline-offset-2 decoration-cyan-500/30 hover:decoration-cyan-400/50 transition-colors"
                                            >
                                                {url}
                                                <ExternalLink className="w-3 h-3" />
                                            </a>
                                        )}
                                    </div>
                                )
                            })}

                            {/* Sandbox error */}
                            {sandboxState.hasError && (
                                <div className="rounded-xl bg-red-500/10 px-4 py-3 text-sm text-red-400 border border-red-500/15">
                                    Sandbox error: {sandboxState.errorMsg}
                                </div>
                            )}

                            {/* Resolved user input exchanges */}
                            {resolvedUserInputs.map((ui) => (
                                <div key={`ui-resolved-${ui.inputId}`} className="space-y-2">
                                    <div className="flex items-start gap-2.5 rounded-lg px-3 py-2.5 border border-brand-secondary-500/20 bg-brand-secondary-500/5">
                                        <MessageCircleQuestion className="w-4 h-4 text-brand-secondary-400 shrink-0 mt-0.5" />
                                        <div className="text-sm text-white/80">{ui.question}</div>
                                    </div>
                                    <div className="flex justify-end">
                                        <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                                            <div className="text-sm text-white/90">{ui.response}</div>
                                        </div>
                                    </div>
                                </div>
                            ))}

                            {/* Cancelled user input */}
                            {cancelledUserInputs.map((ui) => (
                                <div key={`ui-cancelled-${ui.inputId}`} className="flex items-start gap-2.5 rounded-lg px-3 py-2.5 border border-yellow-500/20 bg-yellow-500/5">
                                    <Clock className="w-4 h-4 text-yellow-400 shrink-0 mt-0.5" />
                                    <div>
                                        <div className="text-sm text-white/70">{ui.question}</div>
                                        <div className="text-xs text-yellow-400/70 mt-1">No response received ({ui.reason})</div>
                                    </div>
                                </div>
                            ))}

                            {/* Pending user input card (ask_user) */}
                            {pendingUserInput && !submittedUserInput && (
                                <div className="rounded-xl border border-brand-secondary-500/30 bg-brand-secondary-500/5 p-4 space-y-3">
                                    <div className="flex items-start gap-2.5">
                                        <MessageCircleQuestion className="w-5 h-5 text-brand-secondary-400 shrink-0 mt-0.5" />
                                        <div>
                                            <div className="text-sm text-white/90 font-medium">Agent needs your input</div>
                                            <div className="text-sm text-white/70 mt-1">{pendingUserInput.question}</div>
                                        </div>
                                    </div>

                                    {pendingUserInput.options.length > 0 && (
                                        <div className="flex flex-wrap gap-1.5 ml-7">
                                            {pendingUserInput.options.map((opt, i) => (
                                                <button
                                                    key={i}
                                                    type="button"
                                                    onClick={() => handleUserInputSubmit(opt)}
                                                    disabled={userInputSubmitting}
                                                    className="px-3 py-1.5 rounded-md border border-brand-main-600 bg-brand-main-800/40 hover:border-brand-secondary-500/60 hover:bg-brand-main-700/50 transition-colors text-xs text-white/80 disabled:opacity-50"
                                                >
                                                    {opt}
                                                </button>
                                            ))}
                                        </div>
                                    )}

                                    {/* Only show freeform text input when no options are provided */}
                                    {pendingUserInput.options.length === 0 && (
                                        <div className="flex gap-2 ml-7">
                                            <input
                                                type="text"
                                                value={userInputResponse}
                                                onChange={(e) => setUserInputResponse(e.target.value)}
                                                onKeyDown={(e) => {
                                                    if (e.key === 'Enter' && !e.shiftKey && userInputResponse.trim()) {
                                                        e.preventDefault()
                                                        handleUserInputSubmit(userInputResponse.trim())
                                                    }
                                                }}
                                                placeholder="Type your response..."
                                                disabled={userInputSubmitting}
                                                className="flex-1 bg-brand-main-900/60 border border-brand-main-600 rounded-lg px-3 py-2 text-sm text-white placeholder:text-white/25 focus:outline-none focus:ring-1 focus:ring-brand-secondary-500 disabled:opacity-50"
                                            />
                                            <Button
                                                size="xs"
                                                variant="default"
                                                type="button"
                                                onClick={() => handleUserInputSubmit(userInputResponse.trim())}
                                                disabled={userInputSubmitting || !userInputResponse.trim()}
                                            >
                                                {userInputSubmitting ? (
                                                    <Loader2 className="w-4 h-4 animate-spin" />
                                                ) : (
                                                    <Send className="w-4 h-4" />
                                                )}
                                            </Button>
                                        </div>
                                    )}

                                    <div className="flex items-center gap-1.5 ml-7 text-[10px] text-white/30">
                                        <Loader2 className="w-3 h-3 animate-spin" />
                                        Waiting for your response...
                                    </div>
                                </div>
                            )}

                            {/* Show submitted user input as a chat bubble (only if not already shown via resolved events) */}
                            {submittedUserInput && resolvedUserInputs.length === 0 && (
                                <div className="flex justify-end">
                                    <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                                        <div className="text-sm text-white/90 whitespace-pre-wrap">{submittedUserInput}</div>
                                    </div>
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

                    {/* Template selection cards — rendered outside events block
                        so they persist after streaming events are cleared */}
                    {pendingTemplates && pendingTemplates.length > 0 && (
                        <div className="space-y-2">
                            <div className="flex items-center gap-2">
                                <Box className="w-3 h-3 text-brand-secondary-400/70" />
                                <span className="text-[11px] text-white/50">Pick an environment</span>
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                                {pendingTemplates.map((tpl) => (
                                    <button
                                        key={tpl.id}
                                        type="button"
                                        onClick={() => handleTemplateSelect(tpl.slug, tpl.name)}
                                        className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-md border border-brand-main-600 bg-brand-main-800/40 hover:border-brand-secondary-500/60 hover:bg-brand-main-700/50 transition-colors text-left"
                                    >
                                        <Iconify.Icon icon={tpl.icon} className="w-3.5 h-3.5 shrink-0" style={{ color: tpl.iconColor }} />
                                        <span className="text-xs font-medium text-white/90">{tpl.name}</span>
                                        <span className="text-[10px] text-white/35">{tpl.description}</span>
                                    </button>
                                ))}
                            </div>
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
                        <div className="relative rounded-lg border border-brand-main-600 bg-brand-main-950 focus-within:ring-1 focus-within:ring-brand-secondary-500 transition-colors">
                            {mentionOpen && (
                                <FileMentionDropdown
                                    ref={mentionDropdownRef}
                                    sessionId={session.id}
                                    isOpen={mentionOpen}
                                    filter={mentionFilter}
                                    onSelect={handleMentionSelect}
                                    onClose={() => setMentionOpen(false)}
                                />
                            )}
                            <textarea
                                ref={textareaRef}
                                value={userInput}
                                onChange={handleInputChange}
                                onKeyDown={handleKeyDown}
                                placeholder="Message agent... (type @ to reference files)"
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
                                    {isStreaming ? (
                                        <Button
                                            size="xs"
                                            variant="default"
                                            type="button"
                                            onClick={handleStop}
                                            className="bg-red-500/15 hover:bg-red-500/25 text-red-400 border-red-500/20"
                                        >
                                            <Square className="w-3.5 h-3.5" />
                                            <span className="ml-1 text-xs">Stop</span>
                                        </Button>
                                    ) : (
                                        <>
                                            {userInput.trim() && (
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
                                                disabled={!userInput.trim()}
                                            >
                                                <ArrowUp className="w-4 h-4" />
                                            </Button>
                                        </>
                                    )}
                                </div>
                            </div>
                        </div>
                    </div>
                </div>
            )}

            {/* Sandbox operations side sheet */}
            <Sheet open={sandboxSheetOpen} onOpenChange={setSandboxSheetOpen}>
                <SheetContent side="right" className="sm:max-w-lg" overlayClassName="bg-transparent">
                    <SheetHeader>
                        <SheetTitle className="flex items-center gap-2 text-base">
                            <Terminal className="w-4 h-4 text-cyan-400" />
                            Sandbox Operations
                            {sandboxToolCalls.length > 0 && (
                                <span className="px-1.5 py-0.5 rounded-full bg-cyan-500/15 text-cyan-300 text-xs font-medium">
                                    {sandboxToolCalls.length}
                                </span>
                            )}
                        </SheetTitle>
                    </SheetHeader>
                    <SheetBody className="py-4">
                        {sandboxToolCalls.length === 0 ? (
                            <div className="flex flex-col items-center justify-center py-16 text-white/20">
                                <Terminal className="w-8 h-8 mb-3 text-cyan-500/20" />
                                <p className="text-sm">No sandbox operations yet</p>
                            </div>
                        ) : (
                            <div className="space-y-3">
                                {sandboxToolCalls.map((tc, i) => {
                                    const prevTurn = i > 0 ? sandboxToolCalls[i - 1].turnNumber : undefined
                                    const showTurnLabel = tc.turnNumber != null && tc.turnNumber !== prevTurn
                                    return (
                                        <div key={tc.key}>
                                            {showTurnLabel && (
                                                <div className="text-[10px] text-white/20 mb-1.5 pl-1">
                                                    Turn {tc.turnNumber}
                                                </div>
                                            )}
                                            <ToolCallCard
                                                toolCallId={tc.toolCallId}
                                                toolName={tc.toolName}
                                                toolArgs={tc.toolArgs}
                                                toolResult={tc.toolResult}
                                                toolSuccess={tc.toolSuccess}
                                                toolDurationMs={tc.toolDurationMs}
                                                status={tc.status}
                                                sandboxId={tc.sandboxId}
                                                sandboxExitCode={tc.sandboxExitCode}
                                                sandboxDurationMs={tc.sandboxDurationMs}
                                                sandboxParentDurationMs={tc.sandboxParentDurationMs}
                                                sessionId={tc.sessionId}
                                            />
                                        </div>
                                    )
                                })}
                                {sandboxToolCalls.some((tc) => tc.status === 'running') && (
                                    <div className="flex items-center gap-2 px-3 py-2 rounded-md bg-cyan-500/5 border border-cyan-500/10">
                                        <Loader2 className="w-3.5 h-3.5 text-cyan-400 animate-spin shrink-0" />
                                        <span className="text-xs text-cyan-300/70">Executing in sandbox...</span>
                                    </div>
                                )}
                            </div>
                        )}
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </div>
    )
}
