import { useMemo } from 'react'
import { Sparkles } from 'lucide-react'
import type { AgentSessionTurn } from '@/server/agents'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { ToolCallCard, SANDBOX_TOOLS } from './tool-call-card'
import { AgentMarkdown } from './agent-markdown'
import type { ToolResultCacheEntry } from './session-timeline'

interface ToolCall {
    id: string
    type: string
    function: {
        name: string
        arguments: string
    }
    /** Persisted result fields (enriched by backend checkpoint) */
    result?: string
    success?: boolean
    duration_ms?: number
    sandbox_parent_duration_ms?: number
}

interface TurnCardProps {
    turn: AgentSessionTurn
    sessionId?: string
    /** Cached tool results from streaming events so execution output survives turn persistence */
    toolResultsCache?: Record<string, ToolResultCacheEntry>
    /** When true, sandbox tool calls are hidden from inline rendering (shown in the sandbox sheet instead) */
    hideSandboxTools?: boolean
}

export function TurnCard({ turn, sessionId, toolResultsCache, hideSandboxTools }: TurnCardProps) {
    const toolCalls = useMemo<ToolCall[]>(() => {
        if (!turn.toolCalls) return []
        try {
            return JSON.parse(turn.toolCalls)
        } catch {
            return []
        }
    }, [turn.toolCalls])

    const visibleToolCalls = useMemo(() => {
        if (!hideSandboxTools) return toolCalls
        return toolCalls.filter((tc) => !SANDBOX_TOOLS.has(tc.function.name))
    }, [toolCalls, hideSandboxTools])

    const latencyMs = typeof turn.latencyMs === 'bigint' ? safeBigIntToNumber(turn.latencyMs) : Number(turn.latencyMs)

    return (
        <div className="space-y-4">
            {/* User message */}
            {turn.userInput && (
                <div className="flex justify-end">
                    <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                        <div className="text-sm text-white/90 whitespace-pre-wrap">{turn.userInput}</div>
                    </div>
                </div>
            )}

            {/* Tool calls */}
            {visibleToolCalls.length > 0 && (
                <div className="space-y-1.5">
                    {visibleToolCalls.map((tc) => {
                        const cached = toolResultsCache?.[tc.id]
                        // Prefer persisted result fields from enriched JSON, fall back to in-memory cache
                        const toolResult = tc.result ?? cached?.toolResult
                        const toolSuccess = tc.success ?? cached?.toolSuccess
                        const toolDurationMs = tc.duration_ms ?? cached?.toolDurationMs
                        const isSandbox = SANDBOX_TOOLS.has(tc.function.name)
                        return (
                            <ToolCallCard
                                key={tc.id}
                                toolCallId={tc.id}
                                toolName={tc.function.name}
                                toolArgs={tc.function.arguments}
                                toolResult={toolResult}
                                toolSuccess={toolSuccess}
                                toolDurationMs={toolDurationMs}
                                status={toolSuccess === false ? 'failed' : 'done'}
                                {...(isSandbox ? {
                                    sandboxId: cached?.sandboxId,
                                    sandboxExitCode: cached?.sandboxExitCode,
                                    sandboxDurationMs: cached?.sandboxDurationMs,
                                    sandboxParentDurationMs: tc.sandbox_parent_duration_ms ?? cached?.sandboxParentDurationMs,
                                    ...(sessionId ? { sessionId } : {}),
                                } : {})}
                            />
                        )
                    })}
                </div>
            )}

            {/* Assistant message */}
            {turn.assistantOutput && (
                <div className="flex gap-3">
                    <div className="shrink-0 w-6 h-6 rounded-full bg-brand-secondary-500/15 flex items-center justify-center mt-1">
                        <Sparkles className="w-3.5 h-3.5 text-brand-secondary-400" />
                    </div>
                    <div className="min-w-0 flex-1 text-sm text-white/85">
                        <AgentMarkdown>{turn.assistantOutput}</AgentMarkdown>
                    </div>
                </div>
            )}

            {/* Error */}
            {turn.error && (
                <div className="rounded-xl bg-red-500/10 px-4 py-3 text-sm text-red-400 border border-red-500/15">
                    {turn.error}
                </div>
            )}

            {/* Subtle turn metadata */}
            <div className="flex items-center gap-2 pl-9 text-[10px] text-white/15 select-none">
                <span>Turn {turn.turnNumber}</span>
                {turn.totalTokens > 0 && (
                    <>
                        <span className="text-white/10">·</span>
                        <span>{turn.totalTokens.toLocaleString()} tokens</span>
                    </>
                )}
                {latencyMs > 0 && (
                    <>
                        <span className="text-white/10">·</span>
                        <span>{latencyMs}ms</span>
                    </>
                )}
            </div>
        </div>
    )
}
