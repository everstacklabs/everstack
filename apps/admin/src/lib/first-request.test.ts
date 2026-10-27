import { describe, expect, it, vi } from 'vitest'
import {
  describeTestRequestError,
  isUsableProvider,
  keyModelFor,
  parseRetryAfter,
  pickTestModel,
  quickstartModel,
  sendTestRequest,
} from './first-request'

// The server lists every catalog provider, configured or not; unconfigured
// rows carry a catalog name but no active configuration.
const UNCONFIGURED = ['openai', 'anthropic', 'google', 'groq'].map((name) => ({
  catalog: { name },
  isActive: false,
}))

function configured(name: string, enabledModels: string[]) {
  return { catalog: { name }, isActive: true, configuration: { enabledModels } }
}

describe('isUsableProvider', () => {
  it('needs an active config with at least one enabled model', () => {
    expect(isUsableProvider({ catalog: { name: 'openai' } })).toBe(false)
    expect(
      isUsableProvider({
        catalog: { name: 'openai' },
        isActive: true,
        configuration: { enabledModels: [] },
      }),
    ).toBe(false)
    expect(isUsableProvider(configured('openai', ['gpt-4o']))).toBe(true)
  })
})

describe('pickTestModel', () => {
  it('returns null when only unconfigured catalog rows come back', () => {
    expect(pickTestModel([])).toBeNull()
    expect(pickTestModel(UNCONFIGURED)).toBeNull()
  })

  it('gives a Groq-only org a Groq model, not the unconfigured OpenAI row', () => {
    expect(
      pickTestModel([
        ...UNCONFIGURED.filter((p) => p.catalog.name !== 'groq'),
        configured('groq', ['llama-3.3-70b-versatile', 'llama-3.1-8b-instant']),
      ]),
    ).toEqual({ provider: 'groq', model: '@groq/llama-3.1-8b-instant' })
  })

  it('prefers providers in catalog order regardless of connection order', () => {
    expect(
      pickTestModel([
        configured('google', ['gemini-2.5-flash-lite']),
        configured('anthropic', ['claude-haiku-4-5', 'claude-sonnet-4-5']),
      ])?.model,
    ).toBe('@anthropic/claude-haiku-4-5')
  })

  it('uses an enabled model when the cheap pick is not enabled', () => {
    expect(pickTestModel([configured('openai', ['gpt-4o'])])?.model).toBe(
      '@openai/gpt-4o',
    )
  })

  it('falls back to an enabled model for providers without a cheap default', () => {
    expect(
      pickTestModel([
        configured('together', ['config', 'meta-llama/Llama-3-8b']),
      ])?.model,
    ).toBe('@together/meta-llama/Llama-3-8b')
  })
})

describe('quickstartModel', () => {
  it('uses the routable model when there is one', () => {
    expect(quickstartModel('@groq/llama-3.1-8b-instant', 'anthropic')).toBe(
      '@groq/llama-3.1-8b-instant',
    )
    expect(quickstartModel('gpt-5.4-mini')).toBe('gpt-5.4-mini')
  })

  it('otherwise names the model the add-key card enables for the picked provider', () => {
    expect(quickstartModel(null)).toBe('@openai/gpt-5.4-mini')
    expect(quickstartModel(null, 'anthropic')).toBe('@anthropic/claude-haiku-4-5')
    expect(quickstartModel(null, 'anthropic')).toBe(keyModelFor('anthropic'))
  })
})

