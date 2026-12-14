import type { Span, Trace } from "@everstack/proto/everstack/traces/v1/traces_pb"
import { getAttr } from "./traces-common"

/**
 * Provider attribute keys in read-side coalesce order. Mirrors `providerAttrs`
 * in internal/query/handlers/traces/semconv.go so the trace list, the span
 * tree, the span header and the trace summary all name the same provider.
 */
export const PROVIDER_ATTR_KEYS = [
    'llm.provider',
    'gen_ai.provider.name', // OTel GenAI canonical (supersedes gen_ai.system)
    'model.provider', // gateway model-resolution span
    'provider',
    'gen_ai.system', // May describe a compatibility protocol rather than the provider.
    'llm.system', // read by cost enrichment (internal/api/http/otlp/cost_enrichment.go)
] as const

/**
 * OTel GenAI well-known provider values (and their older gen_ai.system
 * spellings) mapped to the ids the console's logos and names are keyed by.
 */
const SEMCONV_PROVIDER_IDS: Record<string, string> = {
    'aws.bedrock': 'aws-bedrock',
    'azure.ai.openai': 'azure-openai',
    'az.ai.openai': 'azure-openai',
    'azure.ai.inference': 'azure',
    'az.ai.inference': 'azure',
    'gcp.vertex_ai': 'vertex-ai',
    vertex_ai: 'vertex-ai',
    'gcp.gen_ai': 'vertex-ai',
    'gcp.gemini': 'google',
    gemini: 'google',
    mistral_ai: 'mistral',
    x_ai: 'xai',
    together_ai: 'together',
    fireworks_ai: 'fireworks',
    hugging_face: 'huggingface',
}

/** One spelling per provider: `gcp.vertex_ai` becomes `vertex-ai`, `OpenAI` becomes `openai`. */
export function normalizeProviderId(provider: string): string {
    const id = provider.trim().toLowerCase()
    return SEMCONV_PROVIDER_IDS[id] ?? id
}

/** Model attribute keys in read-side coalesce order (`modelAttrs` in semconv.go). */
export const MODEL_ATTR_KEYS = [
    'gen_ai.response.model',
    'llm.response.model',
    'model.served',
    'model.resolved',
    'llm.model',
    'llm.model_name',
    'gen_ai.request.model',
    'llm.request.model',
    'model', // coding agents' bare key
] as const

// The generation identity is taken from the attempt that answered. The
// gateway fields also cover requests with no recorded generation.
export function traceModelName(row: Pick<Trace, 'llmModel' | 'servedModel' | 'requestedModel'>) {
    return row.llmModel || row.servedModel || row.requestedModel || ''
}

// Get provider name from span
export function getProviderName(span: Span): string | undefined {
    for (const key of PROVIDER_ATTR_KEYS) {
        const value = String(getAttr(span, key) ?? '').trim()
        if (value) return normalizeProviderId(value)
    }

    // Extract from span name for provider spans
    if (span.spanName.startsWith('provider.')) {
        return normalizeProviderId(span.spanName.split('.')[1])
    }

    return undefined
}

/** The model a span ran on, from the first model key it carries. */
export function getSpanModelName(span: Span): string | undefined {
    for (const key of MODEL_ATTR_KEYS) {
        const value = String(getAttr(span, key) ?? '').trim()
        if (value) return value
    }
    return undefined
}

const PROVIDER_DISPLAY_NAMES: Record<string, string> = {
    openai: 'OpenAI',
    'azure-openai': 'Azure OpenAI',
    azure: 'Azure OpenAI',
    'aws-bedrock': 'AWS Bedrock',
    aws: 'AWS',
    'nvidia-nim': 'NVIDIA NIM',
    bedrock: 'AWS Bedrock',
    'vertex-ai': 'Vertex AI',
    vertex: 'Vertex AI',
    'google-vertex': 'Vertex AI',
    gemini: 'Gemini',
    xai: 'xAI',
    deepseek: 'DeepSeek',
    openrouter: 'OpenRouter',
    togetherai: 'Together AI',
    together: 'Together AI',
    'together-ai': 'Together AI',
    huggingface: 'Hugging Face',
    'hugging-face': 'Hugging Face',
    perplexity: 'Perplexity',
    fireworks: 'Fireworks',
    'fireworks-ai': 'Fireworks',
    ollama: 'Ollama',
    siliconflow: 'SiliconFlow',
    stepfun: 'StepFun',
    voyage: 'Voyage AI',
    vllm: 'vLLM',
    litellm: 'LiteLLM',
}

/** How a provider id is written for people: `openai` becomes "OpenAI", `anthropic` becomes "Anthropic". */
export function providerDisplayName(provider: string): string {
    const id = normalizeProviderId(provider)
    return PROVIDER_DISPLAY_NAMES[id] ?? (id ? id[0].toUpperCase() + id.slice(1) : provider)
}
