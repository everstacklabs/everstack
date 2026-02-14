import { useMemo } from 'react'
import type { AgentStreamEvent } from '@/lib/sse-utils'

interface LiveTokenCount {
    promptTokens: number
    completionTokens: number
    totalTokens: number
}

/**
 * Derives cumulative token counts from streamed SSE events.
 * Sums `promptTokens`, `completionTokens`, and `totalTokens`
 * from all `llm.end` events in the array.
 */
export function useLiveTokenCount(events: AgentStreamEvent[]): LiveTokenCount {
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

        return { promptTokens, completionTokens, totalTokens }
    }, [events])
}
