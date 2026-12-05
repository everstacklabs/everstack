/**
 * Pick a model for small, internal completions (e.g. writing a filter): a
 * connected provider's small, fast chat model, preferring anthropic, then
 * openai, then any provider; falling back to the first chat model. Pure, so it
 * is unit-tested against ListModels-shaped input.
 */

export type ProviderModelList = { provider: string; models: string[] }
export type PickedModel = { provider: string; model: string }

// Models that are not chat completions (embeddings, audio, images, moderation…).
const NOT_CHAT =
    /(embed|whisper|tts|dall-?e|gpt-image|imagen|image|moderation|audio|realtime|transcri|speech|rerank|search|computer-use|davinci|babbage|codex)/i

// Reasoning models reject temperature and spend output tokens thinking. The
// "-chat" variants (gpt-5-chat-latest) are plain chat models.
const REASONING = /^(o\d|gpt-5)(?!.*-chat)/i

// Small, fast chat models, best first. Reasoning "mini"s only win when no
// non-reasoning fast model is connected.
const FAST = [/haiku/i, /gpt-4\.1-mini|gpt-4o-mini/i, /flash/i, /[-.](mini|small|lite)\b/i]

const PREFERRED = ['anthropic', 'openai']

export function isChatModel(model: string): boolean {
    return !!model && !NOT_CHAT.test(model)
}

export function isReasoningModel(model: string): boolean {
    return REASONING.test(model.replace(/^.*\//, ''))
}

export function pickFastChatModel(providers: ProviderModelList[] | null | undefined): PickedModel | null {
    const list = (providers ?? []).filter((p) => p.models?.length)
    const rank = (p: ProviderModelList) => {
        const i = PREFERRED.indexOf(p.provider.toLowerCase())
        return i === -1 ? PREFERRED.length : i
    }
    const ordered = [...list].sort((a, b) => rank(a) - rank(b))
    const chats = ordered.map((p) => ({ provider: p.provider, models: p.models.filter(isChatModel) }))

    // Fast non-reasoning first; then, when a provider only offers reasoning
    // models (e.g. the gpt-5 family), its small one beats a flagship.
    for (const reasoning of [false, true]) {
        for (const p of chats) {
            for (const pattern of FAST) {
                const model = p.models.find((m) => pattern.test(m) && isReasoningModel(m) === reasoning)
                if (model) return { provider: p.provider, model }
            }
        }
    }
    for (const p of chats) {
        const model = p.models.find((m) => !isReasoningModel(m)) ?? p.models[0]
        if (model) return { provider: p.provider, model }
    }
    return null
}
