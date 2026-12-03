/**
 * One box for asking and going: ⌘K, or the box at the top of the sidebar.
 * Typing filters every page and agent; Enter on the first row sends the
 * text to the platform assistant as a new chat, the same way the home page
 * does.
 */
import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth/use-auth'
import { useAgents } from '@/hooks/deployments/use-agents'
import {
  getOrCreatePlatformAgent,
  NoModelProviderError,
} from '@/server/platform-agent'
import { createSession } from '@/server/agents'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import { replayMask } from '@/lib/replay-privacy'
import type { Product } from './products'

const {
  CommandDialog,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} = ui

/** Starts a chat with the platform assistant and opens it. */
export function useAskAssistant() {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  // Same key and gate as the home page and /chat, so they share one request.
  const { data: platformAgent, error } = useQuery({
    queryKey: ['platform-agent', orgId],
    queryFn: getOrCreatePlatformAgent,
    enabled: !!orgId,
    staleTime: Infinity,
    retry: (count, err) => !(err instanceof NoModelProviderError) && count < 2,
  })

  return useCallback(
    async (text: string) => {
      const prompt = text.trim()
      if (!prompt) return
      if (!platformAgent?.id || !orgId) {
        // The home page explains what the assistant needs (a provider).
        navigate({ to: '/' })
        if (error instanceof NoModelProviderError)
          toast.error('Connect a model provider to use the assistant.')
        return
      }
      try {
        const resp = await createSession({
          tenantId: orgId,
          agentId: platformAgent.id,
        })
        const sessionId = resp.session?.id
        if (!sessionId) throw new Error('No session was returned.')
        useAgentSessionStore
          .getState()
          .startTurn(sessionId, orgId, prompt, queryClient)
        await new Promise((r) => setTimeout(r, 50))
        navigate({
          to: '/chat',
          search: { session: sessionId, model: undefined },
        })
      } catch (err) {
        toast.error(
          err instanceof Error && err.message
            ? err.message
            : 'The message could not be sent.',
        )
      }
    },
    [platformAgent, orgId, navigate, queryClient, error],
  )
}

export function AskPalette({
  open,
  onOpenChange,
  products,
  settings,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  products: Product[]
  settings: Product
}) {
  const [query, setQuery] = useState('')
  const navigate = useNavigate()
  const ask = useAskAssistant()
  const { data: agents } = useAgents({ enabled: open })

  useEffect(() => {
    if (!open) setQuery('')
  }, [open])

  const go = (to: string) => {
    onOpenChange(false)
    navigate({ to: to as never })
  }

  return (
    <CommandDialog
      open={open}
      onOpenChange={onOpenChange}
      title="Ask or go to"
      description="Ask the assistant, or jump to a page or an agent."
      showCloseButton={false}
      className="es-floating border-0 sm:max-w-xl"
    >
      <CommandInput
        value={query}
        onValueChange={setQuery}
        placeholder="Ask the assistant, or go to a page or agent"
      />
      <CommandList className="max-h-[min(420px,60vh)]">
        <CommandEmpty>Nothing matches.</CommandEmpty>
        {query.trim() && (
          <CommandGroup heading="Assistant">
            <CommandItem
              value={`ask ${query}`}
              onSelect={() => {
                onOpenChange(false)
                void ask(query)
              }}
            >
              <Iconify.Icon
                icon="lucide:sparkles"
                className="text-brand-secondary-500"
              />
              <span className="min-w-0 flex-1 truncate" {...replayMask}>
                Ask: {query.trim()}
              </span>
            </CommandItem>
          </CommandGroup>
        )}
        <CommandGroup heading="Go to">
          {[...products, settings].flatMap((p) =>
            p.pages.map((page) => (
              <CommandItem
                key={page.href}
                value={`${p.label} ${page.label}`}
                onSelect={() => go(page.href)}
              >
                <Iconify.Icon
                  icon={page.icon}
                  className="text-brand-main-400"
                />
                <span className="min-w-0 flex-1 truncate">
                  {p.pages.length > 1 && (
                    <span className="text-brand-main-400">{p.label} / </span>
                  )}
                  {page.label}
                </span>
              </CommandItem>
            )),
          )}
          <CommandItem value="Chat new chat" onSelect={() => go('/chat')}>
            <Iconify.Icon
              icon="lucide:message-circle"
              className="text-brand-main-400"
            />
            <span>Chat</span>
          </CommandItem>
        </CommandGroup>
        {(agents?.length ?? 0) > 0 && (
          <CommandGroup heading="Agents">
            {agents!.slice(0, 30).map((a) => (
              <CommandItem
                key={a.id}
                value={`agent ${a.name} ${a.id}`}
                onSelect={() => go(`/deployments/agents/${a.id}/chat`)}
              >
                <Iconify.Icon
                  icon="lucide:bot"
                  className="text-brand-main-400"
                />
                <span className="min-w-0 flex-1 truncate" {...replayMask}>
                  {a.name || 'Untitled agent'}
                </span>
              </CommandItem>
            ))}
          </CommandGroup>
        )}
      </CommandList>
    </CommandDialog>
  )
}
