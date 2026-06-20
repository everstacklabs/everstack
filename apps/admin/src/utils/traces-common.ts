import type { Span } from "@everstack/proto/everstack/traces/v1/traces_pb"


export type SpanCategory =
    // Gateway-centric (legacy) categories
    | 'gateway'      // Gateway root operations
    | 'provider'     // LLM provider API calls
    | 'internal'     // Internal processing spans
    | 'cache'        // Cache lookup/store operations
    | 'function'     // Isolated function execution
    | 'tool_loop'    // Tool loop iterations
    // Semantic taxonomy (traces-module-replan section 5) — mirrors the Go
    // telemetry.ObservationType set so a span renders the same whether it ran
    // inside an agent, a workflow, a harness, or an integration call.
    | 'agent'        // Agent / sub-agent / turn
    | 'tool'         // Tool call
    | 'retriever'    // Memory / RAG / vector query
    | 'embedding'    // Embedding generation
    | 'sandbox'      // Code execution (exec / fs / git)
    | 'browser'      // Browser automation
    | 'computer'     // Computer-use action
    | 'guardrail'    // Safety / policy check
    | 'scorer'       // Eval / facet / judge execution
    | 'workflow'     // Workflow / Studio node, chain, composite step
    | 'control'      // Control flow (ifElse / router / loadBalancer)
    | 'http'         // httpRequest / webhook
    | 'integration'  // Connector call (GitHub, GitLab, ...)
    | 'harness'      // ADK / harness run
    | 'media'        // tts / stt / voiceClone

export type SpanImportance = 'primary' | 'secondary' | 'detail'

/**
 * Map a backend observation.type (telemetry.ObservationType) to a UI SpanCategory.
 * Returns undefined for the legacy/compat types (SPAN, EVENT, GENERATION, LLM) so
 * the span-name based classification in getSpanDisplayConfig still runs for them.
 */
export function categoryFromObservationType(obsType?: string): SpanCategory | undefined {
    switch ((obsType ?? '').toUpperCase()) {
        case 'AGENT': return 'agent'
        case 'TOOL': return 'tool'
        case 'RETRIEVER': return 'retriever'
        case 'EMBEDDING': return 'embedding'
        case 'CACHE': return 'cache'
        case 'SANDBOX': return 'sandbox'
        case 'BROWSER': return 'browser'
        case 'COMPUTER': return 'computer'
        case 'GUARDRAIL': return 'guardrail'
        case 'SCORER': return 'scorer'
        case 'WORKFLOW':
        case 'CHAIN': return 'workflow'
        case 'CONTROL': return 'control'
        case 'HTTP': return 'http'
        case 'INTEGRATION': return 'integration'
        case 'HARNESS': return 'harness'
        case 'MEDIA': return 'media'
        default: return undefined
    }
}

const PRIMARY_CATEGORIES: ReadonlySet<SpanCategory> = new Set<SpanCategory>(['agent', 'workflow'])

/** Default importance for a semantic category (roots are primary, the rest secondary). */
export function importanceForCategory(category: SpanCategory): SpanImportance {
    return PRIMARY_CATEGORIES.has(category) ? 'primary' : 'secondary'
}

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
