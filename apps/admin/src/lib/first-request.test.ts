import { describe, expect, it, vi } from 'vitest'
import {
  describeTestRequestError,
  pickTestModel,
  sendTestRequest,
} from './first-request'

describe('pickTestModel', () => {
  it('returns null when no provider is configured', () => {
    expect(pickTestModel([])).toBeNull()
  })

  it('picks the cheap model for the configured provider', () => {
    expect(pickTestModel([{ catalog: { name: 'groq' } }])).toEqual({
      provider: 'groq',
      model: '@groq/llama-3.1-8b-instant',
    })
  })

  it('prefers providers in catalog order regardless of connection order', () => {
    expect(
      pickTestModel([
        { catalog: { name: 'google' } },
        { catalog: { name: 'anthropic' } },
      ])?.model,
    ).toBe('@anthropic/claude-haiku-4-5')
  })

  it('respects an enabled-model allowlist that excludes the cheap pick', () => {
    expect(
      pickTestModel([
        {
          catalog: { name: 'openai' },
          configuration: { enabledModels: ['gpt-4o'] },
        },
      ])?.model,
    ).toBe('@openai/gpt-4o')
  })

  it('falls back to an enabled model for providers without a cheap default', () => {
    expect(
      pickTestModel([
        {
          catalog: { name: 'together' },
          configuration: { enabledModels: ['config', 'meta-llama/Llama-3-8b'] },
        },
      ])?.model,
    ).toBe('@together/meta-llama/Llama-3-8b')
  })
})

describe('describeTestRequestError', () => {
  it('maps a missing provider to an actionable title', () => {
    const err = describeTestRequestError(
      412,
      'no providers configured for this tenant',
    )
    expect(err.kind).toBe('no-provider')
    expect(err.title).toBe('No model provider configured')
  })

  it('separates a provider auth failure from a rejected Everstack key', () => {
    const provider = describeTestRequestError(
      401,
      JSON.stringify({
        error: { message: 'openai: Incorrect API key provided', type: 'x' },
      }),
    )
    expect(provider.kind).toBe('provider-auth')
    expect(provider.detail).toBe('openai: Incorrect API key provided')

    const ours = describeTestRequestError(
      401,
      JSON.stringify({ error: { message: 'invalid api key' } }),
    )
    expect(ours.kind).toBe('key-rejected')
  })
})

describe('sendTestRequest', () => {
  it('returns the reply, answering model and latency', async () => {
    const fetchImpl = vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            model: 'gpt-4.1-mini-2025-04-14',
            choices: [{ message: { content: 'Hello from Everstack' } }],
          }),
          { status: 200 },
        ),
    )
    const times = [100, 342]
    const result = await sendTestRequest({
      url: 'https://acme.example/v1/chat/completions',
      apiKey: 'sk-test',
      body: { model: '@openai/gpt-4.1-mini', messages: [] },
      requestedModel: '@openai/gpt-4.1-mini',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      now: () => times.shift() ?? 0,
    })
    expect(result).toEqual({
      ok: true,
      reply: 'Hello from Everstack',
      model: 'gpt-4.1-mini-2025-04-14',
      latencyMs: 242,
    })
    const init = (fetchImpl.mock.calls[0] as unknown[])[1] as RequestInit
    expect((init.headers as Record<string, string>).Authorization).toBe(
      'Bearer sk-test',
    )
  })

  it('reports an unreachable gateway in plain words', async () => {
    const result = await sendTestRequest({
      url: 'https://acme.example/v1/chat/completions',
      apiKey: 'sk-test',
      body: {},
      fetchImpl: (async () => {
        throw new TypeError('Failed to fetch')
      }) as unknown as typeof fetch,
    })
    expect(result).toMatchObject({ ok: false, kind: 'unreachable' })
  })
})
