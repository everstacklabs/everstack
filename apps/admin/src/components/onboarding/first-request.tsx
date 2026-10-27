import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { Badge, Button, Textarea } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { ApiKeyType } from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { useCreateApiKey, useDeleteApiKey } from '@/hooks/vault/use-api-keys'
import {
  bareModel,
  sendTestRequest,
  type TestRequestFailure,
} from '@/lib/first-request'
import {
  addKeyCopy,
  isRunningLow,
  ownKeyChip,
  runningLowLine,
  trialRefusalFromCode,
  trialStatusLine,
  type ModelTrial,
  type TrialUpdate,
} from '@/lib/model-trial'
import type { OnboardingPath } from '@/stores/onboarding-store'
import { AddKeyCard, type AddedKey } from './add-key-card'
import { gatewayBase } from './shared'
import { TEST_PROMPT } from './snippets'

type ChatTurn =
  | { role: 'user'; content: string }
  | { role: 'assistant'; content: string; model: string; latencyMs: number }
  // A refused free request renders the add-your-key card in place of the
  // reply; `resolved` is set once a key was added from it.
  | { role: 'error'; failure: TestRequestFailure; resolved?: AddedKey }

const PROVIDERS_HREF = '/vault/llm-providers'

// An API key minted during onboarding: the id to revoke it by, and the secret,
// which is shown once and only ever held in memory.
export interface TestKey {
  id: string
  secret: string
}

// Errors a provider-page visit fixes, versus a fresh API key.
const PROVIDER_FIXES: readonly TestRequestFailure['kind'][] = [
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
//
// Free requests (model trial): when `usingTrial` is set, `model` is the trial
// model and the line under the composer shows what is left. A refusal from
// the gateway ("model_trial_*") renders the add-your-key card in place of the
// reply; saving a key there resends the refused message on the new provider.
// With `trial` null the component behaves as if the feature did not exist.
export function InlineFirstRequest({
  activePath,
  firstAgentId,
  model,
  testKey,
  onKey,
  trial = null,
  usingTrial = false,
  onTrialUpdate,
}: {
  activePath: OnboardingPath
  firstAgentId: string | null
  // Gateway model reference the instance can serve, e.g.
  // "@anthropic/claude-haiku-4-5", or the bare trial model while free
  // requests are in use. Null when nothing is routable yet, in which case no
  // request is sent.
  model: string | null
  testKey: TestKey | null
  onKey: (key: TestKey | null) => void
  trial?: ModelTrial | null
  usingTrial?: boolean
  // What the last send learned about the free requests (count, refusal, or
  // "re-read"), so the caller keeps the trial state in step with the UI.
  onTrialUpdate?: (update: TrialUpdate) => void
}) {
  const navigate = useNavigate()
  const createApiKey = useCreateApiKey()
  const deleteApiKey = useDeleteApiKey()
  const [turns, setTurns] = useState<ChatTurn[]>([])
  const [draft, setDraft] = useState(TEST_PROMPT)
  const [sending, setSending] = useState(false)
  // A provider added from the inline card, until the providers query
  // catches up and `model` carries it.
  const [addedModel, setAddedModel] = useState<string | null>(null)
  const [lastSent, setLastSent] = useState<string | null>(null)

  const openProviders = () => navigate({ to: PROVIDERS_HREF })
  const activeModel = model ?? addedModel

  // Nothing to route to yet: say so up front instead of sending a request
  // that can only fail. With free requests that are used up, expired or
  // paused, the fix is a key of your own, so the card goes straight here.
  // Once there is a transcript (the last free request was just refused in
  // it), the conversation stays on screen with its inline card instead.
  if (activeModel === null && turns.length === 0) {
    return <NoModelNotice onConnect={openProviders} />
  }

  const send = () => {
    const text = draft.trim()
    if (!text || sending || activeModel === null) return
    setDraft('')
    return sendMessage(text, { model: activeModel, echoUser: true })
  }

  const sendMessage = async (
    text: string,
    opts: { model: string; echoUser: boolean },
  ) => {
    if (sending) return
    setSending(true)
    setLastSent(text)
    const history = turns.flatMap((t) =>
      t.role === 'error' ? [] : [{ role: t.role, content: t.content }],
    )
    if (opts.echoUser) {
      setTurns((prev) => [...prev, { role: 'user', content: text }])
    } else if (history.at(-1)?.role === 'user') {
      // A resend: the refused message is already the last turn.
      history.pop()
    }
    const model = opts.model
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
              messages: onTrial
                ? [{ role: 'user', content: text }]
                : [...history, { role: 'user', content: text }],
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
          : { role: 'error', failure: result },
      ])
      // Keep the free-request state honest: a refusal moves it at once (so
      // the status line agrees with the card), the header gives the exact
      // count, and without either the caller re-reads it.
      if (!result.ok && result.kind === 'trial') {
        onTrialUpdate?.({
          kind: 'refused',
          reason: trialRefusalFromCode(result.code) ?? 'not_eligible',
        })
      } else if (result.trialRemaining !== undefined) {
        onTrialUpdate?.({ kind: 'remaining', remaining: result.trialRemaining })
      } else if (usingTrial) {
        onTrialUpdate?.({ kind: 'reread' })
      }
    } catch (err) {
      setTurns((prev) => [
        ...prev,
        {
          role: 'error',
          failure: {
            ok: false,
            kind: 'failed',
            title: 'Could not send the test request',
            detail:
              err instanceof Error ? err.message : 'The request did not go out.',
          },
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
          failure: {
            ok: false,
            kind: 'failed',
            title: 'Could not remove the rejected key',
            detail: 'Delete it from API keys, then try again.',
          },
        },
      ])
    }
  }

  // A key added from a refusal card: remember the provider, mark the card
  // done, and resend the refused message on the new provider.
  const resolveRefusal = (index: number, added: AddedKey) => {
    setAddedModel(added.model)
    setTurns((prev) =>
      prev.map((t, i) =>
        i === index && t.role === 'error' ? { ...t, resolved: added } : t,
      ),
    )
    if (lastSent) {
      void sendMessage(lastSent, { model: added.model, echoUser: false })
    }
  }

  // A refusal card that has not been answered with a key yet: the status
  // line under the composer must not contradict it.
  const refusalPending = turns.some(
  )

}

