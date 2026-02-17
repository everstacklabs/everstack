import { useMemo, useState } from 'react'
import type { AgentSessionTurn } from '@/server/agents'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { ToolCallCard, SANDBOX_TOOLS } from './tool-call-card'
import { AgentMarkdown } from './agent-markdown'
import { MentionText } from './mention-text'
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
    /** Tool call rendering mode. summary collapses calls behind a compact header. */
    toolCallView?: 'full' | 'summary'
    /** In summary mode, show only failed calls until expanded. */
    showFailedToolCallsOnly?: boolean
}

function formatToolBreakdown(toolNames: string[]): string {
    if (toolNames.length === 0) return ''
    const counts = new Map<string, number>()
    for (const name of toolNames) {
        const normalizedName = typeof name === 'string' ? name : String(name ?? 'unknown')
        counts.set(normalizedName, (counts.get(normalizedName) ?? 0) + 1)
    }
    const entries = Array.from(counts.entries()).sort((a, b) => {
        if (b[1] !== a[1]) return b[1] - a[1]
        return String(a[0] ?? '').localeCompare(String(b[0] ?? ''))
    })
    const top = entries.slice(0, 3).map(([name, count]) => `${name} x${count}`)
    const extra = entries.length - top.length
    return extra > 0 ? `${top.join(', ')} +${extra} more` : top.join(', ')
}

export function TurnCard({
    turn,
    sessionId,
    toolResultsCache,
    hideSandboxTools,
    toolCallView = 'full',
    showFailedToolCallsOnly = false,
}: TurnCardProps) {
    const [toolCallDetailsOverride, setToolCallDetailsOverride] = useState<'auto' | 'open' | 'closed'>('auto')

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
    const failedToolCalls = useMemo(
        () => visibleToolCalls.filter((tc) => (tc.success ?? toolResultsCache?.[tc.id]?.toolSuccess) === false),
        [toolResultsCache, visibleToolCalls],
    )
    const useSummaryView = toolCallView === 'summary'
    const autoExpandSummary = failedToolCalls.length > 0
    const showToolDetails = !useSummaryView || toolCallDetailsOverride === 'open' || (toolCallDetailsOverride === 'auto' && autoExpandSummary)
    const detailedToolCalls = useMemo(() => {
        if (!useSummaryView) return visibleToolCalls
        if (!showToolDetails) return []
        // In summary mode, keep failure-driven auto expansion compact by showing
        // only failed tools unless the user explicitly opens full details.
        if (showFailedToolCallsOnly && toolCallDetailsOverride !== 'open') {
            return failedToolCalls
        }
        return visibleToolCalls
    }, [failedToolCalls, showFailedToolCallsOnly, showToolDetails, toolCallDetailsOverride, useSummaryView, visibleToolCalls])
    const toolBreakdown = useMemo(
        () => formatToolBreakdown(visibleToolCalls.map((tc) => tc.function.name)),
        [visibleToolCalls],
    )

    const latencyMs = typeof turn.latencyMs === 'bigint' ? safeBigIntToNumber(turn.latencyMs) : Number(turn.latencyMs)

    return (
        <div className="space-y-4">
            {/* User message */}
            {turn.userInput && (
                <div className="flex justify-end">
                    <div className="max-w-[80%] rounded-2xl bg-brand-secondary-700/15 px-4 py-3">
                        <MentionText className="text-sm text-white/90 whitespace-pre-wrap">{turn.userInput}</MentionText>
                    </div>
                </div>
            )}

            {/* Tool calls */}
            {visibleToolCalls.length > 0 && (
                <div className="space-y-1.5">
                    {useSummaryView && (
                        <div className="flex items-center gap-2 rounded-lg px-3 py-2 border border-brand-main-700/40 bg-brand-main-900/40">
                            <span className="text-xs text-white/70">
                                Used {visibleToolCalls.length} tool{visibleToolCalls.length === 1 ? '' : 's'}
                                {toolBreakdown && <span className="text-white/45"> ({toolBreakdown})</span>}
                                {failedToolCalls.length > 0 && (
                                    <span className="text-red-400"> ({failedToolCalls.length} failed)</span>
                                )}
                            </span>
                            <button
                                type="button"
                                onClick={() => setToolCallDetailsOverride(showToolDetails ? 'closed' : 'open')}
                                className="ml-auto text-[11px] text-cyan-300 hover:text-cyan-200 transition-colors"
                            >
                                {showToolDetails ? 'Hide details' : 'Debug details'}
                            </button>
                        </div>
                    )}
                    {showToolDetails && detailedToolCalls.map((tc) => {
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
                <div className="min-w-0">
                    <div className="w-full rounded-2xl border border-brand-main-700/40 px-4 py-3 text-sm text-white/90">
                        <AgentMarkdown variant="chat">{turn.assistantOutput}</AgentMarkdown>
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
            <div className="flex items-center gap-2 text-[10px] text-white/15 select-none">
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
