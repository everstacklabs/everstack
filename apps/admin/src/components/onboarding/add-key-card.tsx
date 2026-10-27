import { useState, type FormEvent } from 'react'
import { Iconify } from '@everstack/ui/icons'
import { Button, Input } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { Code, ConnectError } from '@everstack/client'
import { useConfigureProvider } from '@/hooks/vault/use-providers'
import { cheapModelFor } from '@/lib/first-request'

// The providers an org can add from the playground (founder decision 8).
const KEY_PROVIDERS = [
  {
    name: 'openai',
    label: 'OpenAI',
    icon: 'simple-icons:openai',
    placeholder: 'sk-...',
  },
  {
    name: 'anthropic',
    label: 'Anthropic',
    icon: 'simple-icons:anthropic',
    placeholder: 'sk-ant-...',
  },
] as const

type KeyProvider = (typeof KEY_PROVIDERS)[number]['name']

export interface AddedKey {
  provider: KeyProvider
  // Gateway model reference the provider was enabled with.
  model: string
}

// A validation refusal from the gateway (wrong key shape, say) is worth
// repeating; anything else gets a plain line rather than a transport code.
function saveErrorMessage(err: unknown): string {
  if (
    err instanceof ConnectError &&
    (err.code === Code.InvalidArgument ||
      err.code === Code.FailedPrecondition) &&
    err.rawMessage
  ) {
    return err.rawMessage
  }
  return 'The key could not be saved. Check it and try again.'
}

// AddKeyCard is the inline "add your own key" step the playground shows when
// free requests cannot serve the next message (used up, expired, paused, or
// unsupported input). It configures the provider through the same mutation
// the provider sheet uses, enabling its cheap model so the resend can route
// immediately. The key goes straight to the configure call; it is never kept
// in state after submit, logged, or echoed.
export function AddKeyCard({
  title,
  saveLabel = 'Add key and resend',
  onSaved,
  className,
}: {
  title: string
  saveLabel?: string
  onSaved: (added: AddedKey) => void
  className?: string
}) {
  const configure = useConfigureProvider()
  const [provider, setProvider] = useState<KeyProvider>('openai')
  const [apiKey, setApiKey] = useState('')
  const [error, setError] = useState<string | null>(null)
  const active = KEY_PROVIDERS.find((p) => p.name === provider)!

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const key = apiKey.trim()
    if (!key || configure.isPending) return
    setError(null)
    const model = cheapModelFor(provider)
    try {
      await configure.mutateAsync({
        providerName: provider,
        apiKey: key,
        apiKeyName: 'Default',
        apiKeyWeight: 1,
        enabledModels: model ? [model] : [],
      })
      setApiKey('')
      onSaved({ provider, model: `@${provider}/${model}` })
    } catch (err) {
      setError(saveErrorMessage(err))
    }
  }

  return (
    <form
      onSubmit={(e) => void submit(e)}
      aria-label="Add your own provider key"
      className={cn(
        'space-y-3 rounded border border-brand-secondary-500/30 bg-brand-secondary-500/[0.06] px-3.5 py-3 text-xs leading-5',
        className,
      )}
    >
      <div className="flex items-start gap-2">
        <Iconify.Icon
          icon="ph:key-bold"
          className="mt-0.5 size-3.5 shrink-0 text-brand-secondary-300"
        />
        <p className="font-medium text-brand-main-50">{title}</p>
      </div>
      <div className="space-y-2 pl-5.5">
        <div
          role="radiogroup"
          aria-label="Provider"
          className="flex flex-wrap gap-1.5"
        >
          {KEY_PROVIDERS.map((p) => {
            const selected = p.name === provider
            return (
              <button
                key={p.name}
                type="button"
                role="radio"
                aria-checked={selected}
                onClick={() => setProvider(p.name)}
                className={cn(
                  'inline-flex items-center gap-1.5 rounded border px-2.5 py-1 text-xs transition-colors',
                  selected
                    ? 'border-brand-secondary-500/60 bg-brand-secondary-500/15 text-brand-secondary-100'
                    : 'border-brand-main-700 bg-brand-main-900 text-brand-main-200 hover:border-brand-main-500 hover:text-brand-main-50',
                )}
              >
                <Iconify.Icon icon={p.icon} className="size-3.5" />
                {p.label}
              </button>
            )
          })}
        </div>
        <div className="flex items-center gap-2">
          <Input
            type="password"
            autoComplete="off"
            spellCheck={false}
            aria-label="API key"
            placeholder={active.placeholder}
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            className="h-8 flex-1 border-brand-main-700 bg-brand-main-900 text-xs"
          />
          <Button
            type="submit"
            size="sm"
            disabled={!apiKey.trim() || configure.isPending}
            className="gap-2"
          >
            {configure.isPending ? (
              <Iconify.Icon
                icon="lucide:loader-2"
                className="size-4 animate-spin"
              />
            ) : (
              <Iconify.Icon icon="lucide:check" className="size-4" />
            )}
            {saveLabel}
          </Button>
        </div>
        {error ? (
          <p role="alert" className="text-[11px] text-danger">
            {error}
          </p>
        ) : (
          <p className="text-[11px] text-brand-main-300">
            Your key is used only for requests from this organization.
          </p>
        )}
      </div>
    </form>
  )
}