describe('parseRetryAfter', () => {
  it('reads seconds and HTTP dates, and ignores anything else', () => {
    const now = Date.UTC(2026, 9, 27, 12, 0, 0)
    expect(parseRetryAfter('3', now)).toBe(3)
    expect(parseRetryAfter('1.2', now)).toBe(2)
    expect(parseRetryAfter('0', now)).toBeUndefined()
    expect(parseRetryAfter('Tue, 27 Oct 2026 12:00:05 GMT', now)).toBe(5)
    expect(parseRetryAfter('Tue, 27 Oct 2026 11:59:00 GMT', now)).toBeUndefined()
    expect(parseRetryAfter('soon', now)).toBeUndefined()
    expect(parseRetryAfter(null, now)).toBeUndefined()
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

  // Real shape: the gateway maps an upstream 401/403 to FailedPrecondition,
  // which the /v1 OpenAI layer renders as HTTP 500 (or 400 straight from
  // grpc-gateway) with this message (upstream_errors.go, errors.go).
  const PROVIDER_REJECTED = JSON.stringify({
    error: {
      message:
        'the upstream provider (openai) rejected the configured API key: openai returned 401: Incorrect API key provided: sk-test*****abcd. (type=invalid_request_error, code=invalid_api_key)',
      type: 'api_error',
      param: null,
      code: null,
    },
  })

  it.each([500, 400])(
    'recognises a provider key rejection by its message (HTTP %i)',
    (status) => {
      const err = describeTestRequestError(status, PROVIDER_REJECTED)
      expect(err.kind).toBe('provider-auth')
      expect(err.title).toBe('Your provider rejected its API key')
      expect(err.detail).toContain('Openai refused the key')
      expect(err.raw).toContain('rejected the configured API key')
    },
  )

  it('names the requested model when the gateway cannot route it', () => {
    const err = describeTestRequestError(
      404,
      JSON.stringify({
        error: {
          code: null,
          message:
            'model not found: gpt-4o (no provider found for model (model may not be activated or configured))',
        },
      }),
      { requestedModel: '@openai/gpt-4o' },
    )
    expect(err.kind).toBe('model-unavailable')
    expect(err.title).toBe('gpt-4o is not available here')
    expect(err.detail).toContain('No connected provider serves gpt-4o')
    expect(err.raw).toContain('model not found')
  })

  it('maps 402 to a plan or spend limit and 429 to a rate limit with Retry-After', () => {
    const plan = describeTestRequestError(
      402,
      JSON.stringify({
        error: { message: 'spend limit', type: 'insufficient_quota', code: 'spend_limit_exceeded' },
      }),
    )
    expect(plan.kind).toBe('plan-limit')
    expect(plan.code).toBe('spend_limit_exceeded')
    expect(plan.title).toBe('Your spend limit is reached')

    const rate = describeTestRequestError(429, '{"error":{"message":"slow down"}}', {
      retryAfter: '4',
    })
    expect(rate.kind).toBe('rate-limited')
    expect(rate.retryAfterSeconds).toBe(4)
    expect(rate.detail).toContain('Try again in 4 seconds')
  })

  it('gives each 402 reason its own next step and never shows the reason', () => {
    const quota = (code: string) =>
      describeTestRequestError(
        402,
        JSON.stringify({
          error: { message: 'x', type: 'insufficient_quota', code },
        }),
      )
    const spend = quota('spend_limit_exceeded')
    expect(spend.kind).toBe('plan-limit')
    expect(spend.title).toBe('Your spend limit is reached')
    expect(spend.detail).toContain('00:00 UTC')
    expect(quota('insufficient_credit').title).toBe('Out of credit')
    expect(quota('wallet_frozen').title).toBe('Billing needs attention')
    // The older envelope carries the reason in error.type.
    expect(
      describeTestRequestError(
        402,
        '{"error":{"type":"spend_limit_exceeded","message":"Spend limit exceeded","code":402}}',
      ).title,
    ).toBe('Your spend limit is reached')
    for (const code of [
      'spend_limit_exceeded',
      'insufficient_credit',
      'wallet_frozen',
      'model_not_in_free_allowlist',
      'something_new',
    ]) {
      const { title, detail } = quota(code)
      expect(`${title} ${detail}`).not.toContain(code)
      expect(`${title} ${detail}`).not.toContain('_')
    }
  })

  it('treats a 401 without a provider message as our key being rejected', () => {
    const ours = describeTestRequestError(
      401,
      JSON.stringify({
        error: { message: 'invalid api key', type: 'authentication_error' },
      }),
    )
    expect(ours.kind).toBe('key-rejected')
  })

  it('does not blame the key for a 403 permission refusal', () => {
    const err = describeTestRequestError(
      403,
      JSON.stringify({ error: { message: 'feature not available on plan' } }),
    )
    expect(err.kind).toBe('failed')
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
