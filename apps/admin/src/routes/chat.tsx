import { useState, useCallback, useMemo, useRef, useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { ArrowRight, Loader2 } from 'lucide-react'
import { Iconify } from '@everstack/ui/icons'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { create } from '@everstack/client'
import { getOrCreatePlatformAgent } from '@/server/platform-agent'
import { createSession } from '@/server/agents'
import { useSession_ } from '@/hooks/deployments/use-agents'
import { useSession } from '@/hooks/auth/use-auth'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import {
  SessionStatus,
  AgentSessionSchema,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
import { SessionTimeline } from '@/components/deployments/agents/session-timeline'
import {
  MentionComposerInput,
  type MentionComposerInputHandle,
} from '@/components/deployments/agents/mention-composer-input'
import { Button } from '@everstack/ui/components'
import { ContextSelector } from '@/components/home/context-selector'
import { ModelPicker } from '@/components/providers/model-picker'

export const Route = createFileRoute('/chat')({
  component: ChatPage,
  validateSearch: (search: Record<string, unknown>) => ({
    session: (search.session as string) || undefined,
    model: (search.model as string) || undefined,
  }),
})

const PLATFORM_AGENT_KEY = ['platform-agent']

const LAST_SESSION_KEY = 'platform-chat:last-session'

function ChatPage() {
  const { session: activeSessionId, model: urlModel } = Route.useSearch()
  const navigate = useNavigate()
  const { data: authSession } = useSession()
  const orgId = authSession?.user?.organizations?.[0]?.id ?? ''

  // Resolve platform agent
  const {
    data: platformAgent,
    isLoading: isAgentLoading,
    error: agentError,
  } = useQuery({
    queryKey: PLATFORM_AGENT_KEY,
    queryFn: getOrCreatePlatformAgent,
    staleTime: Infinity,
    retry: 2,
  })
  const agentId = platformAgent?.id ?? ''

  // Persist last active session
  useEffect(() => {
    if (activeSessionId) {
      localStorage.setItem(LAST_SESSION_KEY, activeSessionId)
    }
  }, [activeSessionId])

  // Restore last session if no session in URL
  const restoredRef = useRef(false)
  useEffect(() => {
    if (activeSessionId || restoredRef.current) return
    restoredRef.current = true
    const lastSession = localStorage.getItem(LAST_SESSION_KEY)
    if (lastSession) {
      navigate({ to: '/chat', search: { session: lastSession, model: urlModel ?? "" }, replace: true })
    }
  }, [activeSessionId, navigate])

  if (isAgentLoading) {
    return (
      <div className="flex h-full items-center justify-center">
        <Loader2 className="size-6 text-brand-secondary-400 animate-spin" />
      </div>
    )
  }

  if (agentError || !platformAgent) {
    return (
      <div className="flex h-full items-center justify-center">
        <p className="text-sm text-red-400">
          Failed to initialize platform agent. Please refresh.
        </p>
      </div>
    )
  }

  // No session in URL — show new chat empty state
  if (!activeSessionId) {
    return (
      <NewChatView
        agentId={agentId}
        orgId={orgId}
        onSessionCreated={(id, selectedModel) => navigate({ to: '/chat', search: { session: id, model: selectedModel || undefined }, replace: true })}
      />
    )
  }

  // Session in URL — show it
  return <SessionView key={activeSessionId} sessionId={activeSessionId} agentId={agentId} initialModel={urlModel} />
}

/**
 * Renders an existing session. Keyed by sessionId so React fully
 * remounts when switching sessions — no stale state.
 *
 * Handles CQRS lag: if the DB hasn't persisted the session yet but
 * the store has live events (just-created session), shows a stub
 * so SessionTimeline can render streaming content.
 */
function SessionView({ sessionId, agentId, initialModel }: { sessionId: string; agentId: string; initialModel?: string }) {
  const { data: session, isLoading, refetch } = useSession_(sessionId)

  // Check store for live events (handles just-created sessions before DB catches up)
  const storeEntry = useAgentSessionStore((s) => s.sessions[sessionId])
  const hasStoreEvents = (storeEntry?.events?.length ?? 0) > 0
  const isStreaming = storeEntry?.isStreaming ?? false

  // Refetch session from DB when streaming ends so new turns appear in history
  const wasStreaming = useRef(false)
  useEffect(() => {
    if (isStreaming) {
      wasStreaming.current = true
    } else if (wasStreaming.current) {
      wasStreaming.current = false
      // Delay refetch slightly to let CQRS projection persist the turn
      const t = setTimeout(() => refetch(), 1000)
      return () => clearTimeout(t)
    }
  }, [isStreaming, refetch])

  // Build effective session: real DB session > stub during CQRS lag
  const effectiveSession = useMemo(() => {
    if (session) return session
    // Store has events (just created, DB hasn't caught up) — show stub
    if (hasStoreEvents || isStreaming) {
      return create(AgentSessionSchema, {
        id: sessionId,
        status: SessionStatus.RUNNING,
        agentId,
        tenantId: '',
        turns: [],
        turnCount: 0,
        totalTokens: 0,
      })
    }
    return null
  }, [session, sessionId, agentId, hasStoreEvents, isStreaming])

  if (isLoading && !effectiveSession) {
    return (
      <div className="flex h-full items-center justify-center">
        <Loader2 className="size-5 text-brand-secondary-400 animate-spin" />
      </div>
    )
  }

  if (!effectiveSession) {
    return (
      <div className="flex h-full items-center justify-center">
        <p className="text-sm text-white/40">Session not found.</p>
      </div>
    )
  }

  return (
    <div className="flex h-full w-full flex-col">
      <div className="flex-1 overflow-hidden">
        <SessionTimeline session={effectiveSession} hideStatusBar initialModel={initialModel} />
      </div>
    </div>
  )
}

/**
 * Empty state with composer. Creates a session on first message
 * and navigates to /chat?session={id}.
 */
const QUICK_TOPICS = [
  { label: 'Agents', icon: 'lucide:bot' },
  { label: 'Observability', icon: 'hugeicons:telescope-02' },
  { label: 'Gateway', icon: 'mingcute:route-line' },
  { label: 'Evaluations', icon: 'lucide:flask-conical' },
  { label: 'Vault', icon: 'stash:vault' },
  { label: 'Sandbox', icon: 'lucide:box' },
]

function NewChatView({
  agentId,
  orgId,
  onSessionCreated,
}: {
  agentId: string
  orgId: string
  onSessionCreated: (sessionId: string, model: string) => void
}) {
  const [userInput, setUserInput] = useState('')
  const [context, setContext] = useState('auto')
  const [model, setModel] = useState('')
  const [sending, setSending] = useState(false)
  const composerRef = useRef<MentionComposerInputHandle>(null)
  const queryClient = useQueryClient()

  const handleSend = useCallback(async () => {
    const text = userInput.trim()
    if (!text || sending || !agentId) return
    setUserInput('')
    setSending(true)

    try {
      const resp = await createSession({ tenantId: orgId, agentId })
      const newSessionId = resp.session?.id
      if (!newSessionId) return

      // Start the turn FIRST so SSE events flow into the store,
      // then navigate so SessionView picks them up on mount.
      // startTurn is fire-and-forget (the await is for the stream setup,
      // not completion), so we don't need to wait for it.
      useAgentSessionStore.getState().startTurn(
        newSessionId, orgId, text, queryClient,
        model ? { modelOverride: model } : undefined,
      )

      // Small delay to let the store register the session entry
      // before SessionView mounts and reads it
      await new Promise((r) => setTimeout(r, 150))

      onSessionCreated(newSessionId, model)
    } finally {
      setSending(false)
    }
  }, [userInput, sending, agentId, orgId, model, onSessionCreated, queryClient])

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault()
        handleSend()
      }
    },
    [handleSend],
  )

  const handleInputChange = useCallback((value: string, _cursor: number) => {
    setUserInput(value)
  }, [])

  return (
    <div className="flex h-full flex-col items-center justify-center overflow-y-auto scrollbar-macos">
      <div className="w-full max-w-2xl px-6 space-y-6">
        {/* Logo + heading */}
        <div className="text-center space-y-2">
          <img src="/everstack-logo.svg" alt="Everstack" className="h-10 mx-auto mb-4" />
          <h1 className="text-2xl font-semibold text-white">How can I help you?</h1>
          <p className="text-sm text-white/40">Manage agents, query traces, and control your platform.</p>
        </div>

        {/* Prompt bar */}
        <div className="w-full rounded-lg border border-brand-main-600 bg-brand-main-800/60 transition-colors focus-within:border-brand-main-500 focus-within:ring-1 focus-within:ring-brand-secondary-500/30">
          <MentionComposerInput
            ref={composerRef}
            value={userInput}
            onValueCursorChange={handleInputChange}
            onKeyDown={handleKeyDown}
            placeholder="Ask a question or / for commands"
            className="min-h-16"
          />
          <div className="flex items-center justify-between px-3 pb-2.5">
            <div className="flex items-center gap-1.5">
              <ContextSelector value={context} onChange={setContext} />
            </div>
            <div className="flex items-center gap-1.5">
              <ModelPicker value={model} onChange={setModel} variant="compact" />
              <Button
                variant={userInput.trim() ? 'default' : 'ghost'}
                onClick={handleSend}
                disabled={!userInput.trim() || sending}
                className="h-6 w-6"
              >
                {sending ? (
                  <Loader2 className="size-4 animate-spin" />
                ) : (
                  <ArrowRight className="size-4" />
                )}
              </Button>
            </div>
          </div>
        </div>

        {/* Quick topic pills */}
        <div className="flex flex-wrap items-center justify-center gap-2">
          {QUICK_TOPICS.map((topic) => (
            <button
              key={topic.label}
              onClick={() => {
                setContext(topic.label.toLowerCase())
                composerRef.current?.focus()
              }}
              className="flex items-center gap-1.5 rounded-full border border-brand-main-600 bg-brand-main-800/40 px-3 py-1.5 text-xs text-white/50 transition-colors hover:border-brand-main-500 hover:text-white/70 hover:bg-brand-main-800/60"
            >
              <Iconify.Icon icon={topic.icon} className="size-3.5" />
              {topic.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  )
}
