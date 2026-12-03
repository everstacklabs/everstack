import { Link } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Iconify } from '@everstack/ui/icons'
import { listSessions } from '@/server/agents'
import { useAgents } from '@/hooks/deployments/use-agents'
import {
  HOME_ROW,
  HomeEmpty,
  HomeRowsLoading,
  HomeSection,
} from './home-layout'

const SHOWN = 4

/** "now", "5m", "3h", "2d", then the date. */
function shortAge(seconds: bigint | undefined): string {
  if (!seconds) return ''
  const ms = Number(seconds) * 1000
  const mins = Math.floor((Date.now() - ms) / 60_000)
  if (mins < 1) return 'now'
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h`
  const days = Math.floor(hours / 24)
  if (days < 7) return `${days}d`
  return new Date(ms).toLocaleDateString(undefined, {
    month: 'short',
    day: 'numeric',
  })
}

/**
 * The latest conversations, across agents. The assistant's own sessions
 * reopen in the assistant's chat; the hidden agent behind it is not in the
 * agents list, which is why these used to read "Unknown agent".
 */
export function RecentSessions({
  platformAgentId,
  resolving = false,
}: {
  platformAgentId?: string
  /** The assistant is still being looked up: hold the rows, not mislabel them. */
  resolving?: boolean
}) {
  const { data: agents } = useAgents()
  const agentNames = new Map((agents ?? []).map((a) => [a.id, a.name]))

  const { data: sessionsResp, isLoading } = useQuery({
    queryKey: ['recent-sessions'],
    queryFn: () => listSessions({ tenantId: '', limit: SHOWN }),
    staleTime: 30_000,
  })
  const sessions = sessionsResp?.sessions ?? []

  return (
    <HomeSection title="Recent sessions">
      {isLoading || resolving ? (
        <HomeRowsLoading rows={SHOWN} />
      ) : sessions.length === 0 ? (
        <HomeEmpty>No conversations yet.</HomeEmpty>
      ) : (
        sessions.map((session) => {
          const isAssistant =
            !!platformAgentId && session.agentId === platformAgentId
          const who = isAssistant
            ? 'Assistant'
            : agentNames.get(session.agentId) || 'Agent'
          const preview =
            session.summary ||
            session.turns?.[0]?.userInput?.slice(0, 80) ||
            'Empty session'
          const age = shortAge(
            session.updatedAt?.seconds ?? session.createdAt?.seconds,
          )
          const row = (
            <>
              <Iconify.Icon
                icon={isAssistant ? 'lucide:sparkles' : 'lucide:message-square'}
                className="size-4 shrink-0 text-brand-main-400 group-hover:text-brand-main-300"
              />
              <span className="min-w-0 flex-1 truncate text-brand-main-50">
                {preview}
              </span>
              <span className="max-w-[45%] shrink-0 truncate text-xs text-brand-main-400">
                {who}
                {age && <span className="tabular-nums"> · {age}</span>}
              </span>
            </>
          )
          return isAssistant ? (
            <Link
              key={session.id}
              to="/chat"
              search={{ session: session.id, model: undefined }}
              className={HOME_ROW}
            >
              {row}
            </Link>
          ) : (
            <Link
              key={session.id}
              to="/deployments/agents/$agentId/chat"
              params={{ agentId: session.agentId }}
              className={HOME_ROW}
            >
              {row}
            </Link>
          )
        })
      )}
    </HomeSection>
  )
}
