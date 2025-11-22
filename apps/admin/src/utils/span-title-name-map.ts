// Map technical span names to human-readable titles

import type { Span } from "@everstack/proto/everstack/traces/v1/traces_pb"
import { capitalize } from "@everstack/utils/functions/capitalize"
import { getProviderName } from "./extract-provider-name"
import { getAttr, type SpanDisplayConfig } from "./traces-common"

const mappings: Record<string, string> = {
    'gateway.chat.completion': 'Chat Completion',
    'gateway.request.normalize': 'Request Normalization',
    'gateway.model.resolution': 'Model Resolution',
    'gateway.response.process': 'Response Processing',
    'provider.openai.chat': 'OpenAI API Call',
    'provider.anthropic.chat': 'Anthropic API Call',
    'provider.google.chat': 'Google API Call',
}

export function getSpanDisplayName(spanName: string): string {
    // Check exact match first
    if (mappings[spanName]) return mappings[spanName]

    // Pattern matching for provider calls
    if (spanName.startsWith('provider.')) {
        const provider = spanName.split('.')[1]
        return `${capitalize(provider)} API Call`
    }

    // Pattern matching for gateway operations
    if (spanName.startsWith('gateway.')) {
        const operation = spanName.split('.').slice(1).join(' ')
        return operation.split('.').map(capitalize).join(' ')
    }

    // Fallback: capitalize and format
    return spanName.split('.').map(capitalize).join(' ')
}

export function getSpanDisplayConfig(span: Span): SpanDisplayConfig {
    const obsType = getAttr(span, 'observation.type')
    const provider = getProviderName(span)
    const spanName = span.spanName

    // Provider API calls (GENERATION type or provider.* spans)
    if (obsType === 'GENERATION' || spanName.startsWith('provider.')) {
        const model = getAttr(span, 'llm.response.model') || getAttr(span, 'llm.request.model')
        return {
            title: getSpanDisplayName(spanName),
            subtitle: model,
            category: 'provider',
            importance: 'primary',
            provider: provider
        }
    }

    // Gateway root span (chat completion)
    if (spanName === 'gateway.chat.completion') {
        return {
            title: 'Chat Completion',
            subtitle: provider ? `via ${capitalize(provider)}` : undefined,
            category: 'gateway',
            importance: 'primary',
            provider: provider
        }
    }

    // Other gateway operations
    if (spanName.startsWith('gateway.')) {
        return {
            title: getSpanDisplayName(spanName),
            category: 'internal',
            importance: 'detail'
        }
    }

    // Fallback for unknown spans
    return {
        title: getSpanDisplayName(spanName),
        category: 'internal',
        importance: 'detail'
    }
}