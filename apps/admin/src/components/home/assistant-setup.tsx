import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Loader2 } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { AddKeyCard } from '@/components/onboarding/add-key-card'
import { NoModelProviderError } from '@/server/platform-agent'

const PROVIDERS_HREF = '/vault/llm-providers'
// A provider saved a moment ago can take a beat to become routable, so the
// assistant is re-resolved a few times before the failure is shown again.
const SETTLE_ATTEMPTS = 5
const SETTLE_GAP_MS = 1200

// AssistantSetupCard takes the place of a send button that could only do
// nothing: it says why the assistant cannot answer yet and holds the fix.
// With no model provider connected (a new organization, or one that only
// used free requests) the fix is a key, added right here; any other failure
// shows its reason and a retry.
export function AssistantSetupCard({
  error,
  retry,
}: {
  error: Error
  // Re-resolves the assistant; resolves true once it exists.
  retry: () => Promise<boolean>
}) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [settling, setSettling] = useState(false)

  const settle = async () => {
    setSettling(true)
    try {
      await queryClient.invalidateQueries({ queryKey: ['gateway-models'] })
      for (let attempt = 0; attempt < SETTLE_ATTEMPTS; attempt++) {
        if (await retry()) return
        await new Promise((r) => setTimeout(r, SETTLE_GAP_MS))
      }
    } finally {
      setSettling(false)
    }
  }

  if (settling) {
    return (
      <div
        role="status"
        className="flex items-center justify-center gap-2 rounded border border-brand-main-600 bg-brand-main-800/40 px-3 py-2 text-xs text-white/60 light:text-black/60"
      >
        <Loader2 className="size-3.5 animate-spin" />
        Starting the assistant
      </div>
    )
  }

  if (error instanceof NoModelProviderError) {
    return (
      <AddKeyCard
        title="Add an OpenAI or Anthropic key to chat with the assistant."
        saveLabel="Add key"
        onSaved={() => void settle()}
        onOtherProvider={() => navigate({ to: PROVIDERS_HREF })}
      />
    )
  }

  return (
    <div
      role="alert"
      className="flex items-start gap-2 rounded border border-warning-border bg-warning-surface/60 px-3 py-2 text-xs"
    >
      <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-warning" />
      <div className="min-w-0 flex-1 space-y-1.5">
        <p className="font-medium text-warning">
          The assistant could not start.
        </p>
        <p className="break-words text-warning/70">{error.message}</p>
        <Button size="xs" variant="outline" onClick={() => void settle()}>
          Try again
        </Button>
      </div>
    </div>
  )
}
