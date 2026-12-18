/**
 * Cross-vocabulary span metric extraction.
 *
 * Spans reach us from several instrumentations that each spell token/cost/timing
 * attributes differently: Everstack-native (`llm.tokens.*`, `llm.cost.*`), the
 * OpenTelemetry GenAI semconv (`gen_ai.usage.*`), OpenInference (`llm.token_count.*`),
 * and coding agents like Claude Code (bare `input_tokens` / `output_tokens` /
 * `cache_read_tokens` / `cache_creation_tokens`, `ttft_ms`, `cost.estimated_usd`).
 *
 * These helpers coalesce across all of them so the trace UI shows real numbers
 * regardless of which SDK produced the span. The key lists mirror
 * `internal/query/handlers/traces/semconv.go` so the read-model columns and the
 * client agree.
 */
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getAttr } from './traces-common'

function num(v: unknown): number {
    if (v == null || v === '') return 0
    const n = typeof v === 'number' ? v : Number(v)
    return Number.isFinite(n) ? n : 0
}

/** First strictly-positive numeric attribute among the given keys. */
function firstNum(span: Span, keys: readonly string[]): number {
    for (const k of keys) {
        const n = num(getAttr(span, k))
        if (n > 0) return n
    }
    return 0
}

const INPUT_TOKEN_KEYS = [
    'llm.tokens.input',
    'gen_ai.usage.input_tokens',
    'gen_ai.usage.prompt_tokens',
    'llm.token_count.prompt',
    'llm.usage.prompt_tokens',
    'input_token_count',
    'agent.tokens.input',
    'input_tokens',
] as const
const OUTPUT_TOKEN_KEYS = [
    'llm.tokens.output',
    'gen_ai.usage.output_tokens',
    'gen_ai.usage.completion_tokens',
    'llm.token_count.completion',
    'llm.usage.completion_tokens',
    'output_token_count',
    'agent.tokens.output',
    'output_tokens',
] as const
const TOTAL_TOKEN_KEYS = [
    'llm.tokens.total',
    'gen_ai.usage.total_tokens',
    'llm.token_count.total',
    'llm.usage.total_tokens',
    'total_tokens',
    'total_token_count',
    'agent.tokens.total',
] as const
const CACHE_READ_KEYS = [
    'llm.tokens.cache_read',
    'gen_ai.usage.cache_read.input_tokens',
    'gen_ai.usage.cache_read_input_tokens',
    'llm.token_count.cache_read',
    'cache_read_tokens',
    'cache_read_input_tokens',
] as const
const CACHE_WRITE_KEYS = [
    'llm.tokens.cache_creation',
    'llm.tokens.cache_write',
    'gen_ai.usage.cache_creation.input_tokens',
    'gen_ai.usage.cache_write.input_tokens',
    'gen_ai.usage.cache_creation_input_tokens',
    'gen_ai.usage.cache_write_input_tokens',
    'llm.token_count.cache_write',
    'cache_creation_tokens',
    'cache_creation_input_tokens',
] as const
const HOUR_WRITE_KEYS = ['llm.tokens.cache_write_1h', 'cache_creation.ephemeral_1h_input_tokens'] as const
const COST_KEYS = ['llm.cost.total', 'cost_usd', 'gen_ai.usage.cost', 'cost.actual_usd', 'cost.estimated_usd'] as const
// Time to first token. Native/OTel keys are nanoseconds; coding agents emit ms.
const TTFT_NS_KEYS = ['llm.stream.time_to_first_token', 'llm.time_to_first_token_ns', 'llm.ttft_ns'] as const
const TTFT_MS_KEYS = ['ttft_ms'] as const

export interface SpanTokens {
    /** A provider supplied mutually inconsistent or malformed counts. */
    invalid?: boolean
    input: number
    output: number
    cacheRead: number
    cacheWrite: number
    /** Subset of writes. */
    cacheWrite1h: number
    reasoning: number
    audio: number
    text: number
    invalidTotal?: boolean
    /** Inclusive input plus output. Bare coding-agent input omits cache. */
    total: number
}

export function getSpanTokens(span: Span): SpanTokens {
    const first = (keys: readonly string[]) => keys.find((key) => String(getAttr(span, key) ?? '').trim() !== '')
    const count = (key?: string) => {
        const n = key ? Number(getAttr(span, key)) : 0
        return Number.isInteger(n) && n >= 0 && n <= 2147483647 ? n : NaN
    }
    const inputKey = first(INPUT_TOKEN_KEYS)
    const readKey = first(CACHE_READ_KEYS)
    const writeKey = first(CACHE_WRITE_KEYS)
    const output = count(first(OUTPUT_TOKEN_KEYS))
    const cacheWrite = count(writeKey)
    const cachedKey = first(['llm.tokens.cached'])
    const cacheRead = readKey ? count(readKey) : cachedKey ? count(cachedKey) - cacheWrite : 0
    const hourWrite = count(first(HOUR_WRITE_KEYS))
    const bare =
        inputKey === 'input_tokens' || (!inputKey && (readKey?.startsWith('cache_') || writeKey?.startsWith('cache_')))
    const base = count(inputKey)
    const input = base + (bare ? cacheRead + cacheWrite : 0)
    if (
        ![base, output, cacheRead, cacheWrite, hourWrite].every(Number.isFinite) ||
        cacheRead < 0 || cacheRead + cacheWrite > input || hourWrite > cacheWrite
    ) {
        return {
            input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cacheWrite1h: 0,
            reasoning: 0, audio: 0, text: 0, total: 0, invalid: true,
        }
    }
    const reported = count(first(TOTAL_TOKEN_KEYS))
    // Only count output details that fit in the same call. A bad split must
    // never borrow an output budget from a sibling generation.
    const subset = (keys: string[], remaining: number) => {
        const n = count(first(keys))
        return n <= remaining ? n : 0
    }
    const reasoning = subset(['llm.tokens.reasoning', 'gen_ai.usage.reasoning_tokens', 'llm.token_count.reasoning', 'reasoning_tokens'], output)
    const audio = subset(['llm.tokens.audio'], output - reasoning)
    const text = subset(['llm.tokens.text'], output - reasoning - audio)
    return {
        input, output, cacheRead, cacheWrite, cacheWrite1h: hourWrite, reasoning, audio, text,
        total: reported || input + output, invalidTotal: !Number.isFinite(reported),
    }
}

