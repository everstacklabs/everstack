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
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
  Command,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} = ui

// The shadcn Command (cmdk) does the filtering and the keyboard: arrows,
// Enter, Home/End. Its CommandDialog preset forces tall rows and a bordered
// input through parent selectors, so the palette wraps Command in its own
// dialog: a plain input, quiet group headings, 36px rows with a soft
// highlight.
const GROUP =
  'p-0 pb-2 text-brand-main-50 [&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1.5 [&_[cmdk-group-heading]]:text-sm [&_[cmdk-group-heading]]:font-normal [&_[cmdk-group-heading]]:text-brand-main-400'
const ITEM =
  'h-9 gap-2.5 rounded-lg px-3 py-0 text-sm font-medium text-brand-main-50 data-[selected=true]:bg-[var(--es-press)] data-[selected=true]:text-brand-main-50'
const HINT = 'shrink-0 font-normal text-brand-main-400'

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
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        // The shared dialog rule (console-look.css) pads every dialog and is
        // unlayered, so the palette's own frame needs !important.
        className="es-floating top-[14vh] translate-y-0 gap-0! overflow-hidden rounded-2xl! border-0 p-0! sm:max-w-[640px]"
      >
        <DialogTitle className="sr-only">Ask or go to</DialogTitle>
        <DialogDescription className="sr-only">
          Ask the assistant, or jump to a page or an agent.
        </DialogDescription>
        <Command className="rounded-none bg-transparent text-brand-main-50 [&_[data-slot=command-input-wrapper]]:h-13 [&_[data-slot=command-input-wrapper]]:border-0 [&_[data-slot=command-input-wrapper]]:px-4.5 [&_[data-slot=command-input-wrapper]>svg]:hidden">
          <CommandInput
            value={query}
            onValueChange={setQuery}
            placeholder="Ask the assistant, or go to a page or agent…"
            className="h-13 py-0 text-[15px] placeholder:text-brand-main-400"
          />
          <CommandList className="max-h-[min(440px,60vh)] scroll-py-1.5 px-1.5 pb-1.5">
            <CommandEmpty className="py-8 text-center text-sm text-brand-main-400">
              Nothing matches.
            </CommandEmpty>
            {query.trim() && (
              <CommandGroup heading="Assistant" className={GROUP}>
                <CommandItem
                  value={`ask ${query}`}
                  onSelect={() => {
                    onOpenChange(false)
                    void ask(query)
                  }}
                  className={ITEM}
                >
                  <span className="min-w-0 truncate" {...replayMask}>
                    {query.trim()}
                  </span>
                  <span className={HINT}>Ask the assistant</span>
                </CommandItem>
              </CommandGroup>
            )}
            <CommandGroup heading="Pages" className={GROUP}>
              {[...products, settings].flatMap((p) =>
                p.pages.map((page) => (
                  <CommandItem
                    key={page.href}
                    value={`${p.label} ${page.label}`}
                    onSelect={() => go(page.href)}
                    className={ITEM}
                  >
                    <span className="min-w-0 truncate">{page.label}</span>
                    {p.pages.length > 1 && page.label !== p.label && (
                      <span className={HINT}>{p.label}</span>
                    )}
                  </CommandItem>
                )),
              )}
              <CommandItem
                value="Chat new chat"
                onSelect={() => go('/chat')}
                className={ITEM}
              >
                Chat
              </CommandItem>
            </CommandGroup>
            {(agents?.length ?? 0) > 0 && (
              <CommandGroup heading="Agents" className={GROUP}>
                {agents!.slice(0, 30).map((a) => (
                  <CommandItem
                    key={a.id}
                    value={`agent ${a.name} ${a.id}`}
                    onSelect={() => go(`/deployments/agents/${a.id}/chat`)}
                    className={ITEM}
                  >
                    <span className="min-w-0 truncate" {...replayMask}>
                      {a.name || 'Untitled agent'}
                    </span>
                  </CommandItem>
                ))}
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </DialogContent>
    </Dialog>
  )
}