function NoModelNotice({ onConnect }: { onConnect: () => void }) {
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
            No model to send to yet
          </p>
          <p className="mt-0.5 text-xs leading-5 text-brand-main-200">
            Connect OpenAI, Anthropic, or another provider and enable a model.
            The test request and the snippets above will use it.
          </p>
        </div>
        <Button size="sm" onClick={onConnect} className="gap-2">
          <Iconify.Icon icon="hugeicons:ai-lock" className="size-4" />
          Connect a provider
        </Button>
      </div>
    </div>
  )
}

function ChatBubble({
  turn,
  trial,
  onOpenProviders,
  onResetKey,
  onKeyAdded,
}: {
  turn: ChatTurn
  trial: ModelTrial | null
  onOpenProviders: () => void
  onResetKey: () => void
  onKeyAdded: (added: AddedKey) => void
}) {
  if (turn.role === 'user') {
    return (
      <div className="ml-auto w-fit max-w-[85%] rounded border border-brand-secondary-500/30 bg-brand-secondary-500/10 px-3 py-1.5 text-xs leading-5 text-brand-secondary-100">
        {turn.content}
      </div>
    )
  }
  if (turn.role === 'error' && turn.failure.kind === 'trial') {
    if (turn.resolved) {
      return (
        <p className="flex items-center gap-1.5 px-1 text-[11px] text-brand-main-300">
          <Iconify.Icon icon="lucide:check" className="size-3 text-success" />
          {ownKeyChip(turn.resolved.model)}. Sending again.
        </p>
      )
    }
    const reason = trialRefusalFromCode(turn.failure.code) ?? 'not_eligible'
    return (
      <AddKeyCard
        title={addKeyCopy(reason, trial, turn.failure.detail).title}
        onSaved={onKeyAdded}
      />
    )
  }
  if (turn.role === 'error') {
    return (
      <ErrorCard
        failure={turn.failure}
        onOpenProviders={onOpenProviders}
        onResetKey={onResetKey}
      />
    )
  }
  return (
    <div className="max-w-[85%] space-y-1.5 rounded border border-brand-main-700 bg-brand-main-900 px-3 py-2 text-xs leading-5 text-brand-main-100">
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

function ErrorCard({
  failure,
  onOpenProviders,
  onResetKey,
  className,
}: {
  failure: TestRequestFailure
  onOpenProviders: () => void
  onResetKey: () => void
  className?: string
}) {
  const action = PROVIDER_FIXES.includes(failure.kind) ? (
    <Button size="xs" variant="outline" onClick={onOpenProviders}>
      Open providers
    </Button>
  ) : failure.kind === 'key-rejected' ? (
    <Button size="xs" variant="outline" onClick={onResetKey}>
      Use a new key
    </Button>
  ) : null
  return (
    <div
      role="alert"
      className={cn(
        'max-w-[85%] rounded border border-danger-border bg-danger-surface px-3 py-2.5 text-xs leading-5',
        className,
      )}
    >
      <div className="flex items-start gap-2">
        <Iconify.Icon
          icon="lucide:triangle-alert"
          className="mt-0.5 size-3.5 shrink-0 text-danger"
        />
        <div className="min-w-0 flex-1">
          <p className="font-medium text-danger">{failure.title}</p>
          <p className="mt-0.5 text-brand-main-200">{failure.detail}</p>
        </div>
      </div>
      {(action || failure.raw) && (
        <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 pl-5.5">
          {action}
          {failure.raw && (
            <details className="min-w-0 basis-full">
              <summary className="w-fit cursor-pointer select-none text-[11px] text-brand-main-300 transition-colors hover:text-brand-main-100">
                Gateway response
                {failure.status ? ` (${failure.status})` : ''}
              </summary>
              <pre className="mt-1.5 max-h-32 overflow-auto whitespace-pre-wrap break-all rounded border border-brand-main-800 bg-brand-main-950 p-2 text-[11px] leading-4 text-brand-main-200 scrollbar-macos">
                {failure.raw}
              </pre>
            </details>
          )}
        </div>
      )}
    </div>
  )
}
