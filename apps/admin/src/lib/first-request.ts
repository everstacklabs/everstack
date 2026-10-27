import { parseTrialHeader, trialRefusalFromCode } from '@/lib/model-trial'

// Pure helpers behind the onboarding "Send test request" runner: pick a cheap
// model for whichever provider is configured, and turn the gateway's reply into
// something a first-time user can act on. Kept free of React so the request
// and error mapping can be unit tested without rendering the launch center.

// Cheap, fast chat models per catalog provider, best first. A test request
// only has to prove the route works, so it should cost next to nothing. The
// first one the provider has enabled wins; otherwise the first enabled model.
const CHEAP_TEST_MODELS: Record<string, readonly string[]> = {
  openai: ['gpt-5.4-mini', 'gpt-5-mini', 'gpt-4.1-mini'],
  anthropic: ['claude-haiku-4-5', 'claude-haiku-4-5-20251001', 'claude-haiku-4.5'],
  google: ['gemini-2.5-flash-lite'],
  groq: ['llama-3.1-8b-instant'],
  mistral: ['mistral-small-latest'],
  deepseek: ['deepseek-chat'],
}

// The slice of a provider row (ProviderStatus) the picker reads.
export interface TestModelProvider {
  catalog?: { name?: string }
  isActive?: boolean
  configuration?: { enabledModels?: string[] }
}

// The slice of the gateway's ListModels reply (ProviderModels) the picker reads.
export interface ServableModels {
  provider: string
  models: string[]
}

// "config" is a placeholder entry the provider sheet also filters out.
function cleanModels(models: readonly string[] | undefined): string[] {
  return (models ?? []).filter((m) => m.trim().toLowerCase() !== 'config')
}

function enabledModels(p: TestModelProvider): string[] {
  return cleanModels(p.configuration?.enabledModels)
}

/**
 * ListConfiguredProviders returns every catalog provider, configured or not,
 * so a row only counts when it is active and has an enabled model. The
 * gateway skips configs with no enabled models, so those cannot route either.
 */
export function isUsableProvider(p: TestModelProvider): boolean {
  return p.isActive === true && enabledModels(p).length > 0
}

export interface TestModel {
  provider: string
  // Gateway model reference, e.g. "@openai/gpt-4.1-mini".
  model: string
}

// The model a freshly connected provider is enabled with, so a key added
// from the playground can route a request straight away.
export function cheapModelFor(provider: string): string | null {
  return CHEAP_TEST_MODELS[provider]?.[0] ?? null
}

function cheapest(provider: string, enabled: readonly string[]): string | null {
  if (enabled.length === 0) return null
  const preferred = CHEAP_TEST_MODELS[provider] ?? []
  return preferred.find((m) => enabled.includes(m)) ?? enabled[0]
}

function modelFor(p: TestModelProvider): TestModel | null {
  const provider = p.catalog?.name
  if (!provider || !isUsableProvider(p)) return null
  // The gateway only routes enabled models, so the cheap pick is used only
  // when it is enabled for this provider.
  const name = cheapest(provider, enabledModels(p))
  return name ? { provider, model: `@${provider}/${name}` } : null
}

/**
 * Picks the model the test request (and the gateway quickstart snippet) uses.
 * Only usable providers count (see isUsableProvider). Providers with a known
 * cheap model win, in catalog preference order, so the choice is stable no
 * matter which order the providers were connected in.
 */
export function pickTestModel(
  providers: readonly TestModelProvider[],
): TestModel | null {
  for (const name of Object.keys(CHEAP_TEST_MODELS)) {
    const match = providers.find((p) => p.catalog?.name === name)
    const picked = match ? modelFor(match) : null
    if (picked) return picked
  }
  for (const p of providers) {
    const picked = modelFor(p)
    if (picked) return picked
  }
  return null
}

/**
 * Same choice, read from what the gateway says it can serve (ListModels, the
 * data behind /v1/models). Covers instances whose providers come from YAML
 * config rather than the console, where ListConfiguredProviders is empty.
 */
export function pickServableModel(
  servable: readonly ServableModels[],
): TestModel | null {
  const rows = servable
    .map((s) => ({ provider: s.provider.toLowerCase(), models: cleanModels(s.models) }))
    .filter((s) => s.provider && s.models.length > 0)
  const ordered = [
    ...Object.keys(CHEAP_TEST_MODELS)
      .map((name) => rows.find((r) => r.provider === name))
      .filter((r): r is NonNullable<typeof r> => r !== undefined),
    ...rows,
  ]
  for (const row of ordered) {
    const name = cheapest(row.provider, row.models)
    if (name) return { provider: row.provider, model: `@${row.provider}/${name}` }
  }
  return null
}

