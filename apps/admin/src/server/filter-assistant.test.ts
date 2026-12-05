import { beforeEach, describe, expect, it, vi } from 'vitest'

const listGatewayModels = vi.fn()
const streamChatCompletion = vi.fn()

vi.mock('./gateway', () => ({ listGatewayModels: () => listGatewayModels() }))
vi.mock('./playground', () => ({
    streamChatCompletion: (...args: unknown[]) => streamChatCompletion(...args),
    deltaText: (chunk: { text: string }) => chunk.text,
}))

import { filterCompletion, getFilterModel } from './filter-assistant'

async function* chunks(...parts: string[]) {
    for (const text of parts) yield { text }
}

beforeEach(() => {
    listGatewayModels.mockReset()
    streamChatCompletion.mockReset()
})

describe('getFilterModel', () => {
    it('returns null when no provider is connected', async () => {
        listGatewayModels.mockResolvedValue([])
        expect(await getFilterModel()).toBeNull()
    })

    it('picks a small model from the connected providers', async () => {
        listGatewayModels.mockResolvedValue([{ provider: 'anthropic', models: ['claude-opus-4-1', 'claude-haiku-4-5'] }])
        expect(await getFilterModel()).toEqual({ provider: 'anthropic', model: 'claude-haiku-4-5' })
    })
})

describe('filterCompletion', () => {
    const messages = [{ role: 'user' as const, text: 'Request: slow calls\nReply:' }]

    it('streams at temperature 0 with a small budget and no metadata', async () => {
        streamChatCompletion.mockReturnValue(chunks('status:', 'error'))
        const signal = new AbortController().signal
        expect(await filterCompletion('claude-haiku-4-5')(messages, signal)).toBe('status:error')
        const [params, opts] = streamChatCompletion.mock.calls[0]
        expect(params).toEqual({ model: 'claude-haiku-4-5', messages, temperature: 0, maxTokens: 200 })
        expect(params).not.toHaveProperty('metadata')
        expect(opts).toEqual({ signal })
    })

    it('sends no temperature to reasoning models and gives them room to think', async () => {
        streamChatCompletion.mockReturnValue(chunks('cost > 0.05'))
        await filterCompletion('gpt-5.4-mini')(messages)
        const [params] = streamChatCompletion.mock.calls[0]
        expect(params.temperature).toBeUndefined()
        expect(params.maxTokens).toBe(2048)
        expect(params).not.toHaveProperty('metadata')
    })
})
