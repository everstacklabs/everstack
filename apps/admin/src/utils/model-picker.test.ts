import { describe, expect, it } from 'vitest'
import { isChatModel, isReasoningModel, pickFastChatModel } from './model-picker'

describe('pickFastChatModel', () => {
    it('returns null when nothing is connected', () => {
        expect(pickFastChatModel([])).toBeNull()
        expect(pickFastChatModel(null)).toBeNull()
        expect(pickFastChatModel([{ provider: 'openai', models: [] }])).toBeNull()
        expect(pickFastChatModel([{ provider: 'openai', models: ['text-embedding-3-small'] }])).toBeNull()
    })

    it('prefers a small anthropic model over a big one listed first', () => {
        expect(
            pickFastChatModel([
                { provider: 'openai', models: ['gpt-4o', 'gpt-4o-mini'] },
                { provider: 'anthropic', models: ['claude-opus-4-1', 'claude-haiku-4-5'] },
            ]),
        ).toEqual({ provider: 'anthropic', model: 'claude-haiku-4-5' })
    })

    it('falls to a fast openai model when anthropic has no small one', () => {
        expect(
            pickFastChatModel([
                { provider: 'anthropic', models: ['claude-opus-4-1'] },
                { provider: 'openai', models: ['gpt-4o', 'gpt-4o-mini'] },
            ]),
        ).toEqual({ provider: 'openai', model: 'gpt-4o-mini' })
    })

    it('skips reasoning minis and non-chat models', () => {
        expect(
            pickFastChatModel([{ provider: 'openai', models: ['text-embedding-3-small', 'o4-mini', 'gpt-5-mini', 'whisper-1', 'gpt-4.1-mini'] }]),
        ).toEqual({ provider: 'openai', model: 'gpt-4.1-mini' })
    })

    it('then any provider’s fast chat model', () => {
        expect(
            pickFastChatModel([
                { provider: 'anthropic', models: ['claude-opus-4-1'] },
                { provider: 'google', models: ['gemini-2.5-pro', 'gemini-2.5-flash'] },
            ]),
        ).toEqual({ provider: 'google', model: 'gemini-2.5-flash' })
    })

    it('falls back to the first chat model, preferred providers first', () => {
        expect(
            pickFastChatModel([
                { provider: 'mistral', models: ['mistral-large'] },
                { provider: 'anthropic', models: ['claude-opus-4-1'] },
            ]),
        ).toEqual({ provider: 'anthropic', model: 'claude-opus-4-1' })
        expect(pickFastChatModel([{ provider: 'openai', models: ['o3'] }])).toEqual({ provider: 'openai', model: 'o3' })
    })

    it('prefers a small reasoning model over a flagship when only reasoning models are connected', () => {
        expect(
            pickFastChatModel([
                { provider: 'openai', models: ['gpt-5.2-codex', 'gpt-5.5', 'gpt-5.4-mini', 'gpt-5.2'] },
            ]),
        ).toEqual({ provider: 'openai', model: 'gpt-5.4-mini' })
        // …but a non-reasoning fast model anywhere still wins.
        expect(
            pickFastChatModel([
                { provider: 'openai', models: ['gpt-5.4-mini'] },
                { provider: 'google', models: ['gemini-2.5-flash'] },
            ]),
        ).toEqual({ provider: 'google', model: 'gemini-2.5-flash' })
    })
})

it('does not read "gemini" as a mini model', () => {
    expect(pickFastChatModel([{ provider: 'google', models: ['gemini-2.5-pro'] }, { provider: 'mistral', models: ['mistral-small'] }])).toEqual({
        provider: 'mistral',
        model: 'mistral-small',
    })
})

describe('model classes', () => {
    it('recognises chat and reasoning models', () => {
        expect(isChatModel('claude-haiku-4-5')).toBe(true)
        expect(isChatModel('text-embedding-3-large')).toBe(false)
        expect(isChatModel('tts-1')).toBe(false)
        expect(isReasoningModel('o3-mini')).toBe(true)
        expect(isReasoningModel('openai/gpt-5-mini')).toBe(true)
        expect(isReasoningModel('gpt-4o-mini')).toBe(false)
        expect(isReasoningModel('gpt-5-chat-latest')).toBe(false)
        expect(isReasoningModel('gpt-5.1-chat-latest')).toBe(false)
    })
})