export type TestRequestErrorKind =
  | 'no-provider'
  | 'key-rejected'
  | 'provider-auth'
  | 'model-unavailable'
  | 'plan-limit'
  | 'rate-limited'
  // A free-request refusal (error.code "model_trial_*"): the fix is an own key.
  | 'trial'
  | 'unreachable'
  | 'failed'

export interface TestRequestFailure {
  ok: false
  kind: TestRequestErrorKind
  // Plain-language headline and next step; never the gateway's raw body.
  title: string
  detail: string
  status?: number
  // The gateway's own error code when it sent one (e.g. "spend_limit_exceeded").
  code?: string
  // Seconds to wait, from a 429's Retry-After header.
  retryAfterSeconds?: number
  // The gateway's reply, for an optional details disclosure.
  raw?: string
  // Free requests left, when the gateway said so (x-evs-model-trial).
  trialRemaining?: number
}

export type TestRequestResult =
  | {
      ok: true
      reply: string
      model: string
      latencyMs: number
      trialRemaining?: number
    }
  | TestRequestFailure

// Pulls the human message out of the gateway's OpenAI-style envelope
// ({"error":{"message"}}), the native {"message"} shape, or plain text.
export function gatewayErrorMessage(raw: string): string {
  const text = raw.trim()
  if (!text) return ''
  try {
    const json = JSON.parse(text)
    const message =
      (typeof json?.error === 'string' ? json.error : json?.error?.message) ??
      json?.message
    if (typeof message === 'string' && message.trim()) return message.trim()
  } catch {
    // Not JSON: fall through to the raw text.
  }
  return text
}

// The gateway's machine-readable error code, if the body carries one.
export function gatewayErrorCode(raw: string): string | undefined {
  try {
    const code = JSON.parse(raw)?.error?.code
    return typeof code === 'string' && code ? code : undefined
  } catch {
    return undefined
  }
}

// Pretty-prints a JSON body for the details disclosure; leaves text alone.
function prettyRaw(raw: string): string | undefined {
  const text = raw.trim()
  if (!text) return undefined
  try {
    return JSON.stringify(JSON.parse(text), null, 2).slice(0, 2000)
  } catch {
    return text.slice(0, 2000)
  }
}

function parseRetryAfter(value: string | null | undefined): number | undefined {
  if (!value) return undefined
  const seconds = Number(value)
  return Number.isFinite(seconds) && seconds > 0 ? Math.ceil(seconds) : undefined
}

// Model name without the "@provider/" routing prefix, for copy.
export function bareModel(model: string | undefined): string | undefined {
  return model?.replace(/^@[^/]+\//, '') || undefined
}

function titleCase(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1)
}

export interface DescribeErrorContext {
  // The model the request asked for, named in the copy when it cannot route.
  requestedModel?: string
  retryAfter?: string | null
}

// Appends "Try again in N seconds." when a Retry-After header was sent.
function withRetry(detail: string, seconds: number | undefined): string {
  return seconds
    ? `${detail} Try again in ${seconds} second${seconds === 1 ? '' : 's'}.`
    : detail
}

/**
 * Maps a failed gateway response to a plain-language title and next step.
 * The gateway's own message never becomes the headline; it is kept in `raw`
 * for a details disclosure.
 */
