/**
 * Server side of AI-written filters: which model writes them, and the one
 * completion call. The call goes through the org's own gateway, so it uses the
 * org's provider key, counts toward its usage and cost, and shows up in its
 * Traces list like any other completion.
 *
 * Deliberately sends no request `metadata`: the gateway does not record it on
 * the trace (only session_id/thread_id are read), it is forwarded to the
 * provider, and on OpenAI any metadata flips `store=true`
 * (internal/providers/openai/client.go). A tag would identify nothing and
 * change how the customer's provider account stores the call.
 */

import { listGatewayModels } from './gateway'
import { deltaText, streamChatCompletion } from './playground'
import type { AiFilterComplete } from '@/utils/esql/ai-filter'
import { isReasoningModel, pickFastChatModel, type PickedModel } from '@/utils/model-picker'

/** The model that writes filters, or null when no provider is connected. */
export async function getFilterModel(): Promise<PickedModel | null> {
    const providers = await listGatewayModels()
    return pickFastChatModel(providers.map((p) => ({ provider: p.provider, models: [...p.models] })))
}

/** A completion function for writeFilter(), bound to one model. */
export function filterCompletion(model: string): AiFilterComplete {
    return async (messages, signal) => {
        const reasoning = isReasoningModel(model)
        let text = ''
        for await (const chunk of streamChatCompletion(
            {
                model,
                messages,
                // Reasoning models reject temperature and think out loud first.
                temperature: reasoning ? undefined : 0,
                maxTokens: reasoning ? 2048 : 200,
            },
            { signal },
        )) {
            text += deltaText(chunk)
        }
        return text
    }
}
