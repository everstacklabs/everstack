/**
 * The assistant's chats, in the sidebar while you are on /chat. Drawn with
 * the sidebar's own pieces (Label, ROW): a quiet heading whose + starts a new
 * chat, then one 32px row per chat with its age, which turns into a menu on
 * hover.
 */
import { MessageSquare, Plus } from 'lucide-react'
import { ListEmpty } from '../shell/list-empty'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useSearch } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { listSessions } from '@/server/agents'
import { getOrCreatePlatformAgent } from '@/server/platform-agent'
import { useSession } from '@/hooks/auth/use-auth'
import { replayMask } from '@/lib/replay-privacy'
import { shortAge } from '@/lib/short-age'
import { cn } from '@/lib/utils'
import { Label, ROW, ROW_IDLE, ROW_ON } from '../shell/sidebar'
import { MENU_ITEM } from '../shell/console-shell'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } = ui

const PLATFORM_SESSIONS_KEY = ['platform-sessions']

/** The label's trailing control: the same 20px box as Your stack's +. */
const LABEL_BUTTON =
  '-my-1 grid size-5 place-items-center rounded text-brand-main-400 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

export function ChatSessionsList() {
  const navigate = useNavigate()
  const search = useSearch({ strict: false }) as { session?: string; model?: string }
  const activeSessionId = search?.session
  const activeModel = search?.model

  // Gate on orgId so the request never fires before `setActiveOrgId`
  // primes the `x-org-id` interceptor. Key per-org so a multi-org switch
  // doesn't serve another tenant's cached row.
  const { data: authSession } = useSession()
  const orgId = authSession?.user?.organizations?.[0]?.id ?? ''

  const { data: platformAgent } = useQuery({
    queryKey: ['platform-agent', orgId],
    queryFn: getOrCreatePlatformAgent,
    enabled: !!orgId,
    staleTime: Infinity,
  })

  const { data: sessionsResp, isLoading, isError, isSuccess, refetch } = useQuery({
    queryKey: [...PLATFORM_SESSIONS_KEY, platformAgent?.id],
    queryFn: async () => {
      if (!platformAgent?.id) throw new Error('No platform agent')
      return listSessions({
        tenantId: '',
        agentId: platformAgent.id,
        limit: 50,
      })
    },
    enabled: !!platformAgent?.id,
    refetchInterval: 30_000,
  })

  const sessions = sessionsResp?.sessions ?? []

  const newChat = () => {
    try {
      localStorage.removeItem('platform-chat:last-session')
    } catch {
      // Storage can be unavailable; the new chat still opens.
    }
    navigate({ to: '/chat', search: { model: undefined, session: undefined } })
  }

  return (
    <>
      <Label
        trailing={
          <button
            type="button"
            onClick={newChat}
            aria-label="New chat"
            title="New chat"
            className={LABEL_BUTTON}
          >
            <Plus aria-hidden className="size-3.5" />
          </button>
        }
      >
        Chats
      </Label>

      <div className="flex flex-col gap-px">
        {isLoading &&
          [0, 1, 2].map((i) => (
            <div key={i} className="flex h-8 items-center px-2">
              <div className="h-3 w-3/4 animate-pulse rounded bg-[var(--es-skel)]" />
            </div>
          ))}

        {isError && sessions.length === 0 && (
          <button type="button" className="px-2 py-1.5 text-xs text-brand-main-400" onClick={() => void refetch()}>
            Couldn’t load chats. Try again
          </button>
        )}
        {isSuccess && sessions.length === 0 && (
          <ListEmpty compact icon={MessageSquare} title="No chats yet">
            Your conversations will appear here.
          </ListEmpty>
        )}

        {sessions.map((session) => {
          const preview =
            session.summary ||
            session.turns?.[0]?.userInput?.slice(0, 80) ||
            'New conversation'
          const on = activeSessionId === session.id
          const age = shortAge(
            session.updatedAt?.seconds ?? session.createdAt?.seconds,
          )
          return (
            <div key={session.id} className="group/chat relative">
              <Link
                to="/chat"
                search={{ session: session.id, model: activeModel }}
                aria-current={on ? 'page' : undefined}
                className={cn(
                  ROW,
                  on
                    ? ROW_ON
                    : // Hovered by the group, so pointing at the menu keeps the row lit.
                      cn(ROW_IDLE, 'group-hover/chat:bg-[var(--es-hover)] group-hover/chat:text-brand-main-50 group-has-[[data-state=open]]/chat:bg-[var(--es-hover)]'),
                )}
              >
                <span {...replayMask} className="min-w-0 flex-1 truncate">
                  {preview}
                </span>
                {/* Gives way to the menu on hover, focus, or while it is open. */}
                <span className="min-w-6 shrink-0 whitespace-nowrap text-right text-xs font-normal tabular-nums text-brand-main-500 [@media(hover:hover)]:group-hover/chat:invisible group-has-[:focus-visible]/chat:invisible group-has-[[data-state=open]]/chat:invisible">
                  {age}
                </span>
              </Link>
              <ChatMenu sessionId={session.id} />
            </div>
          )
        })}
      </div>
    </>
  )
}

function ChatMenu({ sessionId }: { sessionId: string }) {
  const href = `/chat?session=${sessionId}`
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label="Chat actions"
          className="absolute right-1.5 top-1/2 grid size-6 -translate-y-1/2 place-items-center rounded text-brand-main-400 pointer-events-none opacity-0 outline-none transition-opacity [@media(hover:none)]:hidden hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] group-hover/chat:pointer-events-auto group-hover/chat:opacity-100 group-has-[:focus-visible]/chat:pointer-events-auto group-has-[:focus-visible]/chat:opacity-100 data-[state=open]:pointer-events-auto data-[state=open]:bg-[var(--es-hover)] data-[state=open]:opacity-100"
        >
          <Iconify.Icon icon="lucide:ellipsis" className="size-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="right" sideOffset={6} className="w-44 p-1">
        <DropdownMenuItem
          className={MENU_ITEM}
          onSelect={() => window.open(href, '_blank', 'noopener')}
        >
          <Iconify.Icon icon="lucide:external-link" className="size-4 text-brand-main-400" />
          Open in new tab
        </DropdownMenuItem>
        <DropdownMenuItem
          className={MENU_ITEM}
          onSelect={() => {
            void navigator.clipboard?.writeText(`${window.location.origin}${href}`)
          }}
        >
          <Iconify.Icon icon="lucide:link" className="size-4 text-brand-main-400" />
          Copy link
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