export function describeTestRequestError(
  status: number,
  raw: string,
  context: DescribeErrorContext = {},
): TestRequestFailure {
  const message = gatewayErrorMessage(raw).slice(0, 300)
  const lower = message.toLowerCase()
  const code = gatewayErrorCode(raw)
  const base = { ok: false as const, status, code, raw: prettyRaw(raw) }

  if (status === 412 || lower.includes('no providers configured')) {
    return {
      ...base,
      kind: 'no-provider',
      title: 'No model provider configured',
      detail: 'Add a provider key so the gateway has a model to route to.',
    }
  }
  // The gateway reports a provider rejecting its configured key as
  // FailedPrecondition, which the /v1 OpenAI layer renders as HTTP 500 (or
  // 400), so this is matched on the message whatever the status.
  if (
    lower.includes('rejected the configured api key') ||
    (lower.includes('upstream provider') && lower.includes('api key'))
  ) {
    const provider = /upstream provider \(([a-z0-9_-]+)\)/i.exec(message)?.[1]
    return {
      ...base,
      kind: 'provider-auth',
      title: 'Your provider rejected its API key',
      detail: `${provider ? titleCase(provider) : 'The provider'} refused the key configured on this instance. Check the key under Providers, then try again.`,
    }
  }
  // 401 means the gateway did not accept our API key (unknown, revoked or
  // deleted). A 403 is a permission or plan refusal, not a bad key.
  if (status === 401) {
    return {
      ...base,
      kind: 'key-rejected',
      title: 'This API key was not accepted',
      detail:
        'The gateway did not recognise the key used for this request. Create a new onboarding key and send again.',
    }
  }
  if (
    status === 404 ||
    (lower.includes('model') &&
      (lower.includes('not found') ||
        lower.includes('not enabled') ||
        lower.includes('does not exist') ||
        lower.includes('unknown')))
  ) {
    const model = bareModel(context.requestedModel)
    return {
      ...base,
      kind: 'model-unavailable',
      title: model ? `${model} is not available here` : 'Model not available',
      detail: `No connected provider serves ${model ?? 'this model'}. Enable it under the provider that hosts it, or connect that provider, then send again.`,
    }
  }
  // Free-request refusals carry their own code and copy; the card that
  // renders them picks the design copy by reason, so the message is kept
  // only as a fallback.
  const refusal = trialRefusalFromCode(code)
  if (refusal === 'rate_limited') {
    const retryAfterSeconds = parseRetryAfter(context.retryAfter)
    return {
      ...base,
      kind: 'rate-limited',
      title: 'Free requests are limited to one every few seconds',
      detail: withRetry('Give it a moment.', retryAfterSeconds),
      retryAfterSeconds,
    }
  }
  if (refusal) {
    return {
      ...base,
      kind: 'trial',
      title: 'Add your own key to keep going',
      detail: message,
    }
  }
  if (status === 402) {
    return {
      ...base,
      title: 'Spend or plan limit reached',
    }
  }
  if (status === 429) {
    const retryAfterSeconds = parseRetryAfter(context.retryAfter)
    return {
      ...base,
      kind: 'rate-limited',
      title: 'Rate limit reached',
      detail: retryAfterSeconds
        ? withRetry('Too many requests in a short time.', retryAfterSeconds)
        : 'Too many requests in a short time. Wait a moment, then try again.',
      retryAfterSeconds,
    }
  }
  if (status >= 500) {
    return {
      ...base,
      kind: 'failed',
      title: 'The provider did not complete the request',
      detail:
        'The upstream provider returned an error. Try again in a moment; if it keeps failing, check the provider under Providers.',
    }
  }
  return {
    ...base,
    kind: 'failed',
    title: 'The request was rejected',
    detail: `The gateway answered with status ${status}. Open the details below for its reply.`,
  }
}

// Reads the reply text out of an OpenAI chat completion or an agent invoke.
function replyText(json: any): string {
  const content = json?.choices?.[0]?.message?.content
  if (typeof content === 'string') return content
  if (Array.isArray(content)) {
    return content
      .map((part: any) => (typeof part?.text === 'string' ? part.text : ''))
      .join('')
  }
  return String(json?.outputText ?? json?.message ?? JSON.stringify(json))
}

export interface TestRequestInput {
  url: string
  apiKey: string
  body: Record<string, unknown>
  // The model the request asked for, shown when the reply does not echo one.
  requestedModel?: string
  fetchImpl?: typeof fetch
  now?: () => number
}

/**
 * Sends one request through this instance's gateway and reports the reply,
 * the model that answered, and the round-trip latency. The key is only used
 * for the Authorization header of this call; it is never logged or stored.
 */
export async function sendTestRequest({
  url,
  apiKey,
  body,
  requestedModel,
  fetchImpl = fetch,
  now = () => performance.now(),
}: TestRequestInput): Promise<TestRequestResult> {
  const started = now()
  let res: Response
  try {
    res = await fetchImpl(url, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${apiKey}`,
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(body),
    })
  } catch {
    return {
      ok: false,
      kind: 'unreachable',
      title: 'Could not reach the gateway',
      detail: 'Check your network connection and try again.',
    }
  }
  const raw = await res.text()
  const latencyMs = Math.round(now() - started)
  const remaining = parseTrialHeader(res.headers.get('x-evs-model-trial'))
  const trialRemaining = remaining === null ? undefined : remaining
  if (!res.ok) {
    return {
      ...describeTestRequestError(res.status, raw, {
        requestedModel,
        retryAfter: res.headers.get('retry-after'),
      }),
      trialRemaining,
    }
  }

  let reply = raw
  let model = requestedModel ?? ''
  try {
    const json = JSON.parse(raw)
    reply = replyText(json)
    if (typeof json?.model === 'string' && json.model) model = json.model
  } catch {
    // Keep the raw text as the reply.
  }
  return { ok: true, reply: reply.slice(0, 600), model, latencyMs, trialRemaining }
}
