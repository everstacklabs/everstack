import { useMemo, useRef } from 'react'
import type { AgentStreamEvent } from '@/lib/sse-utils'

interface LiveTokenCount {
    promptTokens: number
    completionTokens: number
    totalTokens: number
}

const ZERO_TOKENS: LiveTokenCount = { promptTokens: 0, completionTokens: 0, totalTokens: 0 }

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
