import { useState, useCallback, useMemo, useRef, useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { ChevronDown, Bot, AlertTriangle } from 'lucide-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { create } from '@everstack/client'
import {
  getOrCreatePlatformAgent,
  NoModelProviderError,
} from '@/server/platform-agent'
import { createSession } from '@/server/agents'
import { useSession_, useAgents } from '@/hooks/deployments/use-agents'
import { useSession } from '@/hooks/auth/use-auth'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import {
  SessionStatus,
  AgentSessionSchema,
  type AgentDefinition,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
import {
  DownloadSessionJsonButton,
  SessionTimeline,
  TranscriptSkeleton,
} from '@/components/deployments/agents/session-timeline'
import { ChatTranscript } from '@/components/deployments/agents/chat-presentation'
import { ui } from '@everstack/ui'
import { SkelBlock } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  MentionComposerInput,
  type MentionComposerInputHandle,
} from '@/components/deployments/agents/mention-composer-input'
import { QuickTopics } from '@/components/home/quick-topics'
import {
  AssistantSetupCard,
  useStickyError,
} from '@/components/home/assistant-setup'
import { ModelPicker } from '@/components/providers/model-picker'
import { cn } from '@/lib/utils'
import {
  COMPOSER_CHIP,
  COMPOSER_FRAME,
  HomeColumn,
  HomeHero,
  SendButton,
} from '@/components/home/home-layout'

const {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} = ui

export const Route = createFileRoute('/chat')({
  component: ChatPage,
  validateSearch: (search: Record<string, unknown>) => ({
    session: (search.session as string) || undefined,
    model: (search.model as string) || undefined,
  }),
})

const LAST_SESSION_KEY = 'platform-chat:last-session'
const NEW_CHAT_TITLE = 'How can I help you?'
const NEW_CHAT_SUBTITLE =
  'Create and manage agents by chat, or jump to any part of the platform.'

function ChatPage() {
  const { session: activeSessionId, model: urlModel } = Route.useSearch()
  const navigate = useNavigate()
  const { data: authSession, isLoading: isAuthLoading } = useSession()
  const orgId = authSession?.user?.organizations?.[0]?.id ?? ''

  // Resolve platform agent. Gated on orgId so the request never fires
  // before `setActiveOrgId` primes the `x-org-id` interceptor — the
  // gateway requires that header for cookie-authed users post-2026-05-06.
  // Key includes orgId so a multi-org switch refetches per tenant.
  // Failure is non-fatal: NewChatView falls back to a user-agent picker.
  const {
    data: platformAgent,
    isLoading: isAgentLoading,
    error: agentError,
    refetch: refetchPlatformAgent,
  } = useQuery({
    queryKey: ['platform-agent', orgId],
    queryFn: getOrCreatePlatformAgent,
    enabled: !!orgId,
    staleTime: Infinity,
    // A missing provider does not fix itself: skip the retries so the key
    // step shows at once.
    retry: (count, err) => !(err instanceof NoModelProviderError) && count < 2,
  })
  const platformAgentId = platformAgent?.id ?? ''
  // Held across refetches, so the setup card survives its own retry.
  const platformAgentError = useStickyError(agentError, !!platformAgentId)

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

  // Wait only on auth; platform-agent init never blocks the UI. The page's
  // own words render while it waits, only the composer is a placeholder.
  if (isAuthLoading || (!orgId && !authSession)) {
    return (
      <HomeColumn>
        <HomeHero title={NEW_CHAT_TITLE} subtitle={NEW_CHAT_SUBTITLE} />
        <div role="status" aria-label="Loading chat">
          <SkelBlock className="h-28 w-full rounded-xl" />
        </div>
      </HomeColumn>
    )
  }

  // Session in URL — load independently of platform agent state.
  if (activeSessionId) {
    return <SessionView key={activeSessionId} sessionId={activeSessionId} agentId={platformAgentId} initialModel={urlModel} />
  }

  // Empty state — composer with agent picker. Picker defaults to platform
  // agent when available; otherwise lets the user pick any of their agents.
  return (
    <NewChatView
      platformAgentId={platformAgentId}
      isPlatformAgentLoading={isAgentLoading}
      platformAgentError={platformAgentError}
      retryPlatformAgent={async () =>
        Boolean((await refetchPlatformAgent()).data)
      }
      orgId={orgId}
      onSessionCreated={(id, selectedModel) => navigate({ to: '/chat', search: { session: id, model: selectedModel || undefined }, replace: true })}
    />
  )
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
      <div className="flex h-full w-full flex-col overflow-hidden">
        <ChatTranscript>
          <TranscriptSkeleton />
        </ChatTranscript>
      </div>
    )
  }

  if (!effectiveSession) {
    return (
      <ListEmpty icon="lucide:message-square-off" title="Session not found">
        It may have been deleted. Start a new chat from the sidebar.
      </ListEmpty>
    )
  }

  return (
    <div className="flex h-full w-full flex-col">
      {/* Download JSON was a topbar action; it now sits in the page's own
          row, and only while a session is open, as before. */}
      <PageToolbar>
        <span className="ml-auto" />
        <DownloadSessionJsonButton sessionId={sessionId} />
      </PageToolbar>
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
function NewChatView({
  platformAgentId,
  isPlatformAgentLoading,
  platformAgentError,
  retryPlatformAgent,
  orgId,
  onSessionCreated,
}: {
  platformAgentId: string
  isPlatformAgentLoading: boolean
  platformAgentError: Error | null
  // Re-resolves the assistant; resolves true once it exists.
  retryPlatformAgent: () => Promise<boolean>
  orgId: string
  onSessionCreated: (sessionId: string, model: string) => void
}) {
  const [userInput, setUserInput] = useState('')
  const [model, setModel] = useState('')
  const [sending, setSending] = useState(false)
  const [sendError, setSendError] = useState<string | null>(null)
  const [selectedAgentId, setSelectedAgentId] = useState<string>('')
  const composerRef = useRef<MentionComposerInputHandle>(null)
  const queryClient = useQueryClient()

  // User agents fallback list. Hidden agents excluded so __platform__
  // doesn't double up when the platform agent loads via its own query.
  const { data: userAgents = [], isLoading: isUserAgentsLoading } = useAgents()

  // Resolve the effective agent id. Honors explicit selection; otherwise
  // prefers platform agent; otherwise falls back to the first user agent.
  const effectiveAgentId =
    selectedAgentId || platformAgentId || userAgents[0]?.id || ''

  const handleSend = useCallback(async () => {
    const text = userInput.trim()
    if (!text || sending || !effectiveAgentId) return
    setUserInput('')
    setSendError(null)
    setSending(true)

    try {
      const resp = await createSession({ tenantId: orgId, agentId: effectiveAgentId })
      const newSessionId = resp.session?.id
      if (!newSessionId) throw new Error('No session was returned.')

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
    } catch (err) {
      // Nothing was sent: give the message back instead of losing it.
      setUserInput(text)
      setSendError(
        err instanceof Error && err.message
          ? err.message
          : 'The message could not be sent.',
      )
    } finally {
      setSending(false)
    }
  }, [userInput, sending, effectiveAgentId, orgId, model, onSessionCreated, queryClient])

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

  const seedPrompt = useCallback((prompt: string) => {
    setUserInput(prompt)
    composerRef.current?.focus()
  }, [])

  return (
    <HomeColumn>
      <HomeHero title={NEW_CHAT_TITLE} subtitle={NEW_CHAT_SUBTITLE} />

      <div className="space-y-3">
        <div className={COMPOSER_FRAME}>
          <MentionComposerInput
            ref={composerRef}
            value={userInput}
            onValueCursorChange={handleInputChange}
            onKeyDown={handleKeyDown}
            placeholder="Ask a question or / for commands"
            className="min-h-16"
          />
          <div className="flex items-center justify-between px-2.5 pb-2.5">
            <div className="flex items-center gap-1.5">
              <AgentPicker
                value={effectiveAgentId}
                onChange={setSelectedAgentId}
                platformAgentId={platformAgentId}
                userAgents={userAgents}
                isLoading={isPlatformAgentLoading || isUserAgentsLoading}
              />
            </div>
            <div className="flex items-center gap-1.5">
              <ModelPicker value={model} onChange={setModel} variant="chip" />
              <SendButton
                ready={!!userInput.trim()}
                busy={sending}
                disabled={!userInput.trim() || sending || !effectiveAgentId}
                onClick={handleSend}
              />
            </div>
          </div>
        </div>

        {/* Nothing can take a message yet: say why and hold the fix,
            instead of a send button that does nothing. */}
        {!effectiveAgentId && platformAgentError && !isUserAgentsLoading ? (
          // Not gated on the assistant loading: the card stays up while its
          // own retry re-resolves the assistant.
          <AssistantSetupCard
            error={platformAgentError}
            retry={retryPlatformAgent}
          />
        ) : !effectiveAgentId && !isPlatformAgentLoading && !isUserAgentsLoading ? (
          <div className="es-raised rounded-lg px-3 py-2 text-center text-xs text-brand-main-400">
            No agents available yet. Create one in Agents to start chatting.
          </div>
        ) : effectiveAgentId && platformAgentError && !platformAgentId ? (
          <div className="flex items-start gap-2 rounded-lg border border-warning-border bg-warning-surface/55 px-3 py-2 text-xs">
            <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-warning" />
            <div className="min-w-0 space-y-0.5">
              <p className="font-medium text-warning">Platform agent unavailable.</p>
              <p className="break-words text-brand-main-300">{platformAgentError.message}</p>
              <p className="text-brand-main-400">Pick one of your agents above to keep going.</p>
            </div>
          </div>
        ) : null}

        {sendError ? (
          <p role="alert" className="text-center text-xs text-danger">
            {sendError}
          </p>
        ) : null}

        <QuickTopics onPrompt={seedPrompt} />
      </div>
    </HomeColumn>
  )
}

function AgentPicker({
  value,
  onChange,
  platformAgentId,
  userAgents,
  isLoading,
}: {
  value: string
  onChange: (id: string) => void
  platformAgentId: string
  userAgents: AgentDefinition[]
  isLoading: boolean
}) {
  const [open, setOpen] = useState(false)

  // Build picker options. Platform agent gets a friendly label so users
  // don't see the internal `__platform__` name.
  const options: { id: string; label: string; sublabel?: string }[] = []
  if (platformAgentId) {
    options.push({ id: platformAgentId, label: 'Platform assistant', sublabel: 'default' })
  }
  for (const a of userAgents) {
    if (a.id === platformAgentId) continue
    options.push({ id: a.id, label: a.name || 'Untitled agent', sublabel: a.model })
  }

  const selected = options.find((o) => o.id === value)
  const label = selected?.label ?? (isLoading ? 'Loading…' : 'No agents')

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          disabled={!options.length}
          className={COMPOSER_CHIP}
        >
          <Bot className="size-3.5" />
          <span className="max-w-36 truncate">{label}</span>
          <ChevronDown className={cn('size-3 transition-transform', open && 'rotate-180')} />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        side="top"
        align="start"
        className="max-h-72 w-56 overflow-y-auto p-1 scrollbar-macos"
      >
        {options.map((option) => (
          <DropdownMenuItem
            key={option.id}
            onSelect={() => onChange(option.id)}
            className={cn(
              'justify-between gap-2 text-xs',
              option.id === value && 'bg-[var(--es-press)] text-brand-main-50',
            )}
          >
            <span className="truncate font-medium">{option.label}</span>
            {option.sublabel ? (
              <span className="max-w-20 shrink-0 truncate text-[11px] text-brand-main-400">
                {option.sublabel}
              </span>
            ) : null}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
