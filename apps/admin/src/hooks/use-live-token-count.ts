import { useMemo, useRef } from 'react'
import type { AgentStreamEvent } from '@/lib/sse-utils'

interface LiveTokenCount {
    promptTokens: number
    completionTokens: number
    totalTokens: number
}

const ZERO_TOKENS: LiveTokenCount = { promptTokens: 0, completionTokens: 0, totalTokens: 0 }

/**
 * Returns the most-recent llm.end event's promptTokens — i.e. the size
 * of the conversation context at the latest LLM call. This is what to
 * compare against max_context_tokens to render a "context used" gauge.
 *
 * Cumulative sums (see useLiveTokenCount) are wrong for that purpose
 * because each turn's prompt re-includes the entire history.
 *
 * Returns 0 if no llm.end event has fired yet.
 */
export function useLatestPromptTokens(events: AgentStreamEvent[]): number {
    return useMemo(() => {
        for (let i = events.length - 1; i >= 0; i--) {
            const e = events[i]
            if (e.type === 'llm.end') {
                return e.promptTokens || 0
            }
        }
        return 0
    }, [events])
}

/**
 * Derives cumulative token counts from streamed SSE events.
 * Sums `promptTokens`, `completionTokens`, and `totalTokens`
 * from all `llm.end` events in the array.
 *
 * Returns a stable object reference when values haven't changed.
 */
export function useLiveTokenCount(events: AgentStreamEvent[]): LiveTokenCount {
    const prevRef = useRef(ZERO_TOKENS)

    return useMemo(() => {
        let promptTokens = 0
        let completionTokens = 0
        let totalTokens = 0

        for (const e of events) {
            if (e.type === 'llm.end') {
                promptTokens += e.promptTokens || 0
                completionTokens += e.completionTokens || 0
                totalTokens += e.totalTokens || 0
            }
        }

        const prev = prevRef.current
        if (
            prev.promptTokens === promptTokens &&
            prev.completionTokens === completionTokens &&
            prev.totalTokens === totalTokens
        ) {
            return prev
        }

        const next = { promptTokens, completionTokens, totalTokens }
        prevRef.current = next
        return next
    }, [events])
}
