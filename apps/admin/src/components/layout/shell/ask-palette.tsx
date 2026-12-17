/**
 * One box for asking and going: ⌘K, or the box at the top of the sidebar.
 * Typing filters every page and agent; Enter on the first row sends the
 * text to the platform assistant as a new chat, the same way the home page
 * does.
 */
import { SearchX, Sparkles } from 'lucide-react'
import { ListEmpty } from './list-empty'
import { lazy, Suspense, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth/use-auth'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { useAgents } from '@/hooks/deployments/use-agents'
import {
  getOrCreatePlatformAgent,
  NoModelProviderError,
} from '@/server/platform-agent'
import { createSession } from '@/server/agents'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { useHostingInfo, type HostingInfo } from './hosting-scope'
import { hostingCommands } from './hosting-targets'
import type { Product } from './products'

const CommandInventory = lazy(() => import('@/components/hosting/command-inventory'))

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
  commandDefaultFilter,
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

// The Ask row scores a fixed middle value: never filtered out, below a page
// that matches well ("logs"), above everything for a question that matches
// nothing. (forceMount would take it out of cmdk's sort and pin it on top.)
const ASK_VALUE = '__ask__'
const ASK_SCORE = 0.3
function askFirst(value: string, search: string, keywords?: string[]) {
  if (value === ASK_VALUE) return ASK_SCORE
  return commandDefaultFilter(value, search, keywords)
}

function hostingFilter(value: string, search: string, keywords?: string[]) {
  if (value.startsWith('hosting-') && keywords?.length) {
    return commandDefaultFilter(keywords[0], search, keywords.slice(1))
  }
  return askFirst(value, search, keywords)
}

function AskRow({
  query,
  status,
  onAsk,
  onSetUp,
}: {
  query: string
  status: AskStatus
  onAsk: () => void
  onSetUp: () => void
}) {
  const text = query.trim()
  if (status === 'no-provider') {
    return (
      <CommandItem value={ASK_VALUE} onSelect={onSetUp} className={ITEM}>
        <Sparkles aria-hidden className="size-4 text-brand-main-300" />
        <span className="min-w-0 truncate">Connect a model provider to ask</span>
        <span className={HINT}>Set up</span>
      </CommandItem>
    )
  }
  return (
    // Empty, the row only says what typing does; the first page stays selected.
    <CommandItem
      value={ASK_VALUE}
      disabled={!text}
      onSelect={onAsk}
      className={cn(ITEM, 'data-[disabled=true]:opacity-100')}
    >
      <Sparkles aria-hidden className="size-4 text-brand-main-300" />
      {text ? (
        <>
          <span className="min-w-0 truncate" {...replayMask}>
            {text}
          </span>
          <span className={HINT}>Ask the assistant</span>
          <kbd className="ml-auto shrink-0 font-sans text-xs font-normal text-brand-main-400">
            ↵
          </kbd>
        </>
      ) : (
        <span className="min-w-0 truncate font-normal text-brand-main-400">
          Type a question to ask the assistant
        </span>
      )}
    </CommandItem>
  )
}

export type AskStatus = 'ready' | 'loading' | 'no-provider' | 'unavailable'

/**
 * Starts a chat with the platform assistant and opens it. `active` gates the
 * lookup: getOrCreatePlatformAgent creates the hidden agent when it is
 * missing, which counts toward the plan's agents, so it runs only once the
 * palette is open, never on page load.
 */
export function useAskAssistant(active: boolean) {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  // Same key and gate as the home page and /chat, so they share one request.
  const {
    data: platformAgent,
    error,
    isLoading,
    refetch,
  } = useQuery({
    queryKey: ['platform-agent', orgId],
    queryFn: getOrCreatePlatformAgent,
    enabled: !!orgId && active,
    staleTime: Infinity,
    retry: (count, err) => !(err instanceof NoModelProviderError) && count < 2,
  })

  // A provider may have been connected since the last failure (the palette's
  // own Set up link leads there), and nothing invalidates this query; look
  // again each time the palette opens.
  useEffect(() => {
    if (active && error) void refetch()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])

  const status: AskStatus = platformAgent?.id
    ? 'ready'
    : error instanceof NoModelProviderError
      ? 'no-provider'
      : isLoading || !orgId
        ? 'loading'
        : 'unavailable'

  const ask = useCallback(
    async (text: string) => {
      const prompt = text.trim()
      if (!prompt) return
      // Still starting (the lookup runs when the palette opens): wait for
      // it rather than dropping the question.
      let agent = platformAgent
      let failure: unknown = error
      if (!agent?.id && orgId) {
        const res = await refetch()
        agent = res.data
        failure = res.error ?? failure
      }
      if (!agent?.id || !orgId) {
        toast.error(
          failure instanceof NoModelProviderError
            ? 'Connect a model provider to use the assistant.'
            : 'The assistant is not available right now.',
        )
        return
      }
      try {
        const resp = await createSession({
          tenantId: orgId,
          agentId: agent.id,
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
    [platformAgent, orgId, navigate, queryClient, error, refetch],
  )

  return { ask, status }
}

type HostingCommand = ReturnType<typeof hostingCommands>[number]

// cmdk caches keywords by item value. Give each logical target an opaque,
// stable value as probes resolve, without writing customer text to data-value.
function HostingResult({ row, exact, prefer, onSelect }: {
  row: HostingCommand
  exact: boolean
  prefer: (value: string) => void
  onSelect: () => void
}) {
  const value = 'hosting-' + useId()
  useEffect(() => {
    if (exact) prefer(value)
  }, [exact, prefer, value])
  return (
    <CommandItem value={value} keywords={row.keywords} className={ITEM} onSelect={onSelect}>
      <span className="min-w-0 truncate">{row.name}</span>
      <span className={HINT}>{row.label}</span>
    </CommandItem>
  )
}

export function AskPalette({
  open,
  findHosting: requested = false,
  onOpenChange,
  products,
  settings,
}: {
  open: boolean
  findHosting?: boolean
  onOpenChange: (open: boolean) => void
  products: Product[]
  settings: Product
}) {
  const [query, setQuery] = useState('')
  const [selection, setSelection] = useState('')
  const moved = useRef(false)
  const prefer = useCallback((value: string) => {
    // A delayed exact match should take precedence over the default Ask
    // row, but must never displace a deliberate keyboard or pointer choice.
    if (!moved.current) setSelection(value)
  }, [])
  const navigate = useNavigate()
  const hasHosting = products.some((p) => p.id === 'hosting' || p.id === 'deployments')
  const info = useHostingInfo()
  const hosting = hasHosting ? info : undefined
  const findHosting = hasHosting && requested
  const { ask, status } = useAskAssistant(open && !findHosting)
  const { data: access } = useMyAccess()
  const canRead = !!access && !access.unavailable && (!access.enforced ||
    (access.permissions.includes('agents.view') && access.permissions.includes('agents.read')))
  const allAgents = useAgents({}, !hasHosting || (open && !findHosting && canRead))
  const agents = !hasHosting || canRead ? allAgents.data : undefined

  useEffect(() => {
    if (!open) {
      setQuery('')
      setSelection('')
      moved.current = false
    }
  }, [open])

  // cmdk sorts rows inside a group but leaves groups in render order, so
  // the palette ranks Ask itself: after pages and agents when one of them
  // matches better than Ask's fixed score, first otherwise.
  const pagesFirst = useMemo(() => {
    const text = query.trim()
    if (!text) return false
    const values = [...products, settings].flatMap((p) =>
      p.pages.map((page) => `${p.label} ${page.label}`),
    )
    return (
      values.some((v) => commandDefaultFilter(v, text) >= ASK_SCORE) ||
      (agents ?? [])
        .slice(0, 30)
        .some((a) => commandDefaultFilter(a.id, text, [a.name]) >= ASK_SCORE)
    )
  }, [query, products, settings, agents])

  const go = (to: string) => {
    onOpenChange(false)
    navigate({ to: to as never })
  }

  const resources = (info: HostingInfo) => {
    const rows = hostingCommands(info)
    const term = query.trim().toLowerCase()
    const exact = rows.find((row) => row.name.toLowerCase() === term)
    return (
      <CommandGroup heading={info.project ? info.name : info.projects ? 'Projects' : 'Hosting'} className={GROUP} {...replayBlock}>
        {rows.map((row) => (
          <HostingResult key={JSON.stringify([row.target, row.keywords])} row={row} exact={row === exact} prefer={prefer}
            onSelect={() => { onOpenChange(false); void navigate(row.target) }} />
        ))}
      </CommandGroup>
    )
  }

  const assistantGroup = (
    <CommandGroup heading="Assistant" className={GROUP}>
      <AskRow
        query={query}
        status={status}
        onAsk={() => {
          onOpenChange(false)
          void ask(query)
        }}
        onSetUp={() => go('/vault/llm-providers')}
      />
    </CommandGroup>
  )

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        // The shared dialog rule (console-look.css) pads every dialog and is
        // unlayered, so the palette's own frame needs !important.
        className="es-floating top-[14vh] translate-y-0 gap-0! overflow-hidden rounded-2xl! border-0 p-0! sm:max-w-[640px]"
      >
        <DialogTitle className="sr-only">{findHosting ? 'Find in ' + (hosting?.project ? hosting.name : 'Hosting') : 'Ask or go to'}</DialogTitle>
        <DialogDescription className="sr-only">
          {findHosting ? hosting?.projects ? 'Search projects.' : 'Search apps, releases and databases.' : 'Ask the assistant, or jump to a page or an agent.'}
        </DialogDescription>
        <Command filter={hasHosting ? hostingFilter : askFirst} value={hasHosting ? selection : undefined}
          onValueChange={hasHosting ? setSelection : undefined}
          onKeyDownCapture={(event) => {
            if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) moved.current = true
          }}
          onPointerMove={(event) => {
            if (event.target instanceof Element && event.target.closest('[cmdk-item]')) moved.current = true
          }}
          className="rounded-none bg-transparent text-brand-main-50 [&_[data-slot=command-input-wrapper]]:h-13 [&_[data-slot=command-input-wrapper]]:border-0 [&_[data-slot=command-input-wrapper]]:px-4.5 [&_[data-slot=command-input-wrapper]>svg]:hidden">
          <CommandInput
            value={query}
            onValueChange={(text) => { moved.current = false; setQuery(text) }}
            placeholder={findHosting ? hosting?.projects ? 'Find a project…' : hosting?.project ? 'Find in ' + hosting.name + '…'
              : 'Find an app, release or database…' : 'Ask the assistant, or go to a page or agent…'}
            className="h-13 py-0 text-[15px] placeholder:text-brand-main-400"
          />
          <CommandList className="max-h-[min(440px,60vh)] scroll-py-1.5 px-1.5 pb-1.5">
            <CommandEmpty className="py-0">
              <ListEmpty compact icon={SearchX} title="No matches">
                {findHosting ? 'Try a different resource name.' : 'Try another page or agent name.'}
              </ListEmpty>
            </CommandEmpty>
            {hosting ? (findHosting || query.trim() ? resources(hosting) : null) : open && !findHosting && query.trim() && hasHosting ? (
              <Suspense fallback={null}><CommandInventory>{resources}</CommandInventory></Suspense>
            ) : null}
            {!findHosting && <>
            {!pagesFirst && assistantGroup}
            <CommandGroup heading="Pages" className={GROUP}>
              {[...products, settings].flatMap((p) =>
                p.pages.map((page) => (
                  <CommandItem
                    key={page.href}
                    value={`${p.label} ${page.label}`}
                    onSelect={() => {
                      if (!page.externalHref) return go(page.href)
                      onOpenChange(false)
                      window.open(page.externalHref, '_blank', 'noreferrer')
                    }}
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
                    // cmdk writes `value` to the DOM (data-value), which
                    // session replay records; the name goes in keywords,
                    // which stay in memory.
                    value={a.id}
                    keywords={[a.name]}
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
            {pagesFirst && assistantGroup}
            </>}
          </CommandList>
        </Command>
      </DialogContent>
    </Dialog>
  )
}
