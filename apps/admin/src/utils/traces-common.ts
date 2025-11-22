import type { Span } from "@everstack/proto/everstack/traces/v1/traces_pb"


export type SpanCategory = 'gateway' | 'provider' | 'internal'
export type SpanImportance = 'primary' | 'secondary' | 'detail'

export interface SpanDisplayConfig {
    title: string
    subtitle?: string
    category: SpanCategory
    importance: SpanImportance
    provider?: string
}


export function getAttr(span: Span, key: string, fallback?: any) {
    return span.spanAttributes?.[key] ?? fallback
}

export function getMetric(span: Span, key: string): number {
    const val = span.spanAttributes?.[key]
    return val ? Number(val) : 0
}
