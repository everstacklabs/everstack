// Pure helpers behind the onboarding "Send test request" runner: pick a cheap
// model for whichever provider is configured, and turn the gateway's reply into
// something a first-time user can act on. Kept free of React so the request
// and error mapping can be unit tested without rendering the launch center.

// Smallest generally available chat model per catalog provider. A test request
// only has to prove the route works, so it should cost next to nothing.
const CHEAP_TEST_MODELS: Record<string, string> = {
  openai: 'gpt-4.1-mini',
  anthropic: 'claude-haiku-4-5',
  google: 'gemini-2.5-flash-lite',
  groq: 'llama-3.1-8b-instant',
  mistral: 'mistral-small-latest',
  deepseek: 'deepseek-chat',
}

// The slice of a provider row (ProviderStatus) the picker reads.
export interface TestModelProvider {
  catalog?: { name?: string }
  isActive?: boolean
  configuration?: { enabledModels?: string[] }
}

// "config" is a placeholder entry the provider sheet also filters out.
function enabledModels(p: TestModelProvider): string[] {
  return (p.configuration?.enabledModels ?? []).filter(
    (m) => m.trim().toLowerCase() !== 'config',
  )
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

function modelFor(p: TestModelProvider): TestModel | null {
  const provider = p.catalog?.name
  if (!provider || !isUsableProvider(p)) return null
  const enabled = enabledModels(p)
  // The gateway only routes enabled models, so the cheap pick is used only
  // when it is enabled for this provider.
  const cheap = CHEAP_TEST_MODELS[provider]
  const name = cheap && enabled.includes(cheap) ? cheap : enabled[0]
  return { provider, model: `@${provider}/${name}` }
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

export type TestRequestErrorKind =
  | 'no-provider'
  | 'key-rejected'
  | 'provider-auth'
  | 'model-unavailable'
  | 'rate-limited'
  | 'unreachable'
  | 'failed'

export type TestRequestResult =
  | { ok: true; reply: string; model: string; latencyMs: number }
  | {
      ok: false
      kind: TestRequestErrorKind
      title: string
      detail: string
      status?: number
    }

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

/**
 * Maps a failed gateway response to a plain-language title plus the
 * gateway's own message, so the UI can offer the matching next step.
 */
export function describeTestRequestError(
  status: number,
  raw: string,
): Extract<TestRequestResult, { ok: false }> {
  const message = gatewayErrorMessage(raw).slice(0, 300)
  const lower = message.toLowerCase()
  const detail = message || `The gateway answered with status ${status}.`

  if (status === 412 || lower.includes('no providers configured')) {
    return {
      ok: false,
      kind: 'no-provider',
      title: 'No model provider configured',
      detail: 'Add a provider key so the gateway has a model to route to.',
      status,
    }
  }
  // The gateway reports a provider rejecting its configured key as
  // FailedPrecondition, which the /v1 OpenAI layer renders as HTTP 500 (or
  // 400), so this is matched on the message whatever the status.
  if (
    lower.includes('rejected the configured api key') ||
    (lower.includes('upstream provider') && lower.includes('api key'))
  ) {
    return {
      ok: false,
      kind: 'provider-auth',
      title: 'Your provider rejected its API key',
      detail,
      status,
    }
  }
  // 401 means the gateway did not accept our API key (unknown, revoked or
  // deleted). A 403 is a permission or plan refusal, not a bad key.
  if (status === 401) {
    return {
      ok: false,
      kind: 'key-rejected',
      title: 'This API key was not accepted',
      detail,
      status,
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
    return {
      ok: false,
      kind: 'model-unavailable',
      title: 'That model is not available',
      detail,
      status,
    }
  }
  if (status === 429) {
    return {
      ok: false,
      kind: 'rate-limited',
      detail,
      status,
    }
  }
  return {
    ok: false,
    kind: 'failed',
    title:
      status >= 500
        ? 'The provider did not complete the request'
        : 'The request was rejected',
    detail,
    status,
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
  if (!res.ok) return describeTestRequestError(res.status, raw)

  let reply = raw
  let model = requestedModel ?? ''
  try {
    const json = JSON.parse(raw)
    reply = replyText(json)
    if (typeof json?.model === 'string' && json.model) model = json.model
  } catch {
    // Keep the raw text as the reply.
  }
  return { ok: true, reply: reply.slice(0, 600), model, latencyMs }
}
