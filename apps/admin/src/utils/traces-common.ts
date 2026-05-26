import type { Span } from "@everstacklabs/proto/everstack/traces/v1/traces_pb"


export type SpanCategory =
    | 'gateway'      // Gateway root operations
    | 'provider'     // LLM provider API calls
    | 'internal'     // Internal processing spans
    | 'cache'        // Cache lookup/store operations
    | 'function'     // Isolated function execution
    | 'tool_loop'    // Tool loop iterations

export type SpanImportance = 'primary' | 'secondary' | 'detail'

export interface SpanDisplayConfig {
    title: string
    subtitle?: string
    category: SpanCategory
    importance: SpanImportance
    provider?: string
    stepNumber?: number  // For ordering provider calls in tool loops
}


export function getAttr(span: Span, key: string, fallback?: any) {
    return span.spanAttributes?.[key] ?? fallback
}

export function getMetric(span: Span, key: string): number {
    const val = span.spanAttributes?.[key]
    return val ? Number(val) : 0
}
