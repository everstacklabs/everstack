import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { Badge, Button } from '@everstack/ui/components'
import { ApiKeyType } from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { useCreateApiKey, useDeleteApiKey } from '@/hooks/vault/use-api-keys'
import {
  sendTestRequest,
  type TestRequestErrorKind,
} from '@/lib/first-request'
import type { OnboardingPath } from '@/stores/onboarding-store'
import { BRAND_SANS, gatewayBase } from './shared'

type ChatTurn =
  | { role: 'user'; content: string }
  | { role: 'assistant'; content: string; model: string; latencyMs: number }
  | {
      role: 'error'
      title: string
      detail: string
      kind: TestRequestErrorKind
    }

const PROVIDERS_HREF = '/vault/llm-providers'

// An API key minted during onboarding: the id to revoke it by, and the secret,
// which is shown once and only ever held in memory.
export interface TestKey {
  id: string
  secret: string
}

// Errors a provider-page visit fixes, versus a fresh API key.
const PROVIDER_FIXES: readonly TestRequestErrorKind[] = [
  'no-provider',
  'provider-auth',
  'model-unavailable',
]

// InlineFirstRequest lets the user send a real request to their new agent (or
// the gateway) straight from the console and see the reply, the model that
// answered, and the latency, instead of copying a snippet elsewhere. It
// creates an "Onboarding key" on first send (unless the API key step already
// made one), then reuses it. The secret lives only in component state; it is
// never logged or persisted. A key the gateway rejects is revoked before a
// replacement is created, so retries do not pile up unused keys.
// The gateway path sends the running transcript so it feels like a
// conversation; the agent invoke path sends the latest message.
export function InlineFirstRequest({
  activePath,
  firstAgentId,
  hasProvider,
  model,
  testKey,
  onKey,
}: {
  activePath: OnboardingPath
  firstAgentId: string | null
  hasProvider: boolean
  // Gateway model reference for the gateway path, e.g. "@openai/gpt-4.1-mini".
  model: string
  testKey: TestKey | null
  onKey: (key: TestKey | null) => void
}) {
  const navigate = useNavigate()
  const createApiKey = useCreateApiKey()
  const deleteApiKey = useDeleteApiKey()
  const [turns, setTurns] = useState<ChatTurn[]>([])
  const [draft, setDraft] = useState('Say hello from Everstack')
  const [sending, setSending] = useState(false)

  const openProviders = () => navigate({ to: PROVIDERS_HREF })

  // Nothing to route to yet: say so up front instead of sending a request
  // that can only fail.
  if (!hasProvider) {
    return (
      <div
        role="status"
        className="flex items-start gap-3 rounded border border-warning-border bg-warning-surface px-3 py-2.5"
      >
        <Iconify.Icon
          icon="lucide:plug-zap"
          className="mt-0.5 size-4 shrink-0 text-warning"
        />
        <div className="min-w-0 flex-1 space-y-2">
          <div>
            <p className="text-xs font-medium text-brand-main-50">
              No model provider configured
            </p>
            <p className="mt-0.5 text-xs leading-5 text-brand-main-200">
              Add an OpenAI, Anthropic, or other provider key, then send a test
              request from here.
            </p>
          </div>
          <Button size="sm" onClick={openProviders} className="gap-2">
            <Iconify.Icon icon="hugeicons:ai-lock" className="size-4" />
            Add a provider
          </Button>
        </div>
      </div>
    )
  }

  const send = async () => {
    const text = draft.trim()
    if (!text || sending) return
    setSending(true)
    const history = turns.flatMap((t) =>
      t.role === 'error' ? [] : [{ role: t.role, content: t.content }],
    )
    setTurns((prev) => [...prev, { role: 'user', content: text }])
    setDraft('')
    try {
      let key = testKey
      if (!key) {
        const res = await createApiKey.mutateAsync({
          name: 'Onboarding key',
          type: ApiKeyType.USER,
        })
        key =
          res.apiKey?.id && res.apiKey.hash
            ? { id: res.apiKey.id, secret: res.apiKey.hash }
            : null
        if (key) onKey(key)
      }
      if (!key) throw new Error('Could not create an API key for the test')

      const base = gatewayBase()
      const isGateway = activePath === 'gateway'
      const result = await sendTestRequest({
        url: isGateway
          ? `${base}/v1/chat/completions`
          : `${base}/v1/deploy/${firstAgentId ?? ''}/invoke`,
        apiKey: key.secret,
        body: isGateway
          ? {
              model,
              messages: [...history, { role: 'user', content: text }],
            }
          : { message: text },
        requestedModel: isGateway ? model : undefined,
      })
      setTurns((prev) => [
        ...prev,
        result.ok
          ? {
              role: 'assistant',
              content: result.reply,
              model: result.model,
              latencyMs: result.latencyMs,
            }
          : {
              role: 'error',
              title: result.title,
              detail: result.detail,
              kind: result.kind,
            },
      ])
    } catch (err) {
      setTurns((prev) => [
        ...prev,
        {
          role: 'error',
          title: 'Could not send the test request',
          detail: err instanceof Error ? err.message : 'Request failed',
          kind: 'failed',
        },
      ])
    } finally {
      setSending(false)
    }
  }

  // Revoke the rejected key first, then clear it so the next send creates a
  // fresh one. If revoking fails the key is kept, so no second key is minted.
  const resetKey = async () => {
    if (!testKey) return
    try {
      await deleteApiKey.mutateAsync(testKey.id)
      onKey(null)
    } catch {
      setTurns((prev) => [
        ...prev,
        {
          role: 'error',
          title: 'Could not remove the rejected key',
          detail: 'Delete it from API keys, then try again.',
          kind: 'failed',
        },
      ])
    }
  }

  return (
    <div className="space-y-2.5 border-t border-brand-main-800 pt-3">
      {turns.length > 0 && (
        <div className="max-h-56 space-y-2 overflow-auto pr-1 scrollbar-macos">
          {turns.map((turn, i) => (
            <ChatBubble
              key={i}
              turn={turn}
              onOpenProviders={openProviders}
              onResetKey={() => void resetKey()}
            />
          ))}
          {sending && (
            <div className="flex items-center gap-1.5 text-xs text-brand-main-300">
              <Iconify.Icon
                icon="lucide:loader-2"
                className="size-3.5 animate-spin"
              />
              waiting for reply
            </div>
          )}
        </div>
      )}
      <div className="flex items-end gap-2">
        <textarea
          aria-label="Test message"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              void send()
            }
          }}
          rows={1}
          placeholder={
            activePath === 'gateway'
              ? 'Send a message to the gateway'
              : 'Send your agent a message'
          }
          className="min-h-9 flex-1 resize-none rounded border border-brand-main-700 bg-brand-main-900 px-3 py-2 text-xs text-brand-main-50 placeholder:text-brand-main-400 focus:border-brand-secondary-500/60 focus:outline-none"
          style={{ fontFamily: BRAND_SANS }}
        />
        <Button
          onClick={() => void send()}
          disabled={sending || !draft.trim()}
          className="gap-2"
        >
          {sending ? (
            <Iconify.Icon
              icon="lucide:loader-2"
              className="size-4 animate-spin"
            />
          ) : (
            <Iconify.Icon icon="lucide:send" className="size-4" />
          )}
          {turns.length === 0 ? 'Send test request' : 'Send'}
        </Button>
      </div>
      <p className="text-xs text-brand-main-300">
        {testKey
          ? 'Sends a real request with your onboarding API key.'
          : 'Creates an API key named Onboarding key and sends a real request from here.'}
      </p>
    </div>
  )
}