/** Explicit amounts, including zero, precede catalog estimates. */
export function getSpanPrice(span: Span): { cost: number; source: string } | undefined {
    for (const key of COST_KEYS) {
        let raw = getAttr(span, key)
        let source: string = key
        if (key === 'llm.cost.total' && !isUsd(getAttr(span, 'llm.cost.currency'))) continue
        if (key === 'llm.cost.total' && !String(raw ?? '').trim()) {
            const details = getAttr(span, 'llm.cost_details')
            if (!details) continue
            try {
                const parsed = JSON.parse(details)
                if (!isUsd(parsed?.currency)) continue
                raw = parsed?.total
                if (typeof raw !== 'number') continue
                source = 'llm.cost_details'
            } catch {
                continue
            }
        }
        if (raw == null || String(raw).trim() === '') continue
        const cost = Number(raw)
        if (!Number.isFinite(cost) || cost < 0) continue
        if (
            cost === 0 &&
            (String(getAttr(span, 'cost.unpriced')) === 'true' ||
                (key === 'cost.estimated_usd' && getAttr(span, 'cost.pricing_model') === 'unknown'))
        )
            continue
        return { cost, source: getAttr(span, 'cost.source') || source }
    }
    return undefined
}

function isUsd(raw: unknown) {
    const currency = String(raw ?? '').trim().toUpperCase()
    return !currency || currency === 'USD'
}

// An incomplete aggregate may retain the only surviving subtotal. Never
// use it as a price for the entire call or add it to a measured child.
export function getKnownSpanAmount(span: Span) {
    const price = getSpanPrice(span)
    if (price || String(getAttr(span, 'cost.unpriced')) !== 'true') return price
    const source = 'cost.known_subtotal_usd'
    const cost = Number(getAttr(span, source))
    return Number.isFinite(cost) && cost > 0 ? { cost, source } : undefined
}

function component(raw: unknown) {
    if (typeof raw !== 'number' && (typeof raw !== 'string' || !raw.trim())) return undefined
    const n = Number(raw)
    return Number.isFinite(n) && n >= 0 ? n : undefined
}

/** A price split is supporting detail. It can be absent or omit other fees. */
export function getSpanCostDetails(span: Span) {
    const cost = getKnownSpanAmount(span)?.cost
    const partial = String(getAttr(span, 'cost.unpriced')) === 'true'
    const usd = isUsd(getAttr(span, 'llm.cost.currency'))
    let input = usd ? component(getAttr(span, 'llm.cost.input')) : undefined
    let output = usd ? component(getAttr(span, 'llm.cost.output')) : undefined
    const legacy = getAttr(span, 'llm.cost_details')
    if (usd && legacy && input == null && output == null) {
        try {
            const parts = JSON.parse(legacy)
            if (isUsd(parts?.currency)) {
                input = component(parts?.input)
                output = component(parts?.output)
            }
        } catch {
            // Malformed legacy data cannot override a measured USD split.
        }
    }
    if (input == null && output == null) {
        input = component(getAttr(span, 'cost.input_usd'))
        output = component(getAttr(span, 'cost.output_usd'))
    }
    // Allow floating point addition (e.g. 0.1 + 0.2). A conflicting
    // estimate cannot be the breakdown of a supplied lower amount.
    if (cost != null && (input ?? 0) + (output ?? 0) > cost * (1 + 4 * Number.EPSILON)) {
        input = output = undefined
    }
    return { cost, partial, input, output }
}

export function getSpanCostUSD(span: Span): number {
    return getSpanPrice(span)?.cost ?? 0
}

/** Time to first token in milliseconds, normalising ns sources to ms. */
export function getSpanTtftMs(span: Span): number {
    for (const k of TTFT_NS_KEYS) {
        const n = num(getAttr(span, k))
        if (n > 0) return n / 1_000_000
    }
    return firstNum(span, TTFT_MS_KEYS)
}

/**
 * Does this span represent an LLM/model generation? Covers the Everstack gateway
 * (`provider.*` / observation.type GENERATION), the OTel GenAI semconv, and
 * coding-agent SDKs (`span.type=llm_request`, `*.llm_request`, `gen_ai.*`).
 */
export function isGenerationSpan(span: Span): boolean {
    if (span.spanName.startsWith('provider.')) return true
    const obs = String(getAttr(span, 'observation.type') ?? '').toUpperCase()
    if (obs === 'GENERATION' || obs === 'LLM') return true
    const st = String(getAttr(span, 'span.type') ?? '').toLowerCase()
    if (st === 'llm_request' || st === 'generation' || st === 'llm') return true
    const name = span.spanName.toLowerCase()
    return (
        name.includes('llm_request') ||
        name.startsWith('gen_ai') ||
        Boolean(
            getAttr(span, 'gen_ai.operation.name') ||
            getAttr(span, 'gen_ai.usage.input_tokens') ||
            getAttr(span, 'gen_ai.usage.output_tokens'),
        )
    )
}