function ChatBubble({
  turn,
  onOpenProviders,
  onResetKey,
}: {
  turn: ChatTurn
  onOpenProviders: () => void
  onResetKey: () => void
}) {
  if (turn.role === 'user') {
    return (
      <div className="ml-auto max-w-[85%] rounded border border-brand-secondary-500/30 bg-brand-secondary-500/10 px-3 py-1.5 text-xs leading-5 text-brand-secondary-100">
        {turn.content}
      </div>
    )
  }
  if (turn.role === 'error') {
    return (
      <div
        role="alert"
        className="max-w-[85%] space-y-2 rounded border border-danger-border bg-danger-surface px-3 py-2 text-xs leading-5 text-danger"
      >
        <div>
          <p className="flex items-center gap-1.5 font-medium">
            <Iconify.Icon
              icon="lucide:triangle-alert"
              className="size-3.5 shrink-0"
            />
            {turn.title}
          </p>
          <p className="mt-0.5 break-words text-brand-main-200">
            {turn.detail}
          </p>
        </div>
        {PROVIDER_FIXES.includes(turn.kind) ? (
          <Button size="xs" variant="outline" onClick={onOpenProviders}>
            Open providers
          </Button>
        ) : turn.kind === 'key-rejected' ? (
          <Button size="xs" variant="outline" onClick={onResetKey}>
            Use a new key
          </Button>
        ) : null}
      </div>
    )
  }
  return (
    <div className="max-w-[85%] space-y-1.5 rounded border border-brand-main-700 bg-brand-main-900 px-3 py-1.5 text-xs leading-5 text-brand-main-100">
      <p className="whitespace-pre-wrap break-words">{turn.content}</p>
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge variant="success">
          <Iconify.Icon icon="lucide:check" className="size-3" />
          Works
        </Badge>
        {turn.model && <Badge variant="secondary">{turn.model}</Badge>}
        <Badge variant="secondary">{turn.latencyMs} ms</Badge>
      </div>
    </div>
  )
}
